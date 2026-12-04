// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// launch_records.go: the records a launch's save re-reads to prove the run's communication
// workspace (the K3 stamp, validateRuntimeCredentialStampWithin).
//
// The workspace is derived from the engine's own records of the session: the run's operated
// alias, the identity rows it resolves through (merge hops) and the workspace the last one
// names. None of them is a department's row, so a person confined to a department reads none
// of them through their own Scope, and the save runs in that Scope. The engine therefore
// reads them by id with its own authority before the save, marks exactly those ids on the
// save's context (api.WithLaunchRecords, entry 3 of core/store/workspace_confined_reads.go),
// and the save re-reads each one by id under its own lock and re-verifies every link: the
// alias's provider, external id and sid, each identity's sid and merged_into, the last
// identity's workspace. A change between the two reads refuses the launch, as the query proof
// did. The alias's natural key is unique (sessions_alias_provider_external_uniq), so the row
// read by id is the one the query would have found.

// launchRecords are one launch's own session records, read with the engine's authority.
type launchRecords struct {
	runRef, sid string
	alias       model.ID
	// chain is the identity the alias names, then each merge hop; the last one is sid's.
	chain     []launchIdentity
	workspace model.ID
}

type launchIdentity struct {
	id  model.ID
	sid string
}

type launchRecordsKey struct{}

// withLaunchRecords reads the launch's own session records of runRef and sid with the
// engine's authority and marks them on ctx for the launch's save (communicationWorkspaceWithin).
// The launch itself was authorized for the caller before.
func (m *Module) withLaunchRecords(ctx context.Context, tenant model.TenantID, runRef, sid string) (context.Context, error) {
	records, err := m.readLaunchRecords(ctx, tenant, runRef, sid)
	if err != nil {
		return ctx, err
	}
	ids := make([]model.ID, len(records.chain))
	for i, hop := range records.chain {
		ids[i] = hop.id
	}
	ctx = api.WithLaunchRecords(ctx, store.LaunchRecords{
		Rows:      map[model.Kind][]model.ID{aliasKind: {records.alias}, identityKind: ids},
		Workspace: records.workspace,
	})
	return context.WithValue(ctx, launchRecordsKey{}, records), nil
}

// readLaunchRecords is the engine's read of the launch's own session records (launchConfig).
func (m *Module) readLaunchRecords(ctx context.Context, tenant model.TenantID, runRef, sid string) (launchRecords, error) {
	if m.Data == nil {
		return launchRecords{}, &runErr{http.StatusServiceUnavailable, "session identity is not available"}
	}
	read := launchConfig(ctx)
	var records launchRecords
	err := m.Data.View(read, tenant, func(sc store.Scope) error {
		var err error
		records, err = readLaunchRecordsWithin(read, sc, runRef, sid)
		return err
	})
	if err != nil {
		return launchRecords{}, denyClosedErr("communication credential workspace is not provable", err)
	}
	if !validRuntimeUUIDv7(records.workspace.String()) {
		return launchRecords{}, forbiddenErr("communication credential workspace is invalid (fail-closed)")
	}
	return records, nil
}

// readLaunchRecordsWithin finds the records by their natural keys in sc: the operated alias
// of runRef, the identities it resolves through (resolveMerge's walk) and their workspace (a
// NULL identity workspace is the tenant default).
func readLaunchRecordsWithin(ctx context.Context, sc store.Scope, runRef, sid string) (launchRecords, error) {
	alias, found, err := findAlias(ctx, sc, ProviderOperated, runRef)
	if err != nil {
		return launchRecords{}, err
	}
	if !found {
		return launchRecords{}, fmt.Errorf("sessions: operated run alias is absent")
	}
	records := launchRecords{runRef: runRef, sid: sid, alias: model.ID(alias.String(model.ColID))}
	seen := make(map[string]bool, maxMergeHops)
	for at := alias.String(colAliasSID); ; {
		if len(records.chain) == maxMergeHops {
			return launchRecords{}, fmt.Errorf("%w: exceeded %d hops", ErrMergeCycle, maxMergeHops)
		}
		if seen[at] {
			return launchRecords{}, fmt.Errorf("%w: at %s", ErrMergeCycle, at)
		}
		seen[at] = true
		identity, found, err := findIdentity(ctx, sc, at)
		if err != nil {
			return launchRecords{}, err
		}
		if !found {
			return launchRecords{}, fmt.Errorf("sessions: canonical session identity is absent")
		}
		records.chain = append(records.chain, launchIdentity{id: model.ID(identity.String(model.ColID)), sid: at})
		if next := identity.String(colMergedInto); next != "" {
			at = next
			continue
		}
		if at != sid {
			return launchRecords{}, fmt.Errorf("sessions: operated run alias does not match the live Claim")
		}
		if raw := identity.String(colIDWorkspaceID); raw != "" {
			workspaceID, err := model.ParseID(raw)
			if err != nil {
				return launchRecords{}, err
			}
			if _, err := sc.Workspaces().Get(ctx, workspaceID); err != nil {
				return launchRecords{}, err
			}
			records.workspace = workspaceID
			return records, nil
		}
		workspace, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return launchRecords{}, err
		}
		records.workspace = workspace.ID
		return records, nil
	}
}

// launchRecordsFor returns the records ctx was marked with for runRef and sid.
func launchRecordsFor(ctx context.Context, runRef, sid string) (launchRecords, bool) {
	records, ok := ctx.Value(launchRecordsKey{}).(launchRecords)
	if !ok || records.runRef != runRef || records.sid != sid {
		return launchRecords{}, false
	}
	return records, true
}

// workspaceWithin re-reads the records by id in sc, the launch's save, and proves each link
// unchanged since the engine read them: the run's communication workspace.
func (r launchRecords) workspaceWithin(ctx context.Context, sc store.Scope) (model.ID, error) {
	aliases, err := sc.Ext(aliasKind)
	if err != nil {
		return "", err
	}
	alias, err := aliases.Get(ctx, r.alias)
	if err != nil {
		return "", fmt.Errorf("sessions: operated run alias is absent: %w", err)
	}
	if alias.String(colProvider) != ProviderOperated || alias.String(colExternalID) != r.runRef {
		return "", fmt.Errorf("sessions: operated run alias changed before launch")
	}
	identities, err := sc.Ext(identityKind)
	if err != nil {
		return "", err
	}
	want := alias.String(colAliasSID)
	var last model.Record
	for _, hop := range r.chain {
		if hop.sid != want {
			return "", fmt.Errorf("sessions: operated run alias does not match the live Claim")
		}
		identity, err := identities.Get(ctx, hop.id)
		if err != nil {
			return "", fmt.Errorf("sessions: canonical session identity is absent: %w", err)
		}
		if identity.String(colSID) != hop.sid {
			return "", fmt.Errorf("sessions: canonical session identity changed before launch")
		}
		want, last = identity.String(colMergedInto), identity
	}
	if want != "" || len(r.chain) == 0 || r.chain[len(r.chain)-1].sid != r.sid {
		return "", fmt.Errorf("sessions: operated run alias does not match the live Claim")
	}
	workspace, err := sc.Workspaces().Get(ctx, r.workspace)
	if err != nil {
		return "", err
	}
	if raw := last.String(colIDWorkspaceID); raw != "" {
		if raw != r.workspace.String() {
			return "", fmt.Errorf("sessions: communication workspace changed before launch")
		}
	} else if workspace.Slug != model.DefaultWorkspaceSlug {
		return "", fmt.Errorf("sessions: communication workspace changed before launch")
	}
	return r.workspace, nil
}
