// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// RuntimeCompanion is the launch authority of an authenticated session child.
// Runner is the agent's runner, including its process confinement; each start through
// it judges and holds the session's folder first (companionRunner). Context ends when
// that exact launch ends; a resumed session cannot inherit its children.
type RuntimeCompanion struct {
	LaunchSpec
	Runner   Runner
	Context  context.Context
	LaunchID model.ID
}

func companionSpec(spec LaunchSpec) LaunchSpec {
	out := spec // preserve runner extensions such as confinement policy
	out.Program, out.Args, out.Env, out.EnvAllow = "", nil, nil, nil
	out.OnStart = nil     // a companion is not the run's first process: it must not become what a broker's helpers serve
	out.OnContainer = nil // nor is its container the run's own (run_origin.go)
	// and it writes no id in the run's container id file: the run's container has written it,
	// a runtime refuses a --cidfile that exists, and the companion's cleanup would remove it.
	out.ContainerIDFile = ""
	// The folder and read-only folder handles are borrowed for the run's own launch and
	// closed when that launch returns (createRunInternal). A companion starts later and holds
	// its own (companionRunner).
	out.ConfinementFolder, out.ConfinementFiles = nil, nil
	// A companion is not the session's tool and holds no session token: its proxy reaches
	// the same destinations and holds no provider key (provider_key_held.go).
	out.NetworkPolicy = withoutHeldKey(spec.NetworkPolicy)
	for _, entry := range spec.Env {
		switch entry.Name {
		case "HOME", "TMPDIR", "TMP", "TEMP":
			out.Env = append(out.Env, entry)
		}
	}
	return out
}

// RuntimeCompanion validates server-authenticated purpose and the exact live
// credential, Claim and launch generation before allowing a companion process.
// It is an in-process seam, never a caller-supplied launch specification.
func (m *Module) RuntimeCompanion(ctx context.Context, tenant model.TenantID, p auth.Principal) (RuntimeCompanion, error) {
	deny := func() (RuntimeCompanion, error) {
		return RuntimeCompanion{}, broken(http.StatusForbidden, "session runtime unavailable")
	}
	legacyPurpose := p.IsWorkSessionCredential() || p.IsOrchestrationSessionCredential()
	_, ordinary := p.Ref()
	_, confined := p.ConfinedWorkspaceIn(tenant)
	if (!legacyPurpose && (ordinary || !confined)) || len(p.Tenants()) != 1 || p.Tenants()[0] != tenant {
		return deny()
	}
	// A provider can request its MCP catalog while resume holds the operation
	// lock waiting for that provider's handshake. Resolve the exact launch below
	// without taking that lock; its fenced authority and lifetime still govern
	// every companion, including cancellation when this generation stops.
	live, ok := m.rt.getLive(tenant, p.SessionRunRef)
	if !ok {
		return deny()
	}
	live.mu.Lock()
	valid := !live.finalized && !live.stopRequested && (!legacyPurpose || live.workCredentialID == p.CredID) && live.claim.SID == p.SessionIdentity && live.claim.Fence == p.SessionFence && live.agentRef == p.AgentIdentity
	live.mu.Unlock()
	if !valid || live.context == nil || live.context.Err() != nil {
		return deny()
	}
	if err := m.preflightStop(ctx, tenant, StopDims{RunRef: p.SessionRunRef, AgentRef: live.agentRef}); err != nil {
		return deny()
	}
	if err := m.assertRunAuthority(ctx, live); err != nil {
		return deny()
	}
	runner := companionRunner{m: m, tenant: tenant, folder: live.workspaceRef, runner: m.rt.Runner}
	return RuntimeCompanion{LaunchSpec: companionSpec(live.companion), Runner: runner, Context: live.context, LaunchID: live.launchID}, nil
}

// companionRunner is the runner of a session's companions. A companion starts later than the
// session, so its start asks the folder rule itself, as the session's terminal, Git and SFTP
// do: it opens and judges the session's folder (resolveLaunchWorkspace), completes the launch
// on the folder it holds (LaunchSpec.ResolveInFolder) and starts the process on that folder,
// held by handle from the judgement until the process exists. A folder that is refused starts
// nothing and no name in it is looked up: the answer is the folder's own refusal. A session
// with no registered folder has none to judge, and its launch is completed as it is.
type companionRunner struct {
	m      *Module
	tenant model.TenantID
	folder string // the session's workspace_ref; empty for a session with no registered folder
	runner Runner
}

func (c companionRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	ws, err := c.m.resolveLaunchWorkspace(ctx, c.tenant, c.folder)
	if err != nil {
		return nil, err
	}
	// The started process holds the folder itself: the handles are released when the start returns.
	defer ws.close()
	if ws != nil && spec.Confinement != nil && spec.Isolation != IsolationContainer {
		// The grants of the session's own launch (childSpec).
		spec.ConfinementFiles = ws.readOnlyHandles
		if spec.Dir == ws.rootReal {
			spec.ConfinementFolder = ws.folder
		}
	}
	if resolve := spec.ResolveInFolder; resolve != nil {
		spec.ResolveInFolder = nil
		if err := resolve(&spec); err != nil {
			return nil, err
		}
	}
	return c.m.launch(ctx, c.runner, spec)
}
