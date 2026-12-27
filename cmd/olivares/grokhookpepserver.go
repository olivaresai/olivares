// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/grok/session"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// grokhookpepserver.go mounts the Grok hook PEP on its OWN loopback socket, with the same
// shape as Codex's: an operator JSON configuration selected by a variable, NOTHING
// mounted when it is absent, and a startup that fails closed when it is present and unusable.
//
// ⛔ AND THE TRANSPORT WITHOUT TLS IS DELIBERATE, written here because it once cost a false finding on the
// sibling: on 2026-08-19 it was claimed twice (`7660e0fec`, `209d75963`) that Claude Code's governed PEP
// «cannot work against a plane with a private CA», and it was RETRACTED — the hook does not talk
// to a remote plane. It posts to a decision endpoint ON LOOPBACK that runs the decision server-side,
// just like the HITL receiver and the agent gateway. In that design `--pin-sha256` and
// `--ca-cert` mean nothing and their absence is correct, not a gap. The same holds for this one,
// which is the same pattern on its own port: the agent sees a decision endpoint on localhost and
// nothing of the engine's interior.
//
// An unwired node therefore serves no Grok enforcement surface — which is the safe
// default: an agent on that node runs ungoverned AND unobserved, exactly
// as before this existed, instead of half-governed in a way nobody can
// characterize.

// defaultGrokHookPEPListen keeps the Grok surface on its own port. It is NOT shared with
// Codex's or Claude's: the three response dialects differ, and a socket that
// answered several would mean that a wrong configuration receives a response in a
// shape the agent silently ignores — the exact failure this connector exists to prevent.
const defaultGrokHookPEPListen = "127.0.0.1:8449"

// grokSignalSource names this producer in the bus envelope.
const grokSignalSource = "grok-hook-pep"

// grokPublishTimeout bounds the emission so that a slow bus consumer cannot stop an
// agent.
const grokPublishTimeout = 2 * time.Second

// grokHookPEPConfig supplies operator provisioning without declaring its own policy:
// the verdict comes from the composed PDP under Grok's capability, keeping policy in
// one place rather than two that could disagree.
//
// It has no `require_firm` switch. On 2026-08-19, Codex's then-existing switch was
// measured to be unused: it was stored, wired and logged, but `Decide` denied every
// non-firm identity without reading it. Claude's `RequireFirm` does govern behavior
// in `modules/sessions/hookpep/claudehookpep.go`. Copying the unused Codex switch here
// would falsely imply that setting it to false disables the requirement. This PEP
// always requires a firm identity and offers no inert switch.
type grokHookPEPConfig struct {
	Listen string `json:"listen"`
	// Tenant is the ONLY tenant this point governs. One socket, one tenant: so the incoming
	// hint can only CONFIRM it, never select it.
	Tenant string `json:"tenant"`
}

// loadGrokHookPEPConfig reads the optional JSON of OLIVARES_GROK_HOOK_PEP_CONFIG. An absent path gives
// an empty configuration (nothing is mounted); a given path has to be readable and valid or startup
// fails closed.
func loadGrokHookPEPConfig() (grokHookPEPConfig, error) {
	path := osGetenv("OLIVARES_GROK_HOOK_PEP_CONFIG")
	if path == "" {
		return grokHookPEPConfig{}, nil
	}
	var cfg grokHookPEPConfig
	if err := loadOperatorJSONConfig("OLIVARES_GROK_HOOK_PEP_CONFIG", path, &cfg); err != nil {
		return grokHookPEPConfig{}, err
	}
	return cfg, nil
}

// buildGrokHookPEPServer builds the server, or nil when it is not configured. It is built
// AFTER startup so that the authenticator, the PDP and the identity plane are alive.
func buildGrokHookPEPServer(eng *engine, sess *sessions.Module, log *slog.Logger) (*http.Server, error) {
	cfg, err := loadGrokHookPEPConfig()
	if err != nil {
		return nil, fmt.Errorf("load grok hook PEP operator config: %w", err)
	}
	// Fail closed rather than mount a surface whose decisions would be filed nowhere
	// sensible: a governed point with a broken tenant is worse than no point. An
	// ABSENT tenant is the unprovisioned case and mounts nothing, without error.
	tid, present, err := parseBusinessTenant("grok hook PEP config: tenant", cfg.Tenant)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, nil
	}
	if sess == nil {
		return nil, fmt.Errorf("grok hook PEP: the session identity plane is not wired; refusing to mount an endpoint that cannot attribute its decisions")
	}
	dec := &grokHookDecider{
		tenant:    tid,
		authr:     eng.authr,
		eval:      eng.policyEval,
		suspended: suspendedBy(eng.circuitBreaker),
		sessions:  sess,
		store:     eng.store,
		clock:     time.Now,
		log:       log,
	}
	// envconfig.Get supplies the event when a truncated body cannot be parsed. Without
	// that fallback, an unknown event would receive the strictest denial response.
	pep := session.NewPEP(dec, grokObserver(eng, tid, log), time.Now, envconfig.Get)
	pep.OnEmitPanic(func(hookEvent string, cause any) {
		log.Error("grok-hook: the observation for a governed decision was LOST to a panic; the verdict stood but the evidence has a gap",
			"event", hookEvent, "cause", fmt.Sprint(cause))
	})
	listen := strings.TrimSpace(cfg.Listen)
	if listen == "" {
		listen = defaultGrokHookPEPListen
	}
	mux := http.NewServeMux()
	mux.Handle("/", pep)
	log.Info("grok hook PEP mounted", "listen", listen, "tenant", tid.String())
	return &http.Server{
		Addr:              listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}, nil
}

// grokObserver pushes each governed fact to the engine's bus, where `modules/sessions` folds it.
func grokObserver(eng *engine, tenant model.TenantID, log *slog.Logger) session.Observer {
	return func(req session.Request, dec session.Decision) {
		emit := func(o sdkmodel.Observation) {
			if eng == nil || eng.bus == nil {
				return
			}
			// Best effort, and on purpose: by this point the verdict is already decided and
			// anchored. A bus that does not accept the observation costs us a row in the live view
			// —a visible gap— but cannot retroactively change what the agent was
			// told.
			//
			// BOUNDED. The bus applies backpressure by design and this call is on the hook's
			// critical path: publishing without a limit would let a slow consumer stall
			// the agent's tool call as long as it liked. The right trade is to
			// lose the observation LOUDLY rather than hold the agent back.
			pctx, cancel := context.WithTimeout(context.Background(), grokPublishTimeout)
			defer cancel()
			if err := eng.bus.Publish(pctx, event.FromObservation(tenant.String(), grokSignalSource, o)); err != nil && log != nil {
				log.Warn("grok-hook: could not publish the session observation; the live view will be missing this fact",
					"event", req.Event, "err", err)
			}
		}
		if edge, ok := session.EdgeFor(req, dec); ok {
			emit(edge)
		}
		if f, ok := session.LifecycleFinding(req, dec); ok {
			emit(f)
		}
		if f, ok := session.DenyFinding(req, dec); ok {
			emit(f)
		}
	}
}
