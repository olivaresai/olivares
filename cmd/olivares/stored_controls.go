// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	schemarecording "github.com/olivaresai/olivares/modules/schema/recording"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Stored controls a build may not enforce (modules/sessions
// stored_controls.go, core/auth stored_restriction.go).
//
// Each control below is stored in the open-core store, or in the deployment's configuration,
// by a build that enforces it (Olivares AI Business). A build that does not carry its enforcer
// keeps it as a refusal of what it governs, closed to everyone but the administrators, until an
// administrator lifts it or the edition is installed:
//
//   - login-posture: sign-in is open only to administrators (core/auth guardNewLoginSession);
//   - managed-scim: a member's removal is refused (auth SetMemberRemovalGuard);
//   - tool-pins: a tool whose definition differs from its stored pin is left out of the tool
//     list and its call is refused (storedToolPins, the MCP gateway's verifier where the
//     build pins nothing);
//   - department-policies: an approval or a DLP decision for a person an assigned policy
//     reaches is refused (storedDepartmentPolicies, the policy resolver where the build
//     selects none);
//   - recording: a call on a recorded surface is refused (storedRecordingGate, the API's
//     recorder where the build records nothing);
//   - decoys: the start, olivares doctor and the console say that no decoy is planted.
//
// Which build enforces each is read from what is wired, never from a license: the controls
// apply in every build that lacks the enforcer.

// envDecoyCredentialsConfig names the decoy-credentials configuration file (Business).
const envDecoyCredentialsConfig = "OLIVARES_DECOY_CREDENTIALS_CONFIG"

// isTenantAdministrator reports whether p administers tenant: a superadmin, or an
// administrator or owner of the organization who is not confined to a workspace.
func isTenantAdministrator(p auth.Principal, tenant model.TenantID) bool {
	if _, confined := p.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	if p.Superadmin {
		return true
	}
	role, _ := p.RoleIn(tenant)
	return role == auth.RoleAdmin || role == auth.RoleOwner
}

