// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// quick_commands.go keeps the prompts people save under a name, to put them in a session's
// message later: a person's own, which nobody else reads, and those of a registered folder,
// which everyone who reads the folder uses and everyone who writes in it changes. A saved
// prompt starts nothing: it reaches a tool only as the message a person sends.
//
// Every change is recorded in the audit ledger in its own transaction, with the prompt's
// SHA-256 and never its text.
const (
	quickCommandKind      model.Kind = "sessions.quick_command"
	quickCommandTable                = "sessions_quick_command"
	workspaceCommandKind  model.Kind = "sessions.workspace_command"
	workspaceCommandTable            = "sessions_workspace_command"

	colQuickOwner     = "owner"         // sessions.quick_command: the person's user id
	colQuickWorkspace = "workspace_ref" // sessions.workspace_command: the registered folder
	colQuickName      = "name"
	colQuickPrompt    = "prompt"

	// maxQuickCommands bounds one library, a person's or a folder's.
	maxQuickCommands = 200
	// maxQuickCommandPromptBytes bounds one saved prompt, so a whole library is one answer.
	maxQuickCommandPromptBytes = 16 << 10
)

// registerQuickCommandSchema declares both libraries.
func (m *Module) registerQuickCommandSchema(reg store.ExtensionRegistry) error {
	text := func() []model.FieldSpec {
		return []model.FieldSpec{
			{Name: colQuickName, Kind: model.KindText, Principal: model.None("the label a person gave a saved prompt, shown in a list and compared for equality only, never an account: quick_commands.go:344")},
			{Name: colQuickPrompt, Kind: model.KindText, Principal: model.None("the text of a saved prompt, answered to who reads the library and never parsed: quick_commands.go:174")},
		}
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind: quickCommandKind, Table: quickCommandTable,
		Fields: append([]model.FieldSpec{
			{Name: colQuickOwner, Kind: model.KindUUID, Indexed: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
		}, text()...),
		// A person confined to a department keeps their own commands and reaches no one else's.
		OwnerLineage: model.OwnerLineageSpec{Column: colQuickOwner, Encoding: model.OwnerLineageUserID},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind: workspaceCommandKind, Table: workspaceCommandTable,
		Fields: append([]model.FieldSpec{
			{Name: colQuickWorkspace, Kind: model.KindText, Indexed: true, Principal: model.None("an opaque workspace registry id, the workspace_ref of the folder the command is shared in (workspace_schema.go:25-27); never an account")},
		}, text()...),
	})
}

// quickCommandRoutes mounts the caller's own commands, scoped to the caller's
// confining department when placed in one so a confined person keeps their own
// prompts; OwnerLineage and ownCommands hold every read and write to their rows.
func (m *Module) quickCommandRoutes(reg api.RouteRegistrar) {
	if scoped, capable := reg.(api.CollectionScopeRouteRegistrar); capable {
		reg = scoped.WithCollectionScope(api.CollectionScopeRef{PrincipalWorkspace: true})
	}
	reg.Handle("GET", "/quick-commands", permRunRead, m.handleListQuickCommands)
	reg.Handle("POST", "/quick-commands", permRunWrite, m.handleCreateQuickCommand)
	reg.Handle("PATCH", "/quick-commands/{id}", permRunWrite, m.handleUpdateQuickCommand)
	reg.Handle("DELETE", "/quick-commands/{id}", permRunWrite, m.handleDeleteQuickCommand)
}

