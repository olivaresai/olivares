// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// ErrRemoteNodeUnavailable says that a node's connection to this server ended, with a session's
// process on the node or while the node started one.
var ErrRemoteNodeUnavailable = errors.New("sessions: remote node unavailable")

// ErrRunNodeUnavailable is a placement verdict, distinct from an unavailable backing store.
var ErrRunNodeUnavailable = errors.New("sessions: selected node is not available")

// ErrRunNodeOutdated is the placement verdict on a node whose Olivares AI is older than what a
// session of this server needs there.
var ErrRunNodeOutdated = errors.New("sessions: selected node runs an older version")

// errNodeOutdated is ErrRunNodeOutdated for the person who starts the session.
var errNodeOutdated = &codedRunErr{conflictErr("The selected node runs an older Olivares AI, which cannot run a session of this server. Update Olivares AI on that node, restart olivares node run there, and start the session again."), "node_unavailable"}

// RemoteLaunchError is a node's own reason for not starting a session (RemoteLaunchReason).
type RemoteLaunchError struct{ Reason string }

func (e *RemoteLaunchError) Error() string { return e.Reason }

// remoteReasonMax bounds a node's reason in a log line, an answer and a run's record.
const remoteReasonMax = 2 << 10

// RemoteLaunchReason is why spec did not start, on one bounded line without the launch's
// credentials: what a node logs and sends to its server, and what that server then shows.
func RemoteLaunchReason(err error, spec LaunchSpec) string {
	var refs []SecretEnvRef
	var values []EnvVar
	for _, item := range spec.Env {
		if secret.IsCredentialName(item.Name) {
			refs = append(refs, SecretEnvRef{Env: item.Name, Secret: item.Name})
			values = append(values, item)
		}
	}
	text := newSecretRedactor(refs, values).apply([]byte(strings.TrimPrefix(err.Error(), networkBoundaryErrPrefix)))
	reason, _ := sensitivity.RedactCredentials(api.RedactLogFloor(string(text)))
	return logLine(reason, remoteReasonMax)
}

// checkRunPlacement is the edition and live-node gate shared by create and resume.
// It runs before any local workspace or credential side effect. In particular, an
// unconfigured Community engine never treats a remote request as a local launch.
func (m *Module) checkRunPlacement(ctx context.Context, tenant model.TenantID, requested string, principal auth.Principal) (string, error) {
	if requested == "" {
		return "", nil
	}
	node := strings.TrimSpace(requested)
	if node == "" || len(node) > 128 || strings.ContainsAny(node, "\x00\r\n") {
		return "", &runErr{http.StatusBadRequest, "run_on must name one enrolled node"}
	}
	if m.rt.RunPlacement == nil {
		const msg = "Running a session on a remote node requires Olivares AI Business."
		return "", &addonRunErr{&codedRunErr{&runErr{http.StatusForbidden, msg}, "edition_required"}, api.EditionRequiredBody(license.EditionBusiness, msg, "nodes")}
	}
	if err := m.rt.RunPlacement.Check(ctx, tenant, node, principal); err != nil {
		var ed *api.EditionRequiredError
		if errors.As(err, &ed) || errors.Is(err, license.ErrNotActivated) || errors.Is(err, license.ErrNotRenewed) || errors.Is(err, license.ErrRenewalRefused) {
			return "", err
		}
		if _, _, ok := license.AddonRefusal(err); ok {
			return "", err
		}
		if errors.Is(err, ErrRunNodeUnavailable) {
			return "", &codedRunErr{conflictErr("The selected node is not enrolled and online."), "node_unavailable"}
		}
		if errors.Is(err, ErrRunNodeOutdated) {
			return "", errNodeOutdated
		}
		return "", &runErr{http.StatusServiceUnavailable, "The selected node could not be checked; retry the launch."}
	}
	return node, nil
}

// refuseRemoteInputs runs before launch side effects, on the effective template/profile terms.
func (m *Module) refuseRemoteInputs(p CreateRunParams) error {
	if p.RunOn == "" {
		return nil
	}
	if p.Isolation != "" && p.Isolation != IsolationNative || p.Transport != "" && p.Transport != TransportStreamJSON || p.ProviderHome != nil && p.ProviderHome.Driver != "" && p.ProviderHome.Driver != providerDriverClaude {
		return conflictErr("remote sessions currently require native Claude stream-json; run locally for another tool or execution mode")
	}
	if p.ProviderHome != nil && p.ProviderHome.AuthSource == AuthSourceAccountHome {
		return conflictErr("remote sessions cannot use a login saved in this engine's account home; use a profile on a key from Providers, or run the session on this server")
	}
	// Vault secrets stay on the central engine: a remote run would carry their values to the node.
	if p.GitRead != "" || len(p.Credentials) != 0 || len(p.SecretEnv) != 0 || p.Worktree || p.WorktreeBranch != "" || p.WorktreeFrom != "" || p.WorkspaceRef != "" || p.RepositoryURL != "" || p.WorkspaceDir != "" && !p.WorkspaceDirOwned || len(p.profileRegistries) != 0 || m.rt.SessionDecoys != nil {
		return conflictErr("remote sessions do not support central workspace, repository, registry, managed credential, secrets that agents use or decoy inputs")
	}
	return nil
}