// registerStoredControls registers the six controls on the sessions module and installs the
// enforcement points that are not wired at construction. It runs at boot, before the API
// serves.
func (b *bootState) registerStoredControls(ctx context.Context) {
	sm := b.set.sessions
	inForce := func(ctx context.Context, tenant model.TenantID, key string) (bool, error) {
		if sm == nil {
			// No sessions module: nothing can lift a control, so a stored one holds.
			return true, nil
		}
		on, _, err := sm.StoredControlInForce(ctx, tenant, key)
		return on, err
	}
	// Managed SCIM: a member's removal would not reach the target.
	if thisEdition.managedSCIM == nil && b.authr != nil {
		b.authr.SetMemberRemovalGuard(func(ctx context.Context, tenant model.TenantID) error {
			stored, err := managedSCIMTarget(ctx, b.st, tenant)
			if err != nil {
				return errors.Join(auth.StoredRestrictionError{Control: auth.ControlManagedSCIM}, err)
			}
			if len(stored) == 0 {
				return nil
			}
			on, err := inForce(ctx, tenant, auth.ControlManagedSCIM)
			if err != nil || on {
				return errors.Join(auth.StoredRestrictionError{Control: auth.ControlManagedSCIM}, err)
			}
			return nil
		})
	}
	if pins, ok := b.set.pinVerifier.(*storedToolPins); ok {
		pins.bind(b.st, inForce)
	}
	if rec, ok := b.storedRecording.(*storedRecordingGate); ok {
		rec.bind(b.st, inForce)
	}
	if rec, ok := b.set.recorder.(interface {
		SetStoredControlLifted(func(context.Context, model.TenantID) (bool, error))
	}); ok {
		rec.SetStoredControlLifted(func(ctx context.Context, tenant model.TenantID) (bool, error) {
			on, err := inForce(ctx, tenant, auth.ControlRecording)
			return !on, err
		})
	}
	defer func() {
		if len(b.decoysStored()) == 0 || b.sessionDecoys != nil {
			return
		}
		if on, err := inForce(ctx, model.SystemTenantID, auth.ControlDecoys); err == nil && !on {
			return
		}
		b.log.Warn("decoy credentials: "+auth.StoredRestrictionRefusal(auth.ControlDecoys), "key", envDecoyCredentialsConfig, "edition", thisEdition.name)
	}()
	if sm == nil {
		return
	}
	sm.UseStoredControl(auth.ControlLoginPosture, sessions.StoredControl{
		Edition: license.EditionBusiness, Deployment: true,
		Read: func(ctx context.Context, _ model.TenantID) (sessions.StoredControlState, error) {
			if b.authr == nil {
				return sessions.StoredControlState{}, nil
			}
			p, err := b.authr.StoredLoginPosture(ctx)
			if err != nil {
				return sessions.StoredControlState{}, err
			}
			state := sessions.StoredControlState{Enforced: p.Enforced}
			// A posture no enforcing build ever ran over is not a refusal: nothing was lost.
			if !p.Enforced && !p.Refused {
				return state, nil
			}
			if p.RequireSSO {
				state.Stored = append(state.Stored, sessions.StoredItem{Kind: "require_sso", Ref: "on"})
			}
			for _, cidr := range p.NetworkAllowCIDRs {
				state.Stored = append(state.Stored, sessions.StoredItem{Kind: "network_allow_cidr", Ref: cidr})
			}
			return state, nil
		},
		Lift: func(ctx context.Context, admin auth.Principal) (bool, error) {
			if b.fedSvc == nil {
				return false, errors.New("login posture: the federation service is not wired")
			}
			return b.fedSvc.LiftLoginPosture(ctx, admin)
		},
	})
	sm.UseStoredControl(auth.ControlManagedSCIM, sessions.StoredControl{
		Edition: license.EditionBusiness,
		Read: func(ctx context.Context, tenant model.TenantID) (sessions.StoredControlState, error) {
			stored, err := managedSCIMTarget(ctx, b.st, tenant)
			return sessions.StoredControlState{Enforced: thisEdition.managedSCIM != nil, Stored: stored}, err
		},
	})
	_, keptPins := b.set.pinVerifier.(*storedToolPins)
	sm.UseStoredControl(auth.ControlToolPins, sessions.StoredControl{
		Edition: license.EditionBusiness,
		Read: func(ctx context.Context, tenant model.TenantID) (sessions.StoredControlState, error) {
			stored, err := storedToolPinItems(ctx, b.st, tenant)
			return sessions.StoredControlState{Enforced: !keptPins, Stored: stored}, err
		},
	})
	sm.UseStoredControl(auth.ControlDepartmentPolicies, sessions.StoredControl{
		Edition: license.EditionBusiness,
		Read: func(ctx context.Context, tenant model.TenantID) (sessions.StoredControlState, error) {
			enforced := thisEdition.policyResolver != nil
			if b.st == nil || tenant.IsZero() || tenant.IsSystem() {
				return sessions.StoredControlState{Enforced: enforced}, nil
			}
			var stored []sessions.StoredItem
			err := b.st.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
				_, items, err := departmentPolicyAssignments(ctx, sc, "")
				stored = items
				return err
			})
			return sessions.StoredControlState{Enforced: enforced, Stored: stored}, err
		},
	})
	sm.UseStoredControl(auth.ControlRecording, sessions.StoredControl{
		Edition: license.EditionBusiness,
		Read: func(ctx context.Context, tenant model.TenantID) (sessions.StoredControlState, error) {
			namespaces, err := recordedNamespaces(ctx, b.st, tenant)
			enforced := b.set.recorder != nil && thisEdition.grantEdition != nil && license.EditionCovers(thisEdition.grantEdition(), license.EditionBusiness)
			state := sessions.StoredControlState{Enforced: enforced}
			for _, ns := range namespaces {
				state.Stored = append(state.Stored, sessions.StoredItem{Kind: "recorded_namespace", Ref: ns})
			}
			return state, err
		},
	})
	sm.UseStoredControl(auth.ControlDecoys, sessions.StoredControl{
		Edition: license.EditionBusiness, Deployment: true,
		Read: func(context.Context, model.TenantID) (sessions.StoredControlState, error) {
			return sessions.StoredControlState{Enforced: b.sessionDecoys != nil, Stored: b.decoysStored()}, nil
		},
	})
}

