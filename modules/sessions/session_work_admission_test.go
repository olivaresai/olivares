// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// askedWorkAuthorizer allows every permission and records what it was asked.
type askedWorkAuthorizer struct { //nolint:unused // used by modules/sessions/session_work_admission_workitem_test.go (//go:build enterprise)
	mu    sync.Mutex
	asked []auth.Request
}

func (a *askedWorkAuthorizer) Authorize(_ context.Context, req auth.Request) auth.Decision { //nolint:unused // used by modules/sessions/session_peers_matrix_test.go (//go:build enterprise)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, req)
	return auth.Decision{Allow: true}
}

// The port's door answers with the composed authorizer's decision and refuses without one:
// an allow is true, a deny is false, and a module with no authorizer yet is false rather
// than a panic.
func TestWorkAdmissionIsTheAuthorizersDecision(t *testing.T) {
	req := auth.Request{Permission: permWorkAdmin, Resource: auth.ResourceFor(permWorkAdmin)}
	for _, tc := range []struct {
		name string
		az   WorkAuthorizer
		want bool
	}{
		{"allowed", permissionSetWorkAuthorizer{permWorkAdmin: true}, true},
		{"denied", permissionSetWorkAuthorizer{permWorkAdmin: false}, false},
		{"another permission only", permissionSetWorkAuthorizer{permWorkRead: true}, false},
		{"no authorizer yet", nil, false},
	} {
		m := &Module{Dependencies: &Dependencies{WorkAuthorizer: tc.az}}
		if got := m.workAdmission(t.Context(), req); got != tc.want {
			t.Errorf("%s: workAdmission = %v, want %v", tc.name, got, tc.want)
		}
	}
}
