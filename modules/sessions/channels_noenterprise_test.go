//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// channelRouteRecorder records what a registration mounts.
type channelRouteRecorder struct {
	routes []channelRoute
}

type channelRoute struct {
	method, pattern string
	perm            auth.Permission
	handler         api.ModuleHandler
}

func (r *channelRouteRecorder) Handle(method, pattern string, perm auth.Permission, handler api.ModuleHandler) {
	r.routes = append(r.routes, channelRoute{method, pattern, perm, handler})
}

func (r *channelRouteRecorder) HandleEntity(method, pattern string, perm auth.Permission, _ api.EntityRef, handler api.ModuleHandler) {
	r.routes = append(r.routes, channelRoute{method, pattern, perm, handler})
}

// Channels, the inbox, handoffs, decision requests and protocol bindings are part of
// Olivares AI Engineer (EDITIONS K3). Below it the sessions module mounts every
// route the licensed build mounts for them, with the same method, path and permission,
// and each answers 403 edition_required naming Engineer and the channels capability
// without reading or changing anything.
func TestCommunityMountsEveryChannelRouteAsTheEditionRefusal(t *testing.T) {
	m := New()
	rec := &channelRouteRecorder{}
	m.communicationRoutes(rec)
	m.protocolBindingRoutes(rec)
	want := []struct {
		method, pattern string
		perm            auth.Permission
	}{
		{"GET", "/channels", permChannelRead},
		{"GET", "/inbox", permDeliveryRead},
		{"POST", "/channels", permChannelWrite},
		{"PATCH", "/channels", permChannelAdmin},
		{"GET", "/channels/administration", permChannelAdmin},
		{"GET", "/channels/{id}/grants", permChannelAdmin},
		{"GET", "/channels/{id}", permChannelRead},
		{"POST", "/channels/{id}/grants", permChannelAdmin},
		{"POST", "/channels/{id}/grants/{grant_id}/revoke", permChannelAdmin},
		{"POST", "/messages/send", permMessageSendWrite},
		{"GET", "/messages/{id}", permMessageRead},
		{"GET", "/deliveries/{id}", permDeliveryRead},
		{"GET", "/inbox/handoffs", permDeliveryRead},
		{"GET", "/deliveries/{id}/handoff", permDeliveryRead},
		{"GET", "/inbox/cursors/personal/{recipient}", permDeliveryRead},
		{"PUT", "/inbox/cursors/personal/{recipient}", permDeliveryWrite},
		{"POST", "/deliveries/{id}/ack", permDeliveryWrite},
		{"POST", "/handoffs", permMessageSendWrite},
		{"POST", "/handoffs/{id}/responses", permHandoffResponseWrite},
		{"POST", "/decision-requests/{id}/responses", permDecisionRequestWrite},
		{"GET", "/protocol-binding-specs", permProtocolBindingRead},
		{"POST", "/protocol-binding-specs", permProtocolBindingWrite},
		{"GET", "/protocol-binding-specs/{id}", permProtocolBindingRead},
		{"POST", "/protocol-binding-specs/{id}/activate", permProtocolBindingAdmin},
		{"POST", "/protocol-binding-specs/{id}/disable", permProtocolBindingAdmin},
		{"GET", "/protocol-bindings", permProtocolBindingRead},
		{"GET", "/protocol-bindings/{id}", permProtocolBindingRead},
		{"POST", "/protocol-bindings/{id}/reconcile", permProtocolBindingWrite},
	}
	if len(rec.routes) != len(want) {
		t.Fatalf("mounted %d channel routes, want %d", len(rec.routes), len(want))
	}
	for i, w := range want {
		got := rec.routes[i]
		if got.method != w.method || got.pattern != w.pattern || got.perm != w.perm {
			t.Fatalf("route %d = %s %s (%s), want %s %s (%s)", i, got.method, got.pattern, got.perm, w.method, w.pattern, w.perm)
		}
		res := httptest.NewRecorder()
		got.handler(res, httptest.NewRequest(got.method, "/v1/m/sessions"+got.pattern, nil), api.ModuleContext{})
		if res.Code != http.StatusForbidden {
			t.Fatalf("%s %s = %d %s, want 403", got.method, got.pattern, res.Code, res.Body.String())
		}
		var body struct {
			Error map[string]string `json:"error"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s body %q: %v", got.method, got.pattern, res.Body.String(), err)
		}
		if body.Error["code"] != "edition_required" || body.Error["edition"] != "engineer" || body.Error["capability"] != "channels" ||
			body.Error["message"] != "Messaging between agents and people is part of Olivares AI Engineer." {
			t.Fatalf("%s %s error = %v, want edition_required naming engineer and channels", got.method, got.pattern, body.Error)
		}
	}
}

// The protocol binding list, which an administrator reads in the licensed build, answers
// the edition refusal through the real server below Engineer.
func TestCommunityRefusesTheProtocolBindingListOverHTTP(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	r := h.doJSON("GET", "/v1/m/sessions/protocol-bindings", admin, nil, tenantHdr(tenant))
	if r.code != http.StatusForbidden {
		t.Fatalf("GET protocol-bindings = %d %s, want 403", r.code, r.raw)
	}
	errBody, _ := r.body["error"].(map[string]any)
	if errBody["code"] != "edition_required" || errBody["edition"] != "engineer" || errBody["capability"] != "channels" {
		t.Fatalf("GET protocol-bindings error = %s, want edition_required naming engineer and channels", r.raw)
	}
}

// bindCommunicationGuardFixture binds no guard repair below Engineer: no channel guard
// exists to repair.
func bindCommunicationGuardFixture(m *Module, _ store.Store) { m.normalize() }

// freshWorkspaceGuardRows is zero below Engineer: a new workspace gets no channel guard.
const freshWorkspaceGuardRows = 0