// decoysStored is the deployment's decoy configuration as a stored item: the file it names and
// a digest of what it holds, so a changed file is in force again after a lift.
func (b *bootState) decoysStored() []sessions.StoredItem {
	return decoyConfigItems(osGetenv)
}

func decoyConfigItems(getenv func(string) string) []sessions.StoredItem {
	path := strings.TrimSpace(getenv(envDecoyCredentialsConfig))
	if path == "" {
		return nil
	}
	sum := sha256.New()
	sum.Write([]byte(path))
	if raw, err := os.ReadFile(path); err == nil {
		sum.Write(raw)
	}
	return []sessions.StoredItem{{Kind: "decoy_config", Ref: path, Name: "sha256:" + hex.EncodeToString(sum.Sum(nil))[:16]}}
}

// managedSCIMTarget is tenant's stored managed SCIM target, if any.
func managedSCIMTarget(ctx context.Context, st store.Store, tenant model.TenantID) ([]sessions.StoredItem, error) {
	if st == nil || tenant.IsZero() || tenant.IsSystem() {
		return nil, nil
	}
	var out []sessions.StoredItem
	err := st.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		org, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		raw, ok := org.Settings["managed_scim"]
		if !ok || raw == nil {
			return nil
		}
		endpoint := "configured"
		if cfg, ok := raw.(map[string]any); ok {
			if e, ok := cfg["endpoint"].(string); ok && strings.TrimSpace(e) != "" {
				endpoint = e
			}
		}
		out = append(out, sessions.StoredItem{Kind: "managed_scim_target", Ref: endpoint})
		return nil
	})
	return out, err
}

// toolPinKind's rows: tool and fingerprint (toolpinpersist.go).
func storedToolPinItems(ctx context.Context, st store.Store, tenant model.TenantID) ([]sessions.StoredItem, error) {
	if st == nil || tenant.IsZero() || tenant.IsSystem() {
		return nil, nil
	}
	var out []sessions.StoredItem
	err := st.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(toolPinKind)
		if errors.Is(err, store.ErrUnknownEntity) {
			return nil
		}
		if err != nil {
			return err
		}
		return store.WalkPages(ctx, repo.List, model.Query{Limit: 200, Sort: []model.Sort{{Column: colTPTool}}}, store.UnboundedRows, func(page []model.Record) error {
			for _, rec := range page {
				fp, _ := decodeStoredToolPinFingerprint(rec.String(colTPFingerprint))
				out = append(out, sessions.StoredItem{Kind: "tool_pin", Ref: rec.String(colTPTool), Name: fp})
			}
			return nil
		})
	})
	return out, err
}

// gatewayPinVerifier is the MCP gateway's verifier: the edition's, or, in a build that pins
// nothing, the one that keeps the pins an organization stored (bound at boot).
func gatewayPinVerifier(edition mcpc.ToolPinVerifier) mcpc.ToolPinVerifier {
	if edition != nil {
		return edition
	}
	return &storedToolPins{}
}

// apiRecorder is the API's recorder: the edition's, or, in a build that records nothing, the
// gate that keeps an organization's required recording (bound in registerStoredControls).
func (b *bootState) apiRecorder() api.SessionRecorder {
	if rec := sessionRecorderOf(b.set.recorder, b.liveProfile.Active); rec != nil {
		return rec
	}
	if b.storedRecording == nil {
		b.storedRecording = &storedRecordingGate{}
	}
	return b.storedRecording
}

// storedToolPins is the MCP gateway's tool-pin verifier in a build that pins nothing: it keeps
// the pins an organization stored under a build that pins, and refuses a call whose fingerprint
// differs from its tool's stored pin, as that build does, until an administrator lifts the
// stored pins or Olivares AI Business is installed. It learns no pin, and a tool without one is
// called unverified, as with no verifier.
type storedToolPins struct {
	mu      sync.RWMutex
	st      store.Store
	inForce func(context.Context, model.TenantID, string) (bool, error)
}

