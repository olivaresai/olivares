// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type ctxKey int

const (
	ctxKeyPrincipal ctxKey = iota
	ctxKeyRequestID
	ctxKeyActor
	ctxKeyModuleBoundary
	ctxKeyRequestLog
)

// moduleRequestBoundary is the workspace confinement that applies to the module
// data reached DURING one authorized request (B-03). It travels in the
// context, not only in ModuleContext.Data, because a module also holds the
// boot-time ModuleData handle from UseData: 48 of the 610 module HTTP handlers
// reach the store through a method that uses that handle instead of mc.Data
// (e.g. sessions handleGetRun → getRun → loadRun), so confining only mc.Data
// would close the List class and leave the Get-by-id class open.
//
// It is installed AFTER authorization, so the authorization machinery's own
// reads keep engine authority, and it is keyed by tenant so it can never be
// mistaken for a confinement in another tenant's unit of work.
type moduleRequestBoundary struct {
	tenant    model.TenantID
	workspace model.ID
	// who is the confined person for their grants: what the confined Scope's allowlist
	// needs to admit the organization's folders granted to them (store.ConfinedReads).
	who store.GrantSubjects
	// owner is the confined caller's account id (zero for a caller who is no
	// person): the one person whose own rows the confined store admits
	// (store.ConfineWorkspaceFor).
	owner model.ID
}

// confinedFolderGrants reads the grants that admit a confined person to the organization's
// folders outside their department (store.ConfinedReads, entry 1). The composition root
// installs the governance module's reader once at boot; it reads only the transaction it is
// handed, so one reader serves every engine of a process. With none installed a confined
// person sees their department's folders and no other.
var confinedFolderGrants atomic.Pointer[store.ConfinedFolderGrants]

// UseConfinedFolderGrants installs the reader of the grants that admit a confined person to
// the organization's folders.
func UseConfinedFolderGrants(read store.ConfinedFolderGrants) {
	confinedFolderGrants.Store(&read)
}

// withModuleRequestBoundary marks ctx with p's workspace confinement in tenant,
// if any. An unconfined principal returns ctx unchanged. Superadmin attribution
// does not lift a stored workspace boundary when acting inside a tenant.
func withModuleRequestBoundary(ctx context.Context, tenant model.TenantID, p auth.Principal) context.Context {
	ws, confined := p.ConfinedWorkspaceIn(tenant)
	if !confined {
		return ctx
	}
	var owner model.ID
	if p.Kind == auth.KindUser && p.AgentIdentity == "" && !p.IsLocalOperator() {
		owner = p.UserID
	}
	return context.WithValue(ctx, ctxKeyModuleBoundary, moduleRequestBoundary{
		tenant: tenant, workspace: ws,
		who:   store.GrantSubjects{User: p.UserID, Groups: p.GroupsIn(tenant)},
		owner: owner,
	})
}

// moduleBoundaryFrom returns the confined workspace marked on ctx for tenant.
// A boundary recorded for a DIFFERENT tenant does not apply: the caller is in
// another unit of work, and carrying it over would confine (or fail to confine)
// on the strength of an unrelated membership.
func moduleBoundaryFrom(ctx context.Context, tenant model.TenantID) (moduleRequestBoundary, bool) {
	b, ok := ctx.Value(ctxKeyModuleBoundary).(moduleRequestBoundary)
	if !ok || b.tenant != tenant || b.workspace.IsZero() {
		return moduleRequestBoundary{}, false
	}
	return b, true
}

// confinedReads is what the confined Scope's allowlist needs about the person of b, the rows
// the request's own admission named on ctx (WithAdmittedRow) and the launch's own session
// records (WithLaunchRecords).
func (b moduleRequestBoundary) confinedReads(ctx context.Context) store.ConfinedReads {
	reads := store.ConfinedReads{Who: b.who}
	if read := confinedFolderGrants.Load(); read != nil {
		reads.FolderGrants = *read
	}
	if admitted, ok := ctx.Value(ctxKeyAdmittedRows).(map[model.Kind][]model.ID); ok {
		reads.Admitted = admitted
	}
	if launch, ok := ctx.Value(ctxKeyLaunchRecords).(store.LaunchRecords); ok {
		reads.Launch = launch
	}
	return reads
}

type admittedRowsKey struct{}

// ctxKeyAdmittedRows holds the rows a request's own admission named (WithAdmittedRow).
var ctxKeyAdmittedRows = admittedRowsKey{}

