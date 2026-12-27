// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/auth"
)

// The policy read's refusal is one answer on REST and on gRPC: 503 policy_unavailable with
// Retry-After, and codes.Unavailable; neither is the step-up refusal (403 step_up_required,
// codes.PermissionDenied).
func TestThePolicyReadRefusalIsTheSameOnRESTAndGRPC(t *testing.T) {
	s := &Server{log: slog.New(slog.DiscardHandler)}
	rec := httptest.NewRecorder()
	s.writeError(rec, httptest.NewRequest(http.MethodPost, "/v1/users", nil), auth.ErrStepUpPolicyUnavailable)
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusServiceUnavailable || body.Error.Code != "policy_unavailable" || rec.Header().Get("Retry-After") == "" {
		t.Errorf("REST = %d %q Retry-After %q, want 503 policy_unavailable with Retry-After", rec.Code, body.Error.Code, rec.Header().Get("Retry-After"))
	}
	st, _ := status.FromError(grpcError(auth.ErrStepUpPolicyUnavailable))
	if st.Code() != codes.Unavailable {
		t.Errorf("gRPC = %v, want %v", st.Code(), codes.Unavailable)
	}
	for _, msg := range []string{body.Error.Message, st.Message()} {
		if !strings.Contains(msg, "step-up policy could not be read") || strings.Contains(msg, "hardware authenticator") {
			t.Errorf("the message %q does not name the policy read, or names a hardware authenticator", msg)
		}
	}
	// Rights data nobody could read has its own code, although it matches the policy's error.
	for name, write := range map[string]func(http.ResponseWriter){
		"writeError": func(w http.ResponseWriter) {
			s.writeError(w, httptest.NewRequest(http.MethodPost, "/v1/users", nil), auth.ErrRightsDataUnavailable)
		},
		"WriteStepUpPolicyUnavailable": func(w http.ResponseWriter) { WriteStepUpPolicyUnavailable(w, auth.ErrRightsDataUnavailable) },
	} {
		rec := httptest.NewRecorder()
		write(rec)
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusServiceUnavailable || body.Error.Code != "rights_data_unavailable" ||
			body.Error.Message != auth.RightsDataUnavailableSentence || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s = %d %s Retry-After %q, want 503 rights_data_unavailable with Retry-After", name, rec.Code, rec.Body, rec.Header().Get("Retry-After"))
		}
	}
	if st, _ := status.FromError(grpcError(auth.ErrRightsDataUnavailable)); st.Code() != codes.Unavailable || !strings.Contains(st.Message(), auth.RightsDataUnavailableSentence) {
		t.Errorf("gRPC = %v %q, want %v with the reason", st.Code(), st.Message(), codes.Unavailable)
	}
	// The step-up refusal keeps its own answer.
	if st, _ := status.FromError(grpcError(auth.ErrStepUpRequired)); st.Code() != codes.PermissionDenied {
		t.Errorf("gRPC step_up_required = %v, want %v", st.Code(), codes.PermissionDenied)
	}
}