func (p *storedToolPins) bind(st store.Store, inForce func(context.Context, model.TenantID, string) (bool, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.st, p.inForce = st, inForce
}

func (p *storedToolPins) pinned(ctx context.Context, server, tool string) (string, bool, error) {
	p.mu.RLock()
	st := p.st
	p.mu.RUnlock()
	if st == nil {
		return "", false, errors.New("tool pins: the store is not bound yet")
	}
	fp, found := "", false
	err := st.View(api.EngineAuthority(ctx), model.TenantID(server), func(sc store.Scope) error {
		repo, err := sc.Ext(toolPinKind)
		if errors.Is(err, store.ErrUnknownEntity) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: colTPTool, Op: model.OpEq, Value: tool}}, Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		fp, found = rows[0].String(colTPFingerprint), true
		return nil
	})
	return fp, found, err
}

// PinStored reports whether the organization stored a pin for tool (mcpc.StoredToolPins)
// and stored pins are still in force (not lifted). Checking inForce here ensures a
// lifted pin is honored immediately without requiring a successful tools/list first.
func (p *storedToolPins) PinStored(ctx context.Context, server, tool string) (bool, error) {
	_, found, err := p.pinned(ctx, server, tool)
	if err != nil || !found {
		return false, err
	}
	p.mu.RLock()
	inForce := p.inForce
	p.mu.RUnlock()
	if inForce != nil {
		on, err := inForce(ctx, model.TenantID(server), auth.ControlToolPins)
		if err != nil {
			return false, err
		}
		if !on {
			return false, nil
		}
	}
	return true, nil
}

// VerifyToolPin implements mcpc.ToolPinTypedVerifier so the gateway can distinguish
// a legacy pre-1.0.4 stored pin (or an unreadable value) from a definition mismatch
// without searching the refusal reason text.
func (p *storedToolPins) VerifyToolPin(ctx context.Context, server, tool, legacyTool, fingerprint string) (mcpc.ToolPinDecision, error) {
	pin, found, err := p.pinned(ctx, server, tool)
	if err != nil {
		return mcpc.ToolPinDecision{}, err
	}
	if !found && legacyTool != "" && legacyTool != tool {
		pin, found, err = p.pinned(ctx, server, legacyTool)
		if err != nil {
			return mcpc.ToolPinDecision{}, err
		}
	}
	var decision mcpc.ToolPinDecision // refused until a check below allows it
	if !found {
		decision.Allowed, decision.Reason = true, "pin matches"
		return decision, nil
	}
	decoded, state := decodeStoredToolPinFingerprint(pin)
	if state == mcpc.PinStateDefinition && decoded == fingerprint {
		decision.Allowed, decision.Reason = true, "pin matches"
		return decision, nil
	}
	p.mu.RLock()
	inForce := p.inForce
	p.mu.RUnlock()
	if inForce != nil {
		on, err := inForce(ctx, model.TenantID(server), auth.ControlToolPins)
		if err != nil {
			return mcpc.ToolPinDecision{}, err
		}
		if !on {
			decision.Allowed, decision.Reason = true, "stored pins lifted"
			return decision, nil
		}
	}
	switch state {
	case mcpc.PinStateLegacy, mcpc.PinStateLegacyRepinOnUse, mcpc.PinStateLegacyApprovalRequired:
		return mcpc.ToolPinDecision{
			Allowed:     false,
			Reason:      "pin stored by an earlier version, which this build cannot review or re-pin",
			RefusalKind: mcpc.PinRefusalStoredLegacy,
		}, nil
	case mcpc.PinStatePendingApproval:
		return mcpc.ToolPinDecision{
			Allowed:     false,
			Reason:      "pin pending approval under a licensed build, which this build cannot review",
			RefusalKind: mcpc.PinRefusalStoredPending,
		}, nil
	case mcpc.PinStateUnreadable:
		return mcpc.ToolPinDecision{
			Allowed:     false,
			Reason:      "stored pin unreadable, which this build cannot review or re-pin",
			RefusalKind: mcpc.PinRefusalUnreadable,
		}, nil
	default:
		return mcpc.ToolPinDecision{
			Allowed:     false,
			Reason:      "definition differs from the stored pin, which this build cannot review or re-pin",
			RefusalKind: mcpc.PinRefusalMismatch,
		}, nil
	}
}

