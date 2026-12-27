// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// hookclient.go is the PROCESS side: it reads the payload that Grok sends on stdin, forwards it to the
// governed PEP and returns what to write and with which exit code.
//
// It is DENY-CLOSED end to end. Endpoint unset, unreachable, non-2xx, unreadable body —
// each one emits a refusal that this package renders itself, in the form THAT event
// honors. A downed control plane has to block the agent, not become invisible.
//
// ⛔ AND HERE IS CLOSED THE CONTRACT THAT THE PEP OPENED. The PEP answers a `Response` with the
//    verdict and NOT the rendered body, because `Render` is made for the process and its
//    output for an inexpressible deny is indistinguishable from an allow. Rendering happens
//    here, which is where there is a real stdout and exit code. Each side does its own thing and
//    neither guesses the other's.

// ClientConfig is the configuration of the hook command, which the environment supplies.
type ClientConfig struct {
	Endpoint string
	Token    string
	Tenant   string
	Agent    string
	Org      string
	Account  string
	Timeout  time.Duration
	Client   *http.Client
	// Env is the second route for the event name. It is passed explicitly and not read from the process:
	// a package that queries the environment on its own cannot be tested without polluting it.
	Env func(string) string
}

// ClientResult is what the calling process must do: write Stdout, write Stderr and
// exit with ExitCode. It is RETURNED instead of executed so that the whole path is testable
// without a process boundary.
type ClientResult struct {
	Stdout   []byte
	Stderr   string
	ExitCode int
}

// RunClient reads the payload, forwards it and returns what to emit. It NEVER returns an error: there is
// no failure mode in which the right answer is to write nothing, because an empty stdout
// is read by the agent as «no objection».
func RunClient(ctx context.Context, in io.Reader, cfg ClientConfig) ClientResult {
	body, _ := io.ReadAll(io.LimitReader(in, maxHookBody))

	// ⛔ THE EVENT IS RECOVERED THROUGH BOTH ROUTES, and this is the difference from Codex's
	//    sibling. A truncated body —the malformation a cut-off stdin produces— does not parse, and
	//    without the event the refusal would be emitted in the strictest form for not knowing which it is.
	//    Grok sets `GROK_HOOK_EVENT` in the environment IN ADDITION to the body: two channels that do not
	//    corrupt each other.
	event := RecoverEvent(body, cfg.Env)

	denyLocal := func(reason string) ClientResult {
		return render(event, VerdictDeny, reason)
	}

	if cfg.Endpoint == "" {
		return denyLocal("no governance endpoint is configured (deny-closed)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return denyLocal("could not build the governance-plane request (deny-closed)")
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	for k, v := range map[string]string{
		hdrTenant: cfg.Tenant, hdrAgent: cfg.Agent, hdrOrg: cfg.Org, hdrAccount: cfg.Account,
	} {
		if v != "" {
			req.Header.Set(k, v)
		}
	}

	cli := cfg.Client
	if cli == nil {
		t := cfg.Timeout
		if t <= 0 {
			t = 5 * time.Second
		}
		cli = &http.Client{Timeout: t, Transport: keyguard.Transport(nil)}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return denyLocal("the governance plane is unreachable (deny-closed)")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return denyLocal("the governance plane returned an unusable status (deny-closed)")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxHookBody))
	if err != nil {
		return denyLocal("could not read the governance-plane response (deny-closed)")
	}
	var env Response
	if err := json.Unmarshal(raw, &env); err != nil {
		return denyLocal("the governance-plane response is not a verdict (deny-closed)")
	}
	// ⛔ A VERDICT THAT IS NEITHER ALLOW NOR DENY IS A DENY. An unknown value in this field
	//    cannot degrade into a permit: it would be exactly the door that a broken control plane would
	//    open without anyone noticing.
	switch env.Verdict {
	case "allow":
		return render(eventoDe(env, event), VerdictAllow, "")
	case "deny":
		return render(eventoDe(env, event), VerdictDeny, env.Reason)
	default:
		return denyLocal("unrecognized verdict from the governance plane (deny-closed)")
	}
}

// eventoDe prefers the event the PEP returns: it could recover it from the environment on ITS side
// when this process did not have it. It falls back to the local one only if the envelope does not carry it.
func eventoDe(env Response, local string) string {
	if env.Event != "" {
		return env.Event
	}
	return local
}

// render translates a verdict into what the process must emit.
//
// ⛔ THE INEXPRESSIBLE DENY IS NOT LOST. `Render` returns `expressed=false` when the agent does not
//
//	honor a deny on that event, and then the right thing toward the AGENT is to exit 0 with an empty
//	body: emitting a 2 that it ignores prevents nothing and also leaves in the record the illusion that
//	it did. But the reason goes to **stderr** all the same, because the operator who reads the agent's log
//	has to be able to see that there was a refusal even if it could not be applied. Staying silent would
//	turn «I could not prevent it» into «nothing happened».
func render(event string, v Verdict, reason string) ClientResult {
	stdout, code, expressed := Render(event, v, reason)
	res := ClientResult{Stdout: stdout, ExitCode: code}
	if v == VerdictDeny && reason != "" {
		res.Stderr = reason
		if !expressed {
			res.Stderr = "warning: " + reason + " (this event does not support veto: nothing was blocked)"
		}
	}
	return res
}
