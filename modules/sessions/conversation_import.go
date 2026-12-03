// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type conversationCandidate struct {
	ProfileRef string    `json:"provider_profile_ref"`
	ID         string    `json:"conversation_id"`
	Folder     string    `json:"folder"`
	Title      string    `json:"title"`
	Modified   time.Time `json:"modified"`
}

// importSourceSentence refuses a profile that is no source of conversations.
const importSourceSentence = "import needs an active Claude Code or Codex account managed on this server, or this server's own login of that tool where it runs your sessions"

// importDriver reports a tool whose stored conversations an import resumes.
func importDriver(driver string) bool {
	return driver == providerDriverClaude || driver == providerDriverCodex
}

// importAccount is the source of an import: a product-created account home, or this
// server's own login of the tool where it runs the node's only person's sessions
// (serverLoginUsable), which server reports. A registered path or an adopted profile
// never grants discovery of the server user's conversations.
func (m *Module) importAccount(ctx context.Context, tenant model.TenantID, ref string) (a ProviderAccount, server bool, err error) {
	a, err = m.GetProviderAccount(ctx, tenant, ref)
	if errors.Is(err, ErrAccountNotFound) {
		return m.importServerLogin(ctx, tenant, ref)
	}
	if err != nil {
		return a, false, err
	}
	if a.HomeMode != AccountHomeManaged || !importDriver(a.Driver) || a.State != ProfileActive || a.EnvironmentRef != m.ExecutionEnvironmentRef() {
		return a, false, badRequest(importSourceSentence)
	}
	rel := accountHomeRelative(a)
	if rel == "" || m.accountsRoot == "" || !within(filepath.Join(m.accountsRoot, rel), a.ConfigHome) {
		return a, false, ErrAccountsRootUnavailable
	}
	if err := revalidateHome("config_home", a.ConfigHome); err != nil {
		return a, false, err
	}
	return a, false, nil
}

// importServerLogin is the profile that runs on this server's own tool login, when that
// login runs this organization's sessions. Any other profile nobody named an account
// answers as before: not found.
func (m *Module) importServerLogin(ctx context.Context, tenant model.TenantID, ref string) (ProviderAccount, bool, error) {
	prof, err := m.GetProfile(ctx, tenant, ref)
	if err != nil {
		if errors.Is(err, ErrProfileNotFound) {
			return ProviderAccount{}, false, ErrAccountNotFound
		}
		return ProviderAccount{}, false, err
	}
	if !usesServerUserLogin(prof.Driver, prof.AuthSource, prof.ConfigHome, prof.UserHome) {
		return ProviderAccount{}, false, ErrAccountNotFound
	}
	if !importDriver(prof.Driver) || prof.State != ProfileActive || prof.EnvironmentRef != m.ExecutionEnvironmentRef() || !m.serverLoginUsable(tenant, prof) {
		return ProviderAccount{}, false, badRequest(importSourceSentence)
	}
	if err := revalidateHome("config_home", prof.ConfigHome); err != nil {
		return ProviderAccount{}, false, err
	}
	return ProviderAccount{ProviderProfile: prof}, true, nil
}

// serverLoginSources are this server's own tool logins that run this organization's
// sessions now, each with the profiles already made on it. Only the
// tool's sign-in status is asked (ServerToolLogin); nothing is made.
func (m *Module) serverLoginSources(ctx context.Context, tenant model.TenantID) (map[string]serverLoginSource, error) {
	out := map[string]serverLoginSource{}
	if m.ServerToolLogin == nil || m.ServerLoginOpen == nil || !m.ServerLoginOpen(ctx, tenant) {
		return out, nil
	}
	for _, driver := range []string{providerDriverClaude, providerDriverCodex} {
		raw, _ := m.ServerToolLogin(ctx, tenant, driver)
		if raw == "" {
			continue
		}
		// The home a session on it runs with (PreviewProfile reads it the same way); one
		// that cannot be resolved offers nothing, and the accounts are still listed.
		home, err := canonicalHome("config_home", raw)
		if err != nil {
			continue
		}
		out[driver] = serverLoginSource{home: home}
	}
	if len(out) == 0 {
		return out, nil
	}
	q := model.Query{Limit: 500}
	for {
		profiles, page, err := m.ListProfiles(ctx, tenant, ProfileActive, q)
		if err != nil {
			return nil, err
		}
		for _, prof := range profiles {
			src, ok := out[prof.Driver]
			if ok && prof.EnvironmentRef == m.ExecutionEnvironmentRef() &&
				usesServerUserLogin(prof.Driver, prof.AuthSource, prof.ConfigHome, prof.UserHome) && m.serverLoginUsable(tenant, prof) {
				src.refs = append(src.refs, prof.Ref)
				out[prof.Driver] = src
			}
		}
		if !page.HasMore {
			return out, nil
		}
		q.Cursor = page.Cursor
	}
}