// HoldsPin implements mcpc.KeptToolPins: a pin this build can hold a session's tool to, or
// cannot read, while stored pins are in force.
func (p *storedToolPins) HoldsPin(ctx context.Context, server, tool string) (bool, error) {
	pin, found, err := p.pinned(ctx, server, tool)
	if err != nil || !found {
		return false, err
	}
	if _, state := decodeStoredToolPinFingerprint(pin); state != mcpc.PinStateDefinition && state != mcpc.PinStateUnreadable {
		return false, nil
	}
	return p.PinStored(ctx, server, tool)
}

// VerifyKeptPin implements mcpc.KeptToolPins.
func (p *storedToolPins) VerifyKeptPin(ctx context.Context, server, tool, fingerprint string) (mcpc.ToolPinDecision, error) {
	return p.VerifyToolPin(ctx, server, tool, "", fingerprint)
}

// Verify allows a call whose fingerprint is the stored pin's, and refuses another while the
// stored pins are in force. An error refuses (the gateway is deny-closed).
func (p *storedToolPins) Verify(ctx context.Context, server, tool, fingerprint string) (bool, string, error) {
	pin, found, err := p.pinned(ctx, server, tool)
	if err != nil {
		return false, "", err
	}
	if !found {
		return true, "pin matches", nil
	}
	decoded, state := decodeStoredToolPinFingerprint(pin)
	if state == mcpc.PinStateDefinition && decoded == fingerprint {
		return true, "pin matches", nil
	}
	p.mu.RLock()
	inForce := p.inForce
	p.mu.RUnlock()
	if inForce != nil {
		on, err := inForce(ctx, model.TenantID(server), auth.ControlToolPins)
		if err != nil {
			return false, "", err
		}
		if !on {
			return true, "stored pins lifted", nil
		}
	}
	return false, "definition differs from the stored pin, which this build cannot review or re-pin", nil
}

// RecordPin refuses: this build pins nothing.
func (*storedToolPins) RecordPin(context.Context, string, string, string) error {
	return errors.New("tool pins: this build does not pin tools; install Olivares AI Business to review or re-pin them")
}

// PinRefusalMessage is the refusal a caller reads (mcpc.ToolPinRefusalMessenger).
func (*storedToolPins) PinRefusalMessage() string {
	return auth.StoredRestrictionRefusal(auth.ControlToolPins)
}

// departmentPolicyAssignments reads the enabled, unexpired assignments of an approval policy or
// a DLP ruleset in sc, all of them as stored items, and those of sourceType ("" for both).
func departmentPolicyAssignments(ctx context.Context, sc store.Scope, sourceType string) ([]model.Record, []sessions.StoredItem, error) {
	repo, err := sc.Ext(schemasourcescope.BindingKind)
	if errors.Is(err, store.ErrUnknownEntity) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	var rows []model.Record
	var items []sessions.StoredItem
	for _, kind := range []string{schemasourcescope.SourceApprovalPolicy, schemasourcescope.SourceDLPRuleset} {
		if err := store.WalkPages(ctx, repo.List, model.Query{
			Filters: []model.Filter{{Column: schemasourcescope.ColSourceType, Op: model.OpEq, Value: kind}},
			Limit:   200, Sort: []model.Sort{{Column: model.ColID}},
		}, store.UnboundedRows, func(page []model.Record) error {
			for _, rec := range page {
				if !rec.Bool(schemasourcescope.ColEnabled) {
					continue
				}
				if exp := rec.String(schemasourcescope.ColExpiresAt); exp != "" {
					if t, err := time.Parse(time.RFC3339Nano, exp); err == nil && !now.Before(t) {
						continue
					}
				}
				items = append(items, sessions.StoredItem{
					Kind: kind, Ref: rec.String(schemasourcescope.ColSourceRef),
					Name: rec.String(schemasourcescope.ColScopeTree) + ":" + rec.String(schemasourcescope.ColScopeRef),
				})
				if sourceType == "" || sourceType == kind {
					rows = append(rows, rec)
				}
			}
			return nil
		}); err != nil {
			return nil, nil, err
		}
	}
	return rows, items, nil
}

// storedDepartmentPolicies is the policy resolver of a build that selects no policy by
// department: it keeps the approval policies and DLP rulesets an organization assigned to a
// department, a group, a role or a person under a build that selects them. A person such an
// assignment reaches is refused the decision it governs (a resolver error fails closed) until
// an administrator lifts the assignments or Olivares AI Business is installed; everyone else,
// and the administrators, keep the tenant-wide policies. A person whose memberships this
// decision cannot see (the request is not theirs) is refused wherever an assignment names a
// group, a role or a department: the build cannot tell whether it reaches them.
type storedDepartmentPolicies struct{}

func (storedDepartmentPolicies) ApprovalPolicies(ctx context.Context, sc store.Scope, userID string) ([]model.Policy, bool, error) {
	return nil, false, departmentPolicyRefusal(ctx, sc, userID, schemasourcescope.SourceApprovalPolicy)
}

func (storedDepartmentPolicies) DLPRules(ctx context.Context, sc store.Scope, userID string) ([]model.Record, bool, error) {
	return nil, false, departmentPolicyRefusal(ctx, sc, userID, schemasourcescope.SourceDLPRuleset)
}

// departmentPolicyRefusal reads everything inside sc: the resolver runs inside the caller's
// transaction, where a second one would deadlock the single-connection store.
func departmentPolicyRefusal(ctx context.Context, sc store.Scope, userID, sourceType string) error {
	if userID == "" {
		return nil
	}
	rows, items, err := departmentPolicyAssignments(ctx, sc, sourceType)
	if err != nil || len(rows) == 0 {
		return err
	}
	lifted, err := sessions.StoredControlLiftedIn(ctx, sc, auth.ControlDepartmentPolicies, sessions.StoredControlState{Stored: items})
	if err != nil || lifted {
		return err
	}
	p, known := api.RequestPrincipal(ctx)
	return departmentPolicyReaches(ctx, sc, rows, userID, p, known && p.UserID.String() == userID)
}

// departmentPolicyReaches refuses userID when one of the assignments rows reaches them: p is
// the person or an API token of theirs, when known (the request is theirs); otherwise a group,
// role or department assignment is taken to reach them. Their groups are the ones that bind the
// credential (auth.Principal.RestrictingGroupsIn), which hold the ids of their departments too.
func departmentPolicyReaches(ctx context.Context, sc store.Scope, rows []model.Record, userID string, p auth.Principal, known bool) error {
	tenant := sc.Tenant()
	if known && isTenantAdministrator(p, tenant) {
		return nil
	}
	var lineage []string
	if known {
		if ws, confined := p.ConfinedWorkspaceIn(tenant); confined {
			slug, above, err := store.WorkspaceLineage(ctx, sc, ws)
			if err != nil {
				return err
			}
			lineage = append([]string{slug}, above...)
		}
	}
	role, _ := p.RoleIn(tenant)
	groups := p.RestrictingGroupsIn(tenant)
	for _, rec := range rows {
		ref := rec.String(schemasourcescope.ColScopeRef)
		reached := false
		switch rec.String(schemasourcescope.ColScopeTree) {
		case schemasourcescope.ScopeUser:
			reached = ref == userID
		case schemasourcescope.ScopeUserGroup:
			reached = !known || slices.Contains(groups, ref)
		case schemasourcescope.ScopeRole:
			reached = !known || ref == role
		case schemasourcescope.ScopeWorkspace:
			if ref == "" {
				ref = model.DefaultWorkspaceSlug
			}
			reached = !known || slices.Contains(lineage, ref) ||
				slices.Contains(groups, rec.String(schemasourcescope.ColWorkspaceID))
		default:
			// A scope this build cannot place (an agent, a session, a folder): it cannot tell.
			reached = true
		}
		if reached {
			return auth.StoredRestrictionError{Control: auth.ControlDepartmentPolicies}
		}
	}
	return nil
}

