// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"bytes"
	"io"
	"net/http"
)

// maxHookBody is the most the endpoint reads of a request (maxPEPBody in connectors/claude).
const maxHookBody = 1 << 20

// withToolHook tells the session which tool call this request asks about and exactly what
// it is answered (Decider.ToolHook). The answer is told before it is written, so a client
// that reads it and leaves at once does not turn it into no answer; a request that ends in
// any other way was not answered. It runs inside withHookProof: only a session's own
// credential names the session.
func (d *Decider) withToolHook(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proof, _ := r.Context().Value(claudeHookProofKey{}).(*claudeHookProof)
		if d.ToolHook == nil || proof == nil || proof.scope.RunRef == "" || proof.scope.TenantID.IsZero() {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxHookBody))
		if err != nil {
			http.Error(w, "could not read hook request body", http.StatusBadRequest)
			return
		}
		ctx, finish := d.ToolHook(r.Context(), proof.scope.TenantID, proof.scope.RunRef, body)
		defer finish(nil)
		r = r.WithContext(ctx)
		r.Body = io.NopCloser(bytes.NewReader(body))
		held := &heldAnswer{header: w.Header()}
		next.ServeHTTP(held, r)
		if held.status == 0 || held.status == http.StatusOK {
			finish(held.body.Bytes())
		}
		if held.status != 0 {
			w.WriteHeader(held.status)
		}
		_, _ = w.Write(held.body.Bytes())
	})
}

// heldAnswer keeps one answer until it has been told.
type heldAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *heldAnswer) Header() http.Header { return h.header }

func (h *heldAnswer) WriteHeader(status int) {
	if h.status == 0 {
		h.status = status
	}
}

func (h *heldAnswer) Write(b []byte) (int, error) { return h.body.Write(b) }