// WithAdmittedRow marks ctx with a row the request's own admission named (a launch's provider
// profile, which its assignment admitted), so the confined Scope of a person confined to a
// department answers exactly that row, read-only, in the request's later transactions: the
// launch re-reads it there to prove it unchanged (store.ConfinedReads.Admitted). Only the
// engine marks it, after the admission; nothing a caller sends reaches it.
func WithAdmittedRow(ctx context.Context, kind model.Kind, id model.ID) context.Context {
	if id.IsZero() {
		return ctx
	}
	prev, _ := ctx.Value(ctxKeyAdmittedRows).(map[model.Kind][]model.ID)
	next := make(map[model.Kind][]model.ID, len(prev)+1)
	for k, v := range prev {
		next[k] = v
	}
	next[kind] = append(append([]model.ID(nil), prev[kind]...), id)
	return context.WithValue(ctx, ctxKeyAdmittedRows, next)
}

type launchRecordsKey struct{}

// ctxKeyLaunchRecords holds a launch's own session records (WithLaunchRecords).
var ctxKeyLaunchRecords = launchRecordsKey{}

// WithLaunchRecords marks ctx with a launch's own session records: the run's alias, the
// identities it resolves through and the workspace they name, which the engine read by id
// with its own authority. The confined Scope of a person confined to a department then
// answers a Get of exactly those ids, read-only, in the launch's later transactions, so the
// launch's save re-reads them under its own lock (store.ConfinedReads.Launch). Only the
// engine marks it, after the launch was authorized; nothing a caller sends reaches it.
func WithLaunchRecords(ctx context.Context, records store.LaunchRecords) context.Context {
	return context.WithValue(ctx, ctxKeyLaunchRecords, records)
}

// actorHolder is a request-scoped mutable cell: the access-log middleware (which
// wraps everything) installs it, and the authenticate middleware (which runs
// inside) fills it, so the access log can attribute the request to the real
// principal even though it logs after the handler returns. One request, one
// goroutine — no synchronization needed.
type actorHolder struct{ actor string }

func withActorHolder(ctx context.Context) (context.Context, *actorHolder) {
	h := &actorHolder{actor: "anonymous"}
	return context.WithValue(ctx, ctxKeyActor, h), h
}

func actorHolderFrom(ctx context.Context) *actorHolder {
	h, _ := ctx.Value(ctxKeyActor).(*actorHolder)
	return h
}

// withPrincipal returns a context carrying the authenticated principal (zero
// value means anonymous).
func withPrincipal(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, ctxKeyPrincipal, p)
}

// principalFrom returns the principal in ctx and whether one is present (non-anonymous).
func principalFrom(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(ctxKeyPrincipal).(auth.Principal)
	if !ok || p.Kind == "" {
		return auth.Principal{}, false
	}
	return p, true
}

// DetachRequestContext strips this package's REQUEST-SCOPED authority from ctx —
// the authenticated principal, access-log actor and module boundary — preserving
// everything else, including cancellation, deadline and the request id (so a
// loopback's log line still correlates with the request that caused it).
//
// It exists for the composition root's in-process loopbacks (the approval
// bridge and friends), which call the engine's own handler with the LIVE
// request context. Those callers all present their own service credential, and
// the authenticate middleware overwrites the principal from that header, so
// today nothing inherits ambient authority. But the middleware passes a request
// through UNCHANGED when it carries no Authorization header — so a future
// loopback that forgot its credential would silently execute as whoever
// happened to be making the outer request. Stripping the authority at the seam
// makes that impossible rather than merely unlikely: a loopback authenticates
// on its own credential, or it is anonymous.
func DetachRequestContext(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	ctx = context.WithValue(context.WithValue(ctx, ctxKeyPrincipal, nil), ctxKeyActor, nil)
	return context.WithValue(ctx, ctxKeyModuleBoundary, nil)
}

// withRequestID returns a context carrying the request id.
func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKeyRequestID, id)
}

// requestID returns the request id in ctx, or "".
func requestID(ctx context.Context) string {
	id, _ := ctx.Value(ctxKeyRequestID).(string)
	return id
}

// requestLog is what a line about a request needs where no *Server is at hand
// (LogRequestFailed): the server's own logger, which the console's log page reads too, and
// the path as logs may hold it.
type requestLog struct {
	log  *slog.Logger
	path string
}

// withRequestLog returns a context carrying the request's log.
func withRequestLog(ctx context.Context, log *slog.Logger, path string) context.Context {
	return context.WithValue(ctx, ctxKeyRequestLog, requestLog{log: log, path: logPath(path)})
}