// recordedNamespaces is tenant's stored required recording: the module namespaces recorded.
func recordedNamespaces(ctx context.Context, st store.Store, tenant model.TenantID) ([]string, error) {
	if st == nil || tenant.IsZero() || tenant.IsSystem() {
		return nil, nil
	}
	var out []string
	err := st.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(schemarecording.ConfigKind)
		if errors.Is(err, store.ErrUnknownEntity) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: schemarecording.ColCfgKey, Op: model.OpEq, Value: schemarecording.CfgKey}}, Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		out, err = jsonStrings(rows[0][schemarecording.ColCfgNS])
		return err
	})
	slices.Sort(out)
	return slices.Compact(out), err
}

// jsonStrings decodes a JSON column holding an array of strings, whatever form the driver gave.
func jsonStrings(v any) ([]string, error) {
	var raw []byte
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		raw = []byte(x)
	case []byte:
		raw = x
	case json.RawMessage:
		raw = x
	case []string:
		return slices.Clone(x), nil
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return nil, err
		}
		raw = b
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("recording namespaces: %w", err)
	}
	return out, nil
}

// storedRecordingGate is the API's recorder in a build that records nothing: a call on a surface
// the organization requires recorded is refused to everyone but the administrators, until an
// administrator lifts the required recording or Olivares AI Business is installed. It records
// no call. What a tenant stored is read at most every recordingGateTTL; a lift therefore opens
// within that time, and nothing in this build can store a new requirement.
type storedRecordingGate struct {
	mu      sync.Mutex
	st      store.Store
	inForce func(context.Context, model.TenantID, string) (bool, error)
	seen    map[model.TenantID]recordingGateEntry
}

type recordingGateEntry struct {
	at         time.Time
	namespaces []string
}

// recordingGateTTL bounds how long a lift takes to open a recorded surface.
var recordingGateTTL = 10 * time.Second

func (g *storedRecordingGate) bind(st store.Store, inForce func(context.Context, model.TenantID, string) (bool, error)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st, g.inForce = st, inForce
}

// refused answers the namespaces tenant's in-force requirement records, read at most every TTL.
func (g *storedRecordingGate) refused(ctx context.Context, tenant model.TenantID) ([]string, error) {
	g.mu.Lock()
	st, inForce := g.st, g.inForce
	if e, ok := g.seen[tenant]; ok && time.Since(e.at) < recordingGateTTL {
		g.mu.Unlock()
		return e.namespaces, nil
	}
	g.mu.Unlock()
	if st == nil {
		return nil, errors.New("recording: the store is not bound yet")
	}
	namespaces, err := recordedNamespaces(ctx, st, tenant)
	if err != nil {
		return nil, err
	}
	if len(namespaces) > 0 && inForce != nil {
		on, err := inForce(ctx, tenant, auth.ControlRecording)
		if err != nil {
			return nil, err
		}
		if !on {
			namespaces = nil
		}
	}
	g.mu.Lock()
	if g.seen == nil {
		g.seen = map[model.TenantID]recordingGateEntry{}
	}
	g.seen[tenant] = recordingGateEntry{at: time.Now(), namespaces: namespaces}
	g.mu.Unlock()
	return namespaces, nil
}

// Gate refuses a call on a recorded surface to everyone but the administrators.
func (g *storedRecordingGate) Gate(ctx context.Context, call api.RecordedCall) (api.RecordingDecision, error) {
	if call.Tenant.IsZero() || isTenantAdministrator(call.Principal, call.Tenant) {
		return api.RecordingDecision{}, nil
	}
	namespaces, err := g.refused(ctx, call.Tenant)
	if err != nil {
		return api.RecordingDecision{}, err
	}
	if slices.Contains(namespaces, call.Namespace) {
		return api.RecordingDecision{}, auth.StoredRestrictionError{Control: auth.ControlRecording}
	}
	return api.RecordingDecision{}, nil
}

