// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
)

const (
	floorWrite auth.Permission = "govfloor:session:write"
	floorRead  auth.Permission = "govfloor:session:read"
)

// floorModule mounts the one entity route that asks a disclosure question and stands
// under an assurance floor, and one route through each door that can declare either.
type floorModule struct{ ran atomic.Int64 }

func (*floorModule) APINamespace() string { return "govfloor" }

func (*floorModule) Permissions() []auth.Permission {
	return []auth.Permission{floorWrite, floorRead}
}

// Actions lets the governed route name session:read; without it the mount is refused.
func (*floorModule) Actions() []auth.CedarAction { return []auth.CedarAction{"session:read"} }

func (m *floorModule) APIRoutes(reg api.RouteRegistrar) {
	asking := api.EntityRef{
		CoreKind: api.CoreKindSession, IDParam: "id",
		ConcealDeniedAsNotFound: true, DeniedReadPermission: floorRead,
	}
	// The entity door, declaring all it can: the disclosure question.
	reg.HandleEntity("GET", "/asks/{id}", floorWrite, asking, m.handle)
	// The governed door, declaring all it can: a concealed core entity under a floor.
	governed, ok := reg.(interface {
		HandlePolicy(method, pattern string, perm auth.Permission, meta api.RouteMetadata, h api.ModuleHandler)
	})
	if ok {
		governed.HandlePolicy("GET", "/floor/{id}", floorWrite, api.RouteMetadata{
			RouteMetadata: auth.RouteMetadata{CedarAction: "session:read", MinimumAAL: auth.AAL1},
			CoreKind:      api.CoreKindSession, IDParam: "id", ConcealDeniedAsNotFound: true,
		}, m.handle)
	}
	// And the pair itself on a core row, which only this test can mount.
	api.HandleEntityUnderFloorForTest(reg, "GET", "/both/{id}", floorWrite, asking, auth.AAL1, m.handle)
}

func (m *floorModule) handle(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	m.ran.Add(1)
	w.WriteHeader(http.StatusOK)
}

// leavingAtDisclosure is a policy overlay that reads the store for the disclosure
// question: when leave is set, the caller goes away during that read and the read fails
// with the request, as a store read does.
type leavingAtDisclosure struct{ leave atomic.Pointer[func()] }

func (p *leavingAtDisclosure) Evaluate(ctx context.Context, req auth.Request) (auth.Decision, error) {
	if leave := p.leave.Load(); leave != nil && req.Permission == floorRead {
		(*leave)()
		return auth.Decision{}, ctx.Err()
	}
	return auth.Decision{Allow: true}, nil
}

// Finding 1 of the review of, at the door. An entity route asks its disclosure
// question first and its assurance floor second. The floor's refusal is reached from
// memory, so it is a decision that was made: it is answered 403 step_up_required and
// recorded, also when the caller went away during the disclosure question before it.
func TestStepUpRefusalAtTheDoorIsKeptAfterAnAbandonedDisclosureQuestion(t *testing.T) {
	policy := new(leavingAtDisclosure)
	recorder := new(recordedAuthorizations)
	module := new(floorModule)
	h, _ := abandonHarness(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(policy)
		o.AuthorizationRecorder = recorder
		o.CoreEntityResolver = new(lineageRead)
		o.PrincipalEvidenceProducer = presentEvidenceProducer{}
	}, module)
	admin := h.adminLogin()
	issued := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "ci", "superadmin": true}, nil)
	if issued.code != http.StatusCreated {
		t.Fatalf("issue token = %d %s", issued.code, issued.raw)
	}
	token := issued.body["token"].(string) // a token's assurance is below a human session's
	hdr := tenantHdr(h.createOrg(admin, "floor"))
	path := "/v1/m/govfloor/both/" + model.NewID().String()
	stepUpRefusals := func() (n int) {
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		for _, r := range recorder.records {
			if r.Outcome == auth.EvidenceDeny && r.Snapshot.Precondition == "step_up_required" {
				n++
			}
		}
		return n
	}
	for _, tc := range []struct {
		name   string
		leaves bool
	}{{"the caller stayed", false}, {"the caller went away during the disclosure question", true}} {
		t.Run(tc.name, func(t *testing.T) {
			before := stepUpRefusals()
			caller := authtest.Staying(context.Background())
			defer caller.Close()
			if tc.leaves {
				leave := caller.Close
				policy.leave.Store(&leave)
				defer policy.leave.Store(nil)
			}
			r := h.serveWithin(caller, "GET", path, token, nil, hdr)
			if caller.Left() != tc.leaves {
				t.Fatalf("the caller left = %v, want %v: the disclosure question was not asked (%d %s)", caller.Left(), tc.leaves, r.code, r.raw)
			}
			if r.code != http.StatusForbidden || !strings.Contains(r.raw, `"step_up_required"`) {
				t.Errorf("the floor's refusal = %d %s, want 403 step_up_required", r.code, strings.TrimSpace(r.raw))
			}
			if got := stepUpRefusals() - before; got != 1 {
				t.Errorf("the floor's refusal left %d records, want 1", got)
			}
		})
	}
	if n := module.ran.Load(); n != 0 {
		t.Errorf("the handler ran %d times for a principal below the floor", n)
	}
}

// The route fact the review names. One door of the registrar mounts a route that asks a
// disclosure question under an assurance floor: HandleSealedEntity, which takes a seal and an
// entity reference. No other does: the entity door hands handle no metadata, and the governed
// doors of a core row and of the collection hand it no denied-read permission. The order is
// safe where a route asks both (the test above). This test fails when another door starts to
// hand over the pair, and when the registrar gains a door this list does not name.
func TestNoDoorMountsADisclosureQuestionUnderAnAssuranceFloor(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) {
		o.CoreEntityResolver = new(lineageRead)
		o.PrincipalEvidenceProducer = presentEvidenceProducer{}
	}, new(floorModule))
	both, disclosure, floor := h.srv.RoutesAskingDisclosureUnderAFloorForTest()
	if disclosure < 2 || floor < 2 {
		t.Fatalf("%d mounted routes ask a disclosure question and %d stand under a floor; want the entity door's, the governed door's and this test's own", disclosure, floor)
	}
	if want := []string{"GET /v1/m/govfloor/both/{id}"}; !slices.Equal(both, want) {
		t.Errorf("routes that ask a disclosure question under an assurance floor = %v, want only the one this test mounts itself %v", both, want)
	}
	// Every door a module can mount through. One added here must be read for what it
	// hands to handle (an entity reference, metadata, or both) before it is named.
	want := []string{
		"Handle", "HandleEntity", "HandleEntityNoStore", "HandleMember", "HandleMemberCollectionRead",
		"HandleNoStore", "HandlePolicy", "HandleSealed", "HandleSealedEntity", "HandleSystem", "HandleSystemPoll", "WithCollectionScope",
	}
	if got := api.RegistrarDoorsForTest(); !slices.Equal(got, want) {
		t.Errorf("the registrar's doors = %v, want %v", got, want)
	}
}
