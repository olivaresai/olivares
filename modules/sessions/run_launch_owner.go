// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A launch can start from another session's content: the files one of its turns found
// (from_checkpoint, run_checkpoints.go) or a conversation a session of this server had
// (import_conversation_id, conversation_import.go). Both take that content into a new
// session the caller launches, as a handoff and a move do (launcherOnlyRoutes), so they are
// the launcher's only, an administrator under oversight included.

// launched reports whether the caller of this launch is who launched rec: the launcher term
// of the session owner rule, readsRun asked of the caller's own runs as ownRunsOf names
// them. The caller is the account the launch carries (its login's actor, or the account of
// the credential it is queued under); a credential with no account launched the runs
// claimed under its own actor that record no launcher. A session that records no launcher
// is nobody's, whatever account its claim names, and a launch no person or credential made
// (an agent's, the engine's) launched nothing.
func (p CreateRunParams) launched(rec model.Record) bool {
	account := auth.PersonRefFromActor(p.Actor).User
	if id := p.queuedCredential.UserID; !id.IsZero() {
		account = id.String()
	}
	switch {
	case account != "":
		return readsRun(eq(colRunLauncherUserID, account), rec)
	case strings.HasPrefix(p.Actor, "token:"):
		return readsRun(eq(colClaimHolder, p.Actor), rec)
	}
	return false
}

// launchPerson is whom a session's launch is for (LaunchSpec.Person): its tenant and the account
// that launched it, as launched reads it, or, for a launch no person made, its actor (an agent's
// token); "" when neither is known.
func launchPerson(tenant model.TenantID, p CreateRunParams) string {
	account := auth.PersonRefFromActor(p.Actor).User
	if id := p.queuedCredential.UserID; !id.IsZero() {
		account = id.String()
	}
	return personOf(tenant, account, p.Actor)
}

// terminalPerson is whom a terminal is for (LaunchSpec.Person): its tenant and the account that
// opened it, or its actor when that names no account.
func terminalPerson(tenant model.TenantID, who terminalWho) string {
	return personOf(tenant, auth.PersonRefFromActor(who.Actor).User, who.Actor)
}

// personOf is tenant and account, or tenant and actor without an account; "" with neither. An
// account and an actor never read the same: an actor names its kind ("user:", "token:").
func personOf(tenant model.TenantID, account, actor string) string {
	switch {
	case account != "":
		return string(tenant) + "\x00account:" + account
	case actor != "":
		return string(tenant) + "\x00actor:" + actor
	}
	return ""
}

// conversationReach is whose a conversation stored in an account's home is, for one caller.
type conversationReach int

const (
	// conversationOpen: the caller's to be offered and to import.
	conversationOpen conversationReach = iota
	// conversationAnothers: a record says who launched its session, and it is not the
	// caller. It answers as a conversation that is not in the account's home
	// (errConversationNotFound).
	conversationAnothers
	// conversationUnowned: nothing says whose it is. It is refused closed and the refusal
	// says so (errConversationOwnerUnknown): the person asking may be its owner.
	conversationUnowned
)

// conversationCodeOwnerUnknown is the code of an import refused because nothing says whose
// the conversation is; its remedy (core/api errorremedy.go) is how its owner still gets it.
const conversationCodeOwnerUnknown = "conversation_owner_unknown"

// conversationCodeNotFound is the code of the import's not-found.
const conversationCodeNotFound = "conversation_not_found"

// errConversationNotFound is the one answer of an import whose conversation is not the
// caller's to find: it is not in the account's home, or a record says another person
// launched its session. Both get this 404, the same code and the same message, after the
// same work (validateConversationImport), so one cannot be told from the other. A refusal
// is never a server error.
func errConversationNotFound() error {
	return &codedRunErr{&runErr{http.StatusNotFound, "conversation not found in this account"}, conversationCodeNotFound}
}

// conversationOpenTo answers whether the conversation id stored in account's home may be
// offered to, and imported by, a caller; launched answers whether that caller launched a
// stored run, and why says what is missing when nothing says whose the conversation is. A
// shared account keeps every person's conversations in one home, and a released session no
// longer holds its conversation id on its row, so the account's own rule does not say
// whose a conversation is. The record that binds it to its session does (the
// account-scoped alias, provider_alias.go, which a release, a removal and a later import
// leave in place): the conversation belongs to who launched that session, as the alias
// carries it, so a person still imports the conversation of a session they removed and
// nobody else does. An alias written before it carried its launcher is answered by its
// run's row while that is stored; with the row gone, nothing says whose the conversation
// is. A conversation no session of this server is recorded with is in the same case: in an
// account several people share it is somebody's work that names nobody. Where the account
// is one person's, the account's own rule is enough and nothing changes: a person's own
// login holds only their conversations, and on a server of one person (as ownerAccess reads
// a login nobody owns) a conversation that names nobody is that person's.
func (m *Module) conversationOpenTo(ctx context.Context, tenant model.TenantID, account ProviderAccount, id string, launched func(model.Record) bool) (reach conversationReach, why string, err error) {
	if account.OwnerRef != "" {
		// A person's own login: only its owner launches on it, lists it or imports from it
		// (ownerAccess), so everything in its home is theirs.
		return conversationOpen, "", nil
	}
	// unowned is the answer for a conversation nothing says the owner of: refused closed,
	// except on a server of one person, where it is that person's as before.
	unowned := func(why string) (conversationReach, string, error) {
		if m.onePersonServer(ctx) {
			return conversationOpen, "", nil
		}
		return conversationUnowned, why, nil
	}
	alias, found, err := m.LookupScopedAlias(ctx, tenant, account.Ref, account.Driver, id)
	if err != nil {
		return conversationUnowned, "", err
	}
	if !found {
		return unowned("this conversation is in an account several people use and no session of this server is recorded with it, so nothing says whose it is and it is not imported from this account")
	}
	owner := model.Record{colRunLauncherUserID: alias.LauncherUserID, colClaimHolder: alias.LauncherClaim}
	if alias.LauncherUserID == "" && alias.LauncherClaim == "" {
		rec, err := m.loadRun(ctx, tenant, alias.RunRef)
		if runMissing(err) {
			return unowned("the record of this conversation does not say who launched its session, and that session has been removed, so nothing says whose it is and it is not imported from this account")
		}
		if err != nil {
			return conversationUnowned, "", err
		}
		owner = rec
	}
	if launched(owner) {
		return conversationOpen, "", nil
	}
	return conversationAnothers, "", nil
}

// onePersonServer reports whether this server has at most one person. A count that cannot
// be read, or is not wired, is not one.
func (m *Module) onePersonServer(ctx context.Context) bool {
	if m.ActiveUserCount == nil {
		return false
	}
	n, capped, err := m.ActiveUserCount(ctx, 1)
	return err == nil && !capped && n <= 1
}

// runMissing reports whether err is the answer of a run that is not stored.
func runMissing(err error) bool {
	var re *runErr
	return errors.Is(err, store.ErrNotFound) || (errors.As(err, &re) && re.status == http.StatusNotFound)
}
