// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// inferenceProxyEditionInterval is how often serve asks whether the running edition still
// includes the inference proxy. A license lapses on the clock (its lease or term ends), so the
// answer is read again rather than waited for.
const inferenceProxyEditionInterval = time.Minute

// inferenceProxyEdition is the edition the inference proxy listener follows: the edition the
// engine serves now (the build's, lowered to what the live license entitles), the one answer
// the API's route gate and edition summary read. A variable so a test can hold an edition the
// build it runs in does not have.
var inferenceProxyEdition = func(eng *engine) string {
	if eng == nil || eng.api == nil {
		return license.EditionCommunity
	}
	return eng.api.RunningEdition()
}

// inferenceProxyIncluded reports whether edition includes the inference proxy: the edition
// modules.json gives the inferenceproxy module.
func inferenceProxyIncluded(edition string) bool {
	spec, ok := moduleCatalog["inferenceproxy"]
	return ok && license.EditionCovers(edition, spec.Edition)
}

// refuseInferenceProxyBelowEdition opens nothing. A configured proxy is named in the log with
// the edition it needs, so an operator who set OLIVARES_INFERENCE_PROXY_CONFIG learns why
// nothing listens, and the content-firewall status reports no proxy.
func refuseInferenceProxyBelowEdition(eng *engine, log *slog.Logger) {
	eng.inferenceProxy.recordNoProxy()
	if strings.TrimSpace(osGetenv("OLIVARES_INFERENCE_PROXY_CONFIG")) == "" {
		return
	}
	log.Warn("inference-proxy: configured, but the inference proxy is part of Olivares AI Engineer and this server runs another edition; NOT mounted",
		"edition", inferenceProxyEdition(eng), "needs", moduleCatalog["inferenceproxy"].Edition)
}

// serveEditionListener serves an edition's listener like serveHTTP, except that the stop its
// edition watcher makes (lapsed set, then Shutdown) is not reported as a listener failure: the
// engine keeps serving everything else.
func serveEditionListener(srv *http.Server, lis net.Listener, insecure bool, log *slog.Logger, errCh chan<- error, lapsed *atomic.Bool) {
	own := make(chan error, 1)
	serveHTTP(srv, lis, insecure, log, own)
	if err := <-own; !lapsed.Load() || !errors.Is(err, http.ErrServerClosed) {
		errCh <- err
	}
}

// watchInferenceProxyEdition stops the inference proxy listener once the running edition no
// longer includes it: a license that lapses, is removed or is revoked. It checks every interval
// until ctx ends; a license installed later opens the listener at the next start.
func watchInferenceProxyEdition(ctx context.Context, srv *http.Server, included func() bool, every time.Duration, lapsed *atomic.Bool, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if included() {
				continue
			}
			lapsed.Store(true)
			log.Warn("inference-proxy: the running edition no longer includes the inference proxy (Olivares AI Engineer); its listener stops", "addr", srv.Addr)
			sctx, cancel := context.WithTimeout(context.Background(), shutdownDrainBudget)
			if err := srv.Shutdown(sctx); err != nil {
				log.Warn("inference-proxy shutdown", "err", err)
			}
			cancel()
			return
		}
	}
}