// serverLoginSource is one server login an import may read: its configuration home and
// the profiles on it. With none yet, an import names no profile and the launch resolves
// one (handleCreateRun).
type serverLoginSource struct {
	home string
	refs []string
}

func readConversationCandidate(ctx context.Context, home *os.Root, ref, id string) (conversationCandidate, error) {
	tr, err := openClaudeTranscriptIn(home, id)
	if err != nil {
		return conversationCandidate{}, err
	}
	// The caller owns home; only the transcript descriptor belongs to this read.
	defer tr.f.Close()
	c := conversationCandidate{ProfileRef: ref, ID: id, Modified: tr.info.ModTime()}
	reader := bufio.NewReader(io.LimitReader(tr.f, importRolloutHead))
	for {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		line, err := readBoundedLine(reader, importRolloutHead)
		if len(line) > 0 {
			var record struct {
				Cwd       string `json:"cwd"`
				SessionID string `json:"sessionId"`
				claudeLine
			}
			if json.Unmarshal(line, &record) == nil && !record.IsSidechain && (record.SessionID == id || record.SessionID == "") {
				if c.Folder == "" && filepath.IsAbs(record.Cwd) {
					c.Folder = filepath.Clean(record.Cwd)
				}
				if c.Title == "" {
					if role, text, _ := claudeMessage(record.claudeLine); role == messageRoleUser {
						c.Title = clipBytes(strings.SplitN(text, "\n", 2)[0], messageFirstLineMax)
					}
				}
			}
		}
		if c.Folder != "" && c.Title != "" {
			return c, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return c, err
		}
	}
	if c.Title == "" {
		c.Title = id
	}
	return c, nil
}