// launchOnNode starts spec on its node. The node reaches the session's provider through this
// server for as long as runCtx, the run's, lasts.
func (m *Module) launchOnNode(runCtx context.Context, p *CreateRunParams, spec LaunchSpec) (Process, error) {
	network, err := egress.RelayProvider(runCtx, spec.NetworkPolicy)
	if err != nil {
		return nil, networkBoundaryErr(err)
	}
	node := spec
	node.NetworkPolicy = network
	proc, err := m.launch(runCtx, m.rt.RunPlacement, node)
	return proc, nodeLaunchErr(p, spec, err)
}

// nodeLaunchErr is err, of a launch on a node, in words for the person who started the session:
// the node's own reason, or that the node is too old or left. Any other error is this server's, as
// it is.
func nodeLaunchErr(p *CreateRunParams, spec LaunchSpec, err error) error {
	var refused *RemoteLaunchError
	switch {
	case errors.As(err, &refused):
		reason := p.outputRedactor().apply([]byte(RemoteLaunchReason(refused, spec)))
		return boundaryErr{&runErr{http.StatusBadGateway, "node " + p.RunOn + " did not start the session; it says: " + string(reason)}, err}
	case errors.Is(err, ErrRunNodeOutdated):
		return errNodeOutdated
	case errors.Is(err, ErrRemoteNodeUnavailable):
		return boundaryErr{&runErr{http.StatusBadGateway, "node " + p.RunOn + " lost its connection to this server before it started the session. Check that olivares node run is running there, then start the session again"}, err}
	}
	return err
}

func remoteLaunchSpecRefusal(spec LaunchSpec) error {
	if spec.RunOn != "" && (spec.ScratchHome != nil || spec.OnStart != nil || len(spec.ConfinementFiles) != 0 || spec.ConfinementFolder != nil ||
		len(spec.ConfinementReadFiles) != 0 || len(spec.ConfinementNoDelete) != 0 ||
		spec.NetworkPolicy != nil && len(spec.NetworkPolicy.Listeners) != 0) {
		return conflictErr("remote sessions cannot use central-only launch handles")
	}
	if spec.RunOn != "" && spec.NetworkPolicy == nil && launchNamesEngineControls(spec) {
		return conflictErr("remote sessions with engine approvals or MCP need a relayed network policy")
	}
	return nil
}

// launchNamesEngineControls reports whether spec makes its tool call the engine's control
// endpoints: the session MCP endpoint (in ACP, a Claude settings file or a Codex argument), the
// hook endpoints its environment names, the helper the hooks run, or the controls of its network
// policy.
func launchNamesEngineControls(spec LaunchSpec) bool {
	controlled := spec.SessionMCPURL != "" || spec.HelperPath != "" || len(spec.EngineControls) != 0 ||
		spec.NetworkPolicy != nil && len(spec.NetworkPolicy.Controls) != 0
	for _, arg := range spec.Args {
		controlled = controlled || arg == "--mcp-config" || strings.HasPrefix(arg, "mcp_servers.olivares.url=")
	}
	for _, env := range spec.Env {
		controlled = controlled || env.Value != "" && slices.Contains(hookControlEnv, env.Name)
	}
	return controlled
}

// ControlStampRefusal refuses a launch that names the engine's control endpoints but carries no
// origin stamp of its run (LaunchSpec.Origin, run_origin.go): those endpoints accept a session's
// credential only from its own session, which a request without the stamp cannot show from an
// enrolled node, so every call the session made would be refused at the first request. It is for
// the Business build's central launcher (LaunchRuntime), which asks it before it sends a launch
// to a node. The engine's own launch path never needs it: it always stamps a launch
// (bindRunOrigin, at the end of prepareChild), so a launch it built never meets this refusal.
func ControlStampRefusal(spec LaunchSpec) error {
	if spec.Origin != "" || !launchNamesEngineControls(spec) {
		return nil
	}
	return conflictErr("this launch names the engine's control endpoints (the session MCP and hook endpoints) but carries no origin stamp of its run, so every call it made to them would be refused; it was not started")
}
