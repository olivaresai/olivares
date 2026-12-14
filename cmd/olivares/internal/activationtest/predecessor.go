// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activationtest

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
)

// The license service's refresh-token contract once it keeps the predecessor and the successor wins
// (KeepsPredecessor):
//
//   - an activation of the same fingerprint issues a successor and keeps a predecessor, and only a 200 that
//     carries the successor commits the rotation;
//   - the predecessor, presented while the successor has never been, renews and moves nothing else;
//   - the successor's first use retires the predecessor;
//   - a rotation while the pair is open keeps the predecessor if it renewed since the last rotation (and retires
//     the unused successor), otherwise the current token (and retires the predecessor);
//   - a retired token is refused with invalid_credential and counted (RetiredUses);
//   - a refresh never rotates and its answer carries no refresh_token.
//
// The mode wraps the stand-in's own activate and refresh, so every other answer stays theirs.

// RetiredUses is how many times a retired refresh token of the instance was presented and refused.
func (s *Service) RetiredUses(instanceID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in := s.instances[instanceID]; in != nil {
		return in.retiredUses
	}
	return 0
}

func sameToken(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// writeRecorded sends what a wrapped handler answered.
func writeRecorded(w http.ResponseWriter, rec *httptest.ResponseRecorder, body []byte) {
	for k, v := range rec.Header() {
		if k != "Content-Length" {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(body)
}

func (s *Service) activateKeepingPredecessor(w http.ResponseWriter, r *http.Request) {
	type held struct{ token, password string }
	before := map[string]held{}
	for id, in := range s.instances {
		before[id] = held{in.refreshToken, in.password}
	}
	rec := httptest.NewRecorder()
	s.activate(rec, r)
	for id, old := range before {
		in := s.instances[id]
		if in == nil || in.refreshToken == old.token {
			continue
		}
		if rec.Code != http.StatusOK {
			// An error answer carries no successor: the token the server holds stays current.
			in.refreshToken, in.password = old.token, old.password
			continue
		}
		switch {
		case in.predecessor != "" && in.predecessorRenewed:
			// The predecessor renewed since the last rotation: it is the one kept; the unused successor is retired.
			in.retired = old.token
		case in.predecessor != "":
			in.retired, in.predecessor = in.predecessor, old.token
		default:
			in.predecessor = old.token
		}
		in.predecessorRenewed = false
	}
	writeRecorded(w, rec, rec.Body.Bytes())
}

func (s *Service) refreshKeepingPredecessor(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	in := s.instances[str(body, "instance_id")]
	rt := str(body, "refresh_token")
	const (
		none = iota
		current
		predecessor
	)
	kind := none
	var token, prev, retired string
	var renewed bool
	if in != nil && rt != "" {
		token, prev, retired, renewed = in.refreshToken, in.predecessor, in.retired, in.predecessorRenewed
		switch {
		case sameToken(rt, in.refreshToken):
			kind = current
		case sameToken(rt, in.predecessor):
			kind = predecessor
			in.refreshToken = rt // the wrapped refresh authenticates the token presented
		case sameToken(rt, in.retired):
			s.record(r.URL.Path, body)
			in.retiredUses++
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid_credential", "reason": "invalid_credential",
				"message": "activation credential is invalid"})
			return
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	s.refresh(rec, r)
	out := rec.Body.Bytes()
	if kind != none {
		// The service keeps the token across renewals: whatever the wrapped refresh did to it is undone.
		in.refreshToken, in.predecessor, in.retired, in.predecessorRenewed = token, prev, retired, renewed
		if rec.Code == http.StatusOK {
			if kind == current && in.predecessor != "" {
				// The successor's first use: the pair closes and the predecessor is retired.
				in.retired, in.predecessor, in.predecessorRenewed = in.predecessor, "", false
			}
			if kind == predecessor {
				// The predecessor renews and moves nothing else.
				in.predecessorRenewed = true
			}
			var ans map[string]any
			if json.Unmarshal(out, &ans) == nil {
				if _, rotated := ans["refresh_token"]; rotated {
					delete(ans, "refresh_token")
					if b, err := json.Marshal(ans); err == nil {
						out = append(b, '\n')
					}
				}
			}
		}
	}
	writeRecorded(w, rec, out)
}
