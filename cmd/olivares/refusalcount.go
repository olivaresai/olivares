// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The enforcement points that keep their refusals as a tally per day.
const (
	refusalPointInferenceProxy = "inference_proxy"
	refusalPointA2AGate        = "a2a_gate"
)

// refusalCounter counts one point's refusals in the store: one row per point, UTC day and
// organization the refused call named (none for a call that named none), incremented, so a
// flood of refusals adds to a number and never to the rows. Counting decides nothing: a
// store that cannot count is logged and the refusal stands.
func refusalCounter(st store.Store, log *slog.Logger, point string, now func() time.Time) func(context.Context, model.TenantID) { //nolint:unused // used by cmd/olivares/inferenceproxyserver.go (//go:build enterprise)
	if st == nil {
		return nil
	}
	return func(ctx context.Context, org model.TenantID) {
		// The refusal's own request may end at once: the count outlives it, bounded.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		at := model.NewTimestamp(now())
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error { return as.CountRefusal(ctx, point, org, at) }); err != nil && log != nil {
			log.Warn("security posture: a refusal could not be counted", "point", point, "err", err)
		}
	}
}

// countingRefusals counts each answer of next that refuses its caller (401, 403 or 429)
// with count, for org: the organization the gate serves (zero when it serves none). It
// changes no answer.
func countingRefusals(next http.Handler, org model.TenantID, count func(context.Context, model.TenantID)) http.Handler {
	if count == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &refusalStatus{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		switch rec.status {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
			count(r.Context(), org)
		}
	})
}

// refusalStatus remembers the status an answer was written with.
type refusalStatus struct {
	http.ResponseWriter
	status int
}

func (w *refusalStatus) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *refusalStatus) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Flush keeps a streaming answer streaming through the wrapper.
func (w *refusalStatus) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (w *refusalStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }
