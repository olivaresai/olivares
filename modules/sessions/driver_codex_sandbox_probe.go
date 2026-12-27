// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// Probe the actual executable under this launch's OS policy. No session bearer,
// injected secret, MCP configuration or inherited account home reaches the probe.
// Other runners keep the native sandbox: absence of a probe never disables it.
func (m *Module) prepareCodexSandbox(ctx context.Context, p *CreateRunParams, spec *LaunchSpec) error {
	if launchDriverKey(*p) != providerDriverCodex {
		return nil
	}
	if err := checkCodexBoundProviderConfig(ctx, spec); err != nil {
		return err
	}
	if runtime.GOOS != "linux" || launchPreset(*p) == PresetFull {
		return nil
	}
	runner := m.nativeRunner(spec.Isolation)
	if runner == nil {
		return nil
	}
	if selinuxEnforcing() && selinuxEngineConfined() {
		// Under the Olivares SELinux policy Codex runs in olivares_tool_t, which may not run its own program again
		// (N-TOOL-PROGRAM-RUN): its native sandbox, which is Codex re-running itself, cannot start there. The answer is
		// known, so the engine does not ask: a probe would only log that refusal at every session.
		return codexNativeSandboxUnavailable(ctx, p, spec, confine.Probe(), true)
	}
	probe := *spec
	probe.NetworkPolicy = withoutHeldKey(spec.NetworkPolicy) // the check holds no session token
	probe.Args = []string{"-c", "check_for_update_on_startup=false", "-c", `sandbox_mode="read-only"`, "sandbox", "--", "/bin/true"}
	probe.Env, probe.EnvAllow = nil, nil
	probe.OnStart = nil // the probe is not the run's first process: it must not become the run's origin (run_origin.go)
	probe.OnContainer = nil
	for _, item := range spec.Env {
		if item.Name == envUserHome || item.Name == envCodexHome {
			probe.Env = append(probe.Env, item)
		}
	}
	probe.WaitDelay = time.Second
	// The wall between people's homes refuses now what it would refuse at the probe's launch:
	// a Codex start it refuses is told at once, not after waiting for its turn in the home.
	if spec.RunOn == "" {
		if err := m.wallRefusal(ctx, probe); err != nil {
			return err
		}
	}
	// The check runs Codex in the session's home before the session's start is admitted:
	// never while another start initializes that home (start_admission.go). It waits for the
	// home as its start would (waitHomeAsItsStart): a start is never refused because a tool's
	// home is busy.
	var code int
	var proc Process
	var err error
	checkErr := m.waitHomeAsItsStart(ctx, providerDriverCodex, *spec, func() error {
		code, proc, err = m.runCodexSandboxProbe(ctx, runner, probe)
		return err
	})
	if checkErr != nil {
		return checkErr
	}
	if code == 0 {
		return nil
	}
	if code < 0 {
		return &runErr{http.StatusBadGateway, "Codex sandbox check was interrupted; the session was not started"}
	}
	state, known := confinementOf(proc)
	return codexNativeSandboxUnavailable(ctx, p, spec, state, known)
}

// codexNativeSandboxUnavailable decides a launch whose Codex native sandbox cannot start: it falls back to the
// engine's own confinement where the host enforces it (Landlock, as state says) and the launch carries a policy,
// and refuses otherwise, and always for the read-only preset, which the fallback would widen.
func codexNativeSandboxUnavailable(ctx context.Context, p *CreateRunParams, spec *LaunchSpec, state confine.State, known bool) error {
	if !known || state.Mode != confine.ModeLandlock || spec.Confinement == nil {
		return &runErr{http.StatusBadGateway, "Codex's native sandbox is unavailable and this server cannot enforce session confinement"}
	}
	if launchPreset(*p) == PresetReadOnly {
		return &runErr{http.StatusBadGateway, "Codex's native read-only sandbox is unavailable; the session was not started"}
	}
	// A positive native failure may fall back only while OS confinement is
	// required. Preserve the preset and live approval policy at the driver seam.
	p.codexSandboxFallback = true
	spec.ConfinementRequired = true
	spec.Args = append(codexConfinedArgs(), spec.Args...)
	// The fallback changes an effective pin; a required host sandbox policy
	// must still agree before the session process can start.
	return checkCodexBoundProviderConfig(ctx, spec)
}