// workspaceCommandRoutes mounts the commands of a folder on the folder door reg
// (folderRoutes): reading them takes the folder's reading, changing them its writing.
func (m *Module) workspaceCommandRoutes(reg api.RouteRegistrar, folder api.EntityRef) {
	reg.HandleEntity("GET", "/workspaces/{ref}/quick-commands", permWsRead, folder, m.workspaceRight(permWsRead, auth.TrusteeRead, m.handleListWorkspaceCommands))
	reg.HandleEntity("POST", "/workspaces/{ref}/quick-commands", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeWrite, m.handleCreateWorkspaceCommand))
	reg.HandleEntity("PATCH", "/workspaces/{ref}/quick-commands/{id}", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeWrite, m.handleUpdateWorkspaceCommand))
	reg.HandleEntity("DELETE", "/workspaces/{ref}/quick-commands/{id}", permWsWrite, folder, m.workspaceRight(permWsWrite, auth.TrusteeWrite, m.handleDeleteWorkspaceCommand))
}

type quickCommandDTO struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	// Version changes with every change; name it in a PATCH to refuse a change on top of
	// someone else's.
	Version   int64  `json:"version"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type quickCommandListDTO struct {
	Items api.JSONArray[quickCommandDTO] `json:"items"`
}

type createQuickCommandRequest struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
}

type updateQuickCommandRequest struct {
	Name    *string `json:"name"`
	Prompt  *string `json:"prompt"`
	Version *int64  `json:"version"`
}

// commandLibrary is one set of saved commands, a person's or a folder's, as one request
// reaches it: the rows whose column holds key.
type commandLibrary struct {
	kind        model.Kind
	column, key string
	view        func(func(store.Scope) error) error
	mutate      func(func(store.Scope) error) error
	actor       string
	actorKind   string
}

var (
	errQuickCommandNotFound     = &runErr{http.StatusNotFound, "no saved command has this id here"}
	errSavedCommandsUnavailable = &runErr{http.StatusServiceUnavailable, "saved commands are not available"}
)

// ownCommands is the caller's own library.
func ownCommands(r *http.Request, mc api.ModuleContext) (commandLibrary, error) {
	if mc.Principal.UserID.IsZero() {
		return commandLibrary{}, forbiddenErr("saved commands belong to a signed-in person")
	}
	if mc.Data == nil {
		return commandLibrary{}, errSavedCommandsUnavailable
	}
	return commandLibrary{
		kind: quickCommandKind, column: colQuickOwner, key: mc.Principal.UserID.String(),
		view:   func(fn func(store.Scope) error) error { return mc.Data.View(r.Context(), fn) },
		mutate: func(fn func(store.Scope) error) error { return mc.Data.Mutate(r.Context(), fn) },
		actor:  mc.Principal.Actor(), actorKind: mc.Principal.ActorKind(),
	}, nil
}

// folderCommands is the library of the folder ref. The folder door and workspaceRight have
// admitted the caller to that folder, so it is read with the engine's authority: its rows
// name no department, and a person confined to one would otherwise be refused them.
func (m *Module) folderCommands(ctx context.Context, tenant model.TenantID, ref, actor, actorKind string) commandLibrary {
	ctx = api.EngineAuthority(ctx)
	return commandLibrary{
		kind: workspaceCommandKind, column: colQuickWorkspace, key: ref,
		view:   func(fn func(store.Scope) error) error { return m.Data.View(ctx, tenant, fn) },
		mutate: func(fn func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, fn) },
		actor:  actor, actorKind: actorKind,
	}
}

func (m *Module) folderCommandsOf(r *http.Request, mc api.ModuleContext) (commandLibrary, error) {
	if m.Data == nil {
		return commandLibrary{}, errSavedCommandsUnavailable
	}
	return m.folderCommands(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), mc.Principal.Actor(), mc.Principal.ActorKind()), nil
}

func toQuickCommandDTO(rec model.Record) quickCommandDTO {
	return quickCommandDTO{
		ID: rec.String(model.ColID), Name: rec.String(colQuickName), Prompt: rec.String(colQuickPrompt),
		Version: rec.Int(model.ColVersion), CreatedAt: rec.String(model.ColCreatedAt), UpdatedAt: rec.String(model.ColUpdatedAt),
	}
}

// rows are the library's commands inside sc.
func (l commandLibrary) rows(ctx context.Context, sc store.Scope) (store.GenericRepo, []model.Record, error) {
	repo, err := sc.Ext(l.kind)
	if err != nil {
		return nil, nil, err
	}
	recs, err := listAll(ctx, repo, eq(l.column, l.key))
	return repo, recs, err
}

// list answers the commands by name.
func (l commandLibrary) list(ctx context.Context) (quickCommandListDTO, error) {
	var out quickCommandListDTO
	err := l.view(func(sc store.Scope) error {
		_, recs, err := l.rows(ctx, sc)
		for _, rec := range recs {
			out.Items = append(out.Items, toQuickCommandDTO(rec))
		}
		return err
	})
	slices.SortFunc(out.Items, func(a, b quickCommandDTO) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out, err
}

func (l commandLibrary) create(ctx context.Context, in createQuickCommandRequest) (quickCommandDTO, error) {
	var out quickCommandDTO
	name, err := quickCommandName(in.Name)
	if err != nil {
		return out, err
	}
	if err := checkQuickCommandPrompt(in.Prompt); err != nil {
		return out, err
	}
	err = l.mutate(func(sc store.Scope) error {
		repo, recs, err := l.rows(ctx, sc)
		if err != nil {
			return err
		}
		if len(recs) >= maxQuickCommands {
			return conflictErr(fmt.Sprintf("%d commands are saved here already: delete one first", maxQuickCommands))
		}
		if err := nameIsFree(recs, name, ""); err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{l.column: l.key, colQuickName: name, colQuickPrompt: in.Prompt})
		if err != nil {
			return err
		}
		out = toQuickCommandDTO(rec)
		return l.record(ctx, sc, quickCommandCreatedAction, workspaceCommandCreatedAction, rec)
	})
	return out, err
}

func (l commandLibrary) update(ctx context.Context, id string, in updateQuickCommandRequest) (quickCommandDTO, error) {
	var out quickCommandDTO
	if in.Name == nil && in.Prompt == nil {
		return out, badRequest("name or prompt is required")
	}
	if in.Name != nil {
		name, err := quickCommandName(*in.Name)
		if err != nil {
			return out, err
		}
		in.Name = &name
	}
	if in.Prompt != nil {
		if err := checkQuickCommandPrompt(*in.Prompt); err != nil {
			return out, err
		}
	}
	err := l.mutate(func(sc store.Scope) error {
		repo, recs, err := l.rows(ctx, sc)
		if err != nil {
			return err
		}
		rec, err := findQuickCommand(recs, id)
		if err != nil {
			return err
		}
		if in.Version != nil && *in.Version != rec.Int(model.ColVersion) {
			return conflictErr("the command was changed since you read it: read it again")
		}
		name, prompt := rec.String(colQuickName), rec.String(colQuickPrompt)
		if in.Name != nil {
			if err := nameIsFree(recs, *in.Name, id); err != nil {
				return err
			}
			name = *in.Name
		}
		if in.Prompt != nil {
			prompt = *in.Prompt
		}
		if name == rec.String(colQuickName) && prompt == rec.String(colQuickPrompt) {
			out = toQuickCommandDTO(rec)
			return nil // nothing changed, and nothing to record
		}
		rec[colQuickName], rec[colQuickPrompt] = name, prompt
		if rec, err = repo.Update(ctx, rec); err != nil {
			return err
		}
		out = toQuickCommandDTO(rec)
		return l.record(ctx, sc, quickCommandUpdatedAction, workspaceCommandUpdatedAction, rec)
	})
	return out, err
}

func (l commandLibrary) remove(ctx context.Context, id string) error {
	return l.mutate(func(sc store.Scope) error {
		repo, recs, err := l.rows(ctx, sc)
		if err != nil {
			return err
		}
		rec, err := findQuickCommand(recs, id)
		if err != nil {
			return err
		}
		return l.drop(ctx, sc, repo, rec)
	})
}

func (l commandLibrary) drop(ctx context.Context, sc store.Scope, repo store.GenericRepo, rec model.Record) error {
	id, err := model.ParseID(rec.String(model.ColID))
	if err != nil {
		return err
	}
	if err := l.record(ctx, sc, quickCommandDeletedAction, workspaceCommandDeletedAction, rec); err != nil {
		return err
	}
	return repo.Delete(ctx, id)
}

// record writes the change in the audit ledger, in the transaction that makes it: without
// the entry there is no change. The name is stated for a folder's command, which its people
// share, and not for a person's own. own and shared are the change's name in each library.
func (l commandLibrary) record(ctx context.Context, sc store.Scope, own, shared string, rec model.Record) error {
	sum := sha256.Sum256([]byte(rec.String(colQuickPrompt)))
	action, meta := own, map[string]any{"sha256": hex.EncodeToString(sum[:])}
	if l.kind == workspaceCommandKind {
		action, meta["workspace_ref"], meta["name"] = shared, l.key, rec.String(colQuickName)
	}
	_, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: orSystem(l.actor), ActorKind: orSystemKind(l.actorKind),
		Action:     action,
		TargetKind: l.kind, TargetID: model.ID(rec.String(model.ColID)),
		PayloadHash: sum[:], Meta: meta,
	})
	return err
}

func findQuickCommand(recs []model.Record, id string) (model.Record, error) {
	for _, rec := range recs {
		if rec.String(model.ColID) == id {
			return rec, nil
		}
	}
	return nil, errQuickCommandNotFound
}

// nameIsFree refuses a name another command of the library has: two alike in a menu cannot
// be told apart. self is the command being renamed.
func nameIsFree(recs []model.Record, name, self string) error {
	for _, rec := range recs {
		if rec.String(model.ColID) != self && strings.EqualFold(rec.String(colQuickName), name) {
			return conflictErr("a saved command here already has this name")
		}
	}
	return nil
}

// quickCommandName is name as it is kept: a session name's rule (checkRunName), and not empty.
func quickCommandName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", badRequest("name is required")
	}
	return name, checkRunName(name)
}

func checkQuickCommandPrompt(prompt string) error {
	switch {
	case strings.TrimSpace(prompt) == "":
		return badRequest("prompt is required")
	case len(prompt) > maxQuickCommandPromptBytes:
		return badRequest(fmt.Sprintf("prompt must be at most %d bytes", maxQuickCommandPromptBytes))
	case !utf8.ValidString(prompt) || strings.ContainsRune(prompt, 0):
		return badRequest("prompt must be text")
	}
	return nil
}

// forgetFolderCommands deletes what was shared in a folder whose registration has just been
// removed. Its reference is never issued again, so a failure leaves rows no one reaches.
func (m *Module) forgetFolderCommands(ctx context.Context, tenant model.TenantID, ref, actor, actorKind string) {
	ctx = context.WithoutCancel(ctx)
	l := m.folderCommands(ctx, tenant, ref, actor, actorKind)
	if err := l.mutate(func(sc store.Scope) error {
		repo, recs, err := l.rows(ctx, sc)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			if err := l.drop(ctx, sc, repo, rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		m.warnf("sessions: the saved commands of a removed folder were not deleted", "workspace_ref", ref, "err", redactErr(err))
	}
}

// commandsOf finds the library a request is about.
type commandsOf func(*http.Request, api.ModuleContext) (commandLibrary, error)

func (m *Module) listCommands(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, of commandsOf) {
	l, err := of(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out, err := l.list(r.Context())
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// changeableCommands is the library of a request that changes it. A session acts with its
// person's rights: one that could rewrite a saved prompt would choose what a person, or a
// whole folder, sends to their tools next.
func changeableCommands(r *http.Request, mc api.ModuleContext, of commandsOf) (commandLibrary, error) {
	if mc.Principal.SessionIdentity != "" {
		return commandLibrary{}, forbiddenErr("a person saves, changes and deletes commands, not a session")
	}
	return of(r, mc)
}

// changeCommands makes one change at a time, so that two requests of one server cannot both find
// a name free or the last place in a library. Two servers on one database still can: both
// commands are kept.
func (m *Module) changeCommands(change func() (quickCommandDTO, error)) (quickCommandDTO, error) {
	m.savedCommandsMu.Lock()
	defer m.savedCommandsMu.Unlock()
	return change()
}

func (m *Module) createCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, of commandsOf) {
	l, err := changeableCommands(r, mc, of)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var in createQuickCommandRequest
	if !decodeJSONBody(w, r, &in) {
		return
	}
	out, err := m.changeCommands(func() (quickCommandDTO, error) { return l.create(r.Context(), in) })
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (m *Module) updateCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, of commandsOf) {
	l, err := changeableCommands(r, mc, of)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var in updateQuickCommandRequest
	if !decodeJSONBody(w, r, &in) {
		return
	}
	out, err := m.changeCommands(func() (quickCommandDTO, error) { return l.update(r.Context(), chi.URLParam(r, "id"), in) })
	if errors.Is(err, store.ErrConflict) {
		err = conflictErr("the command was changed since you read it: read it again")
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) deleteCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, of commandsOf) {
	l, err := changeableCommands(r, mc, of)
	if err == nil {
		err = l.remove(r.Context(), chi.URLParam(r, "id"))
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListQuickCommands lists the prompts the caller saved for themselves, by name; nobody else reads them.
func (m *Module) handleListQuickCommands(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.listCommands(w, r, mc, ownCommands)
}

// handleCreateQuickCommand saves a prompt under a name for the caller alone, at most 200 of them, and records it in the audit ledger without its text.
func (m *Module) handleCreateQuickCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.createCommand(w, r, mc, ownCommands)
}

// handleUpdateQuickCommand changes the name or the prompt of one of the caller's own saved commands; a version that is no longer the current one is refused.
func (m *Module) handleUpdateQuickCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.updateCommand(w, r, mc, ownCommands)
}

// handleDeleteQuickCommand deletes one of the caller's own saved commands.
func (m *Module) handleDeleteQuickCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.deleteCommand(w, r, mc, ownCommands)
}

// handleListWorkspaceCommands lists the prompts shared in a folder, by name, to everyone who may read the folder.
func (m *Module) handleListWorkspaceCommands(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.listCommands(w, r, mc, m.folderCommandsOf)
}

// handleCreateWorkspaceCommand saves a prompt under a name for everyone who reads the folder, at most 200 of them, and records it in the audit ledger without its text; it takes the right to write in the folder.
func (m *Module) handleCreateWorkspaceCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.createCommand(w, r, mc, m.folderCommandsOf)
}

// handleUpdateWorkspaceCommand changes the name or the prompt of a command shared in a folder; a version that is no longer the current one is refused, so nobody writes over a change they did not see.
func (m *Module) handleUpdateWorkspaceCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.updateCommand(w, r, mc, m.folderCommandsOf)
}

// handleDeleteWorkspaceCommand deletes a command shared in a folder, for everyone.
func (m *Module) handleDeleteWorkspaceCommand(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.deleteCommand(w, r, mc, m.folderCommandsOf)
}

// The names of the changes in the audit ledger, a person's own and a folder's. They are spelled
// out so that scripts/check-audit-action-labels.mjs reads them and holds each to its label.
const (
	quickCommandCreatedAction = "sessions.quick_command.created"
	quickCommandUpdatedAction = "sessions.quick_command.updated"
	quickCommandDeletedAction = "sessions.quick_command.deleted"

	workspaceCommandCreatedAction = "sessions.workspace_command.created"
	workspaceCommandUpdatedAction = "sessions.workspace_command.updated"
	workspaceCommandDeletedAction = "sessions.workspace_command.deleted"
)