// Record is never reached: Gate never asks for a frame.
func (*storedRecordingGate) Record(context.Context, api.RecordedCall, api.RecordingDecision, api.RecordedResult) error {
	return nil
}

// doctorDecoysCheck reports a configured decoy file this build plants nothing from, until a
// superadmin lifts it (olivares governance restrictions lift decoys) or Olivares AI Business
// is installed, and one that a build which plants them cannot use.
func doctorDecoysCheck(ctx context.Context, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "decoy-credentials"}
	getenv, _ := environmentWithActivationManifest(o.dataDir)
	// What the service is given is in its own environment file, not in the shell doctor runs in.
	if o.config != "" {
		if service, err := readServerEnvFile(o.config); err == nil && strings.TrimSpace(service[envDecoyCredentialsConfig]) != "" {
			getenv = func(name string) string { return service[name] }
		}
	}
	items := decoyConfigItems(getenv)
	switch {
	case len(items) == 0:
		c.Status, c.Detail = "not_applicable", "no decoy credentials are configured"
		return c
	case thisEdition.sessionDecoys != nil:
		return doctorDecoyFile(ctx, o, c, getenv, items[0].Ref)
	}
	lifted, err := readStoredControlLifted(ctx, o.dataDir, auth.ControlDecoys, items)
	switch {
	case err != nil:
		c.Status, c.Detail = "unknown", auth.StoredRestrictionRefusal(auth.ControlDecoys)
		c.Remediation = "the store could not be read to see whether a superadmin lifted it; run olivares governance restrictions show decoys"
	case lifted:
		c.Status, c.Detail = "pass", "a superadmin lifted the configured decoy credentials: this build plants none and watches for none"
	default:
		c.Status, c.Detail = "warn", auth.StoredRestrictionRefusal(auth.ControlDecoys)
		c.Remediation = "install Olivares AI Business, or lift it: olivares governance restrictions lift decoys --yes"
	}
	return c
}

// doctorDecoyFile asks of the configured file what the server asks at its start: that the
// account it runs as can read it, and that this build's decoy engine accepts what it holds.
// A server that cannot use it refuses every session start.
func doctorDecoyFile(ctx context.Context, o doctorOptions, c doctorCheck, getenv func(string) string, path string) doctorCheck {
	c.Required = true
	var err error
	if o.mode == "system" {
		err = serviceCanRead(path, 0o444)
	}
	// A sealed file opens with the server's key service, which this command does not ask.
	if raw, rerr := os.ReadFile(path); err == nil && (rerr != nil || !secure.IsSealedEnvelope(raw)) {
		// With no home named there is nothing to plant: the answer is whether the engine can work.
		_, err = thisEdition.sessionDecoys(getenv, sessionDecoyDeps{}, slog.New(slog.DiscardHandler)).
			PlantSessionDecoys(ctx, "", "", "", "")
	}
	if err != nil {
		c.Status, c.Detail = "fail", "no session starts on this server: "+err.Error()
		c.Remediation = "repair the file, then restart the server: it reads the file when it starts"
		return c
	}
	c.Status, c.Detail = "pass", "this build plants the configured decoy credentials"
	return c
}

// readStoredControlLifted reads, without starting the server, whether a superadmin lifted
// exactly items of the deployment control key.
func readStoredControlLifted(ctx context.Context, dataDir, key string, items []sessions.StoredItem) (bool, error) {
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cfg, _, err := offlineStoreConfig(cmd, dataDir, "sqlite", "", "")
	if err != nil {
		return false, err
	}
	reader, err := coreengine.OpenExtensionReader(ctx, cfg, sessions.StoredControlLiftProjection())
	if err != nil {
		return false, err
	}
	defer func() { _ = reader.Close() }()
	lifted := false
	err = reader.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
		var err error
		lifted, err = sessions.StoredControlLiftedIn(ctx, sc, key, sessions.StoredControlState{Stored: items})
		return err
	})
	return lifted, err
}