// runCodexSandboxProbe runs the probe once in the home its caller holds and answers its exit
// code and process, or the refusal of a probe that could not run or end cleanly.
func (m *Module) runCodexSandboxProbe(ctx context.Context, runner *procRunner, probe LaunchSpec) (int, Process, error) {
	probeCtx, cancel := context.WithTimeout(ctx, codexSandboxProbeLimit)
	defer cancel()
	started := time.Now()
	proc, err := m.launch(probeCtx, runner, probe)
	if proc == nil {
		if heldErr := heldHostLimit(probe.HeldFolders, err); heldErr != err {
			return 0, proc, heldErr
		}
		if limited := codexSandboxLimitError(ctx, probeCtx, probe.NetworkPolicy != nil, err, 0); limited != nil {
			return 0, proc, limited
		}
		return 0, proc, launchFailedErr(codexSandboxStage, err)
	}
	ready := time.Since(started)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		// Probe diagnostics are lower-trust data, never logs or public output: drained and dropped.
		for range proc.Output() { //nolint:revive // empty-block: the loop only drains the channel
		}
	}()
	code, waitErr := proc.Wait()
	stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	stopErr := proc.Stop(stopCtx)
	stopCancel()
	<-drained
	if err := codexSandboxStopError(proc, waitErr, stopErr); err != nil {
		return code, proc, err
	}
	if limited := codexSandboxLimitError(ctx, probeCtx, probe.NetworkPolicy != nil, err, ready); limited != nil {
		return code, proc, limited
	}
	if err := codexSandboxReadinessError(probeCtx, err, waitErr, stopErr); err != nil {
		return code, proc, err
	}
	return code, proc, nil
}

// codexSandboxProbeLimit bounds the whole sandbox check: its network boundary, then the tool's own run. Measured
// on a CI host: 0.76 s at most idle, 1.68 s on 2 CPUs under load, 11.1 s on 2 CPUs under load with the
// race detector, nearly all of it the boundary's readiness. 3 s refused Codex sessions on slow or loaded servers.
// It outlasts the boundary's own readiness bound (egress.ReadinessTimeout) by the tool's run. A variable so a test
// can shorten it.
var codexSandboxProbeLimit = egress.ReadinessTimeout + 5*time.Second

// codexSandboxLimitError names the step of the sandbox check that its own limit (not the caller) ended: the
// network boundary when it was not ready, else the tool's run, with the time the boundary took.
func codexSandboxLimitError(ctx, probeCtx context.Context, bounded bool, launchErr error, ready time.Duration) error {
	if !errors.Is(probeCtx.Err(), context.DeadlineExceeded) || ctx.Err() != nil {
		return nil
	}
	timedOut := errors.Is(launchErr, context.DeadlineExceeded)
	switch {
	case timedOut && bounded:
		return &runErr{http.StatusBadGateway, fmt.Sprintf("Codex sandbox check: the session's network boundary was not ready within %s; the session was not started", codexSandboxProbeLimit)}
	case timedOut:
		return &runErr{http.StatusBadGateway, fmt.Sprintf("Codex sandbox check: the check did not start within %s; the session was not started", codexSandboxProbeLimit)}
	case launchErr != nil:
		return nil
	case bounded:
		return &runErr{http.StatusBadGateway, fmt.Sprintf("Codex sandbox check: the check did not finish within %s (its network boundary was ready after %s); the session was not started", codexSandboxProbeLimit, ready.Round(time.Millisecond))}
	}
	return &runErr{http.StatusBadGateway, fmt.Sprintf("Codex sandbox check: the check did not finish within %s; the session was not started", codexSandboxProbeLimit)}
}

// codexSandboxLaunchError keeps an unreaped probe beside its safe refusal so the
// caller can register process custody instead of finalizing beside a live child.
type codexSandboxLaunchError struct {
	proc  Process
	cause error
}

func (e *codexSandboxLaunchError) Error() string { return e.cause.Error() }
func (e *codexSandboxLaunchError) Unwrap() error { return e.cause }

func codexSandboxStopError(proc Process, waitErr, stopErr error) error {
	if !childWasReaped(waitErr) || !childWasReaped(stopErr) {
		return &codexSandboxLaunchError{proc: proc, cause: &runErr{http.StatusBadGateway, "Codex sandbox check could not stop its process; the session was not started"}}
	}
	return nil
}

func codexSandboxReadinessError(probeCtx context.Context, launchErr, waitErr, stopErr error) error {
	if launchErr != nil {
		return launchFailedErr(codexSandboxStage, launchErr)
	}
	if waitErr != nil || stopErr != nil || probeCtx.Err() != nil {
		return &runErr{http.StatusBadGateway, "Codex sandbox check did not finish reliably; the session was not started"}
	}
	return nil
}

func codexSandboxDetail(p CreateRunParams, spec LaunchSpec) string {
	switch {
	case !p.codexSandboxFallback:
		return ""
	case spec.NetworkPolicy != nil:
		return "Codex native sandbox unavailable; OS confinement enforced; network confined to the bound provider"
	}
	return "Codex native sandbox unavailable; OS confinement enforced; network not confined"
}