// handleConversationCandidates reads existing native conversations without starting
// tools or writing their stores. Profile visibility is checked before opening a home.
// The sources are the caller's managed Claude Code and Codex accounts, and this
// server's own login of those tools where it runs the node's only person's sessions.
func (m *Module) handleConversationCandidates(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.mayImportConversations(r.Context(), mc) {
		writeRunErr(w, r, forbiddenErr("reading tool accounts is required to list conversations"))
		return
	}
	// Another person's own account is never a source, for an administrator neither.
	allow := m.mayListProfile(r.Context(), mc)
	accounts, _, err := listVisibleBy(m, model.Query{Limit: importMaxRollouts},
		func(q model.Query) ([]ProviderAccount, model.Page, error) {
			return m.ListProviderAccounts(r.Context(), mc.Tenant, ProviderAccountFilter{State: ProfileActive}, q)
		},
		func(a ProviderAccount) error { return allow(a.ProviderProfile) })
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// A conversation one of this server's sessions had is offered to that session's
	// launcher only (conversationOpenTo).
	launched := func(rec model.Record) bool { return readsRun(ownRunsOf(mc.Principal), rec) }
	callerHome := ownerOf(mc.Principal.UserID.String(), model.ActorUser, "", auth.QueuedCredential{UserID: mc.Principal.UserID})
	list := conversationList{out: []conversationCandidate{}, seen: map[string]bool{}}
	for _, a := range accounts {
		if a.HomeMode != AccountHomeManaged || !importDriver(a.Driver) || a.EnvironmentRef != m.ExecutionEnvironmentRef() {
			continue
		}
		if _, _, err := m.importAccount(r.Context(), mc.Tenant, a.Ref); err != nil {
			writeRunErr(w, r, err)
			return
		}
		cfgHome := a.ConfigHome
		if m.sharedHome(a.ProviderProfile, callerHome) {
			ownCfg, _, oerr := m.ownerHomes(mc.Tenant, a.ProviderProfile, callerHome, false)
			if oerr != nil {
				continue
			}
			if _, serr := os.Stat(ownCfg); errors.Is(serr, fs.ErrNotExist) {
				continue
			}
			cfgHome = ownCfg
		}
		bound, err := m.boundConversationIDs(r.Context(), mc.Tenant, a.Ref, a.Driver, "")
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		offer := func(id string) (bool, error) {
			// ponytail: one alias read, and one run read when it names a session, per
			// conversation offered; batch them per account if a home ever holds enough
			// to make the list slow.
			reach, _, err := m.conversationOpenTo(r.Context(), mc.Tenant, a, id, launched)
			return reach == conversationOpen, err
		}
		if err := list.read(r.Context(), a.Driver, cfgHome, a.Ref, bound, offer); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	servers, err := m.serverLoginSources(r.Context(), mc.Tenant)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	for _, driver := range []string{providerDriverClaude, providerDriverCodex} {
		src, ok := servers[driver]
		if !ok {
			continue
		}
		bound := map[string]bool{}
		for _, ref := range src.refs {
			ids, err := m.boundConversationIDs(r.Context(), mc.Tenant, ref, driver, "")
			if err != nil {
				writeRunErr(w, r, err)
				return
			}
			for id := range ids {
				bound[id] = true
			}
		}
		// The server login runs the sessions of the node's only person, so everything in
		// it is theirs (serverLoginUsable). An import with no profile named resolves one.
		ref := ""
		if len(src.refs) > 0 {
			ref = src.refs[0]
		}
		if err := list.read(r.Context(), driver, src.home, ref, bound, func(string) (bool, error) { return true, nil }); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	sort.Slice(list.out, func(i, j int) bool { return list.out[i].Modified.After(list.out[j].Modified) })
	writeJSON(w, http.StatusOK, map[string]any{"items": list.out})
}

// conversationList gathers the candidates of every source, at most importMaxRollouts,
// each conversation once.
type conversationList struct {
	out  []conversationCandidate
	seen map[string]bool
}

func (l *conversationList) full() bool { return len(l.out) >= importMaxRollouts }

// read adds the conversations stored in one tool home that are not bound to a session
// (bound) and that offer allows.
func (l *conversationList) read(ctx context.Context, driver, configHome, ref string, bound map[string]bool, offer func(id string) (bool, error)) error {
	home, err := os.OpenRoot(configHome)
	if err != nil {
		return err
	}
	defer home.Close()
	take := func(id string) (bool, error) {
		key := driver + "\n" + id
		if l.full() || l.seen[key] || bound[id] {
			return false, nil
		}
		l.seen[key] = true
		return offer(id)
	}
	if driver == providerDriverCodex {
		found, err := listCodexConversations(ctx, home, ref, take)
		l.out = append(l.out, found...)
		return err
	}
	projects, err := openRealDir(home, claudeProjectsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dirs, err := fs.ReadDir(projects.FS(), ".")
	projects.Close()
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		project, err := openRealDir(home, path.Join(claudeProjectsDir, dir.Name()))
		if err != nil {
			return err
		}
		files, err := fs.ReadDir(project.FS(), ".")
		project.Close()
		if err != nil {
			return err
		}
		for _, file := range files {
			id := strings.TrimSuffix(file.Name(), ".jsonl")
			if !file.Type().IsRegular() || id == file.Name() || !claudeSessionIDPattern.MatchString(id) {
				continue
			}
			ok, err := take(id)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			c, err := readConversationCandidate(ctx, home, ref, id)
			if err != nil {
				return err
			}
			l.out = append(l.out, c)
		}
	}
	return nil
}

func (m *Module) validateConversationImport(ctx context.Context, tenant model.TenantID, p CreateRunParams) error {
	if p.ImportConversationID == "" {
		return nil
	}
	if !claudeSessionIDPattern.MatchString(p.ImportConversationID) || p.WorkspaceRef == "" || p.Worktree || p.RunOn != "" || p.RepositoryURL != "" {
		return badRequest("import needs a conversation id, its account and an allowed folder")
	}
	a, server, err := m.importAccount(ctx, tenant, p.ProviderProfileRef)
	if err != nil {
		return err
	}
	// Whose the conversation is (conversationOpenTo), then whether its transcript is in the
	// account's home: both are always asked, in this order, before either answers, so a
	// conversation that is not there and another person's recorded conversation do the same
	// work and get the same not-found. The server login runs the sessions of the node's
	// only person (serverLoginUsable), so everything in it is theirs.
	reach, why := conversationOpen, ""
	if !server {
		if reach, why, err = m.conversationOpenTo(ctx, tenant, a, p.ImportConversationID, p.launched); err != nil {
			return err
		}
	}
	cfgHome := a.ConfigHome
	if !server && m.sharedHome(a.ProviderProfile, launchHomeOwner(p)) {
		ownCfg, _, oerr := m.ownerHomes(tenant, a.ProviderProfile, launchHomeOwner(p), false)
		if oerr != nil {
			return oerr
		}
		if _, serr := os.Stat(ownCfg); errors.Is(serr, fs.ErrNotExist) {
			return errConversationNotFound()
		}
		cfgHome = ownCfg
	}
	home, err := os.OpenRoot(cfgHome)
	if err != nil {
		return err
	}
	defer home.Close()
	var readErr error
	if a.Driver == providerDriverCodex {
		_, readErr = readCodexConversationCandidate(ctx, home, a.Ref, p.ImportConversationID)
	} else {
		_, readErr = readConversationCandidate(ctx, home, a.Ref, p.ImportConversationID)
	}
	if reach == conversationAnothers || errors.Is(readErr, errClaudeTranscriptMissing) {
		return errConversationNotFound()
	}
	if readErr != nil {
		return readErr
	}
	// The transcript is there and nothing says whose it is: refused with what is missing
	// and the next step, since the person asking may be its owner.
	if reach == conversationUnowned {
		return &codedRunErr{forbiddenErr(why), conversationCodeOwnerUnknown}
	}
	bound, err := m.boundConversationIDs(ctx, tenant, a.Ref, a.Driver, p.ImportConversationID)
	if err != nil {
		return err
	}
	if bound[p.ImportConversationID] {
		return conflictErr("this conversation is already a session; open it from Sessions")
	}
	return nil
}

// boundConversationIDs uses the same account-scoped run lookup for discovery and
// the import race guard. Discovery walks all pages so older runs stay excluded.
func (m *Module) boundConversationIDs(ctx context.Context, tenant model.TenantID, ref, driver, id string) (map[string]bool, error) {
	bound := map[string]bool{}
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		q := model.Query{Limit: importMaxRollouts, Filters: []model.Filter{eq(colRunProfileID, ref), eq(colRunProfileDriver, driver)}}
		if id != "" {
			q.Limit = 1
			q.Filters = append(q.Filters, eq(colClaudeSessionID, id))
		}
		for {
			rows, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if sid := row.String(colClaudeSessionID); sid != "" {
					bound[sid] = true
				}
			}
			if id != "" || !page.HasMore {
				return nil
			}
			q.Cursor = page.Cursor
		}
	})
	return bound, err
}

func (m *Module) mayImportConversations(ctx context.Context, mc api.ModuleContext) bool {
	if m.WorkAuthorizer == nil {
		return false
	}
	for _, permission := range []auth.Permission{permAccountRead, permRunOutput} {
		if !m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: mc.Principal, Tenant: mc.Tenant, Permission: permission, Resource: auth.ResourceFor(permission)}).Allow {
			return false
		}
	}
	return true
}

func sessionsConversationCandidatesResponses(method, pattern string) (map[string]any, bool) {
	if method != http.MethodGet || pattern != "/conversation-candidates" {
		return nil, false
	}
	text := oas.Obj("type", "string")
	item := sessionsClosureClosedObject(oas.Obj(
		"provider_profile_ref", text, "conversation_id", text, "folder", text, "title", text, "modified", sessionsTimestampSchema(),
	), "provider_profile_ref", "conversation_id", "folder", "title", "modified")
	responses := api.GenericModuleResponses()
	responses["200"] = oas.JSONRespSchema("Existing conversations in the caller's managed tool accounts and in this server's own tool login where it runs the caller's sessions", sessionsClosureClosedObject(oas.Obj("items", oas.Obj("type", "array", "items", item)), "items"))
	return responses, true
}
