// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// startReachRun and stopReachRun run one session under profile. The access map's reach
// tests (runtime_reach_accessmap_test.go, an Engineer file the Community export withholds)
// and the child launch tests share them.
func startReachRun(t *testing.T, m *Module, tenant model.TenantID, profile ProviderProfile, workspace, mode string) runDTO {
	t.Helper()
	dto, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, WorkspaceRef: workspace,
		PermissionMode: mode, Model: "test-model", ProviderProfileRef: profile.Ref,
		Actor: "user:u1", ActorKind: model.ActorUser,
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	if dto.State != stateRunning {
		t.Fatalf("state = %q, want running", dto.State)
	}
	return dto
}

func stopReachRun(t *testing.T, m *Module, tenant model.TenantID, dto runDTO) {
	t.Helper()
	if _, err := m.stopRun(context.Background(), tenant, dto.RunRef, "user:u1", model.ActorUser); err != nil {
		t.Fatalf("stopRun: %v", err)
	}
}

func launchRefOf(t *testing.T, dto runDTO) string {
	t.Helper()
	identity, ok := dto.Completion.Identity()
	if !ok {
		t.Fatal("successful launch has no completion identity")
	}
	return identity.RuntimeLaunchID.String()
}

// reachPublications records what the sessions module publishes, with no bus and no
// consumer behind it.
type reachPublications struct {
	mu     sync.Mutex
	events []event.Event
}

func recordReachPublications(m *Module) *reachPublications {
	r := &reachPublications{}
	m.publishObservation = func(_ context.Context, e event.Event) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.events = append(r.events, e)
		return nil
	}
	return r
}

// launch returns the session-launch observations published for origin, and the expiry
// events published for it.
func (r *reachPublications) launch(origin string) (observed []event.Event, expired []event.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		switch e.Type {
		case event.TypeEdgeObserved:
			if edge, ok := event.EdgeOf(e); ok && edge.Source == sdkmodel.SignalSessionLaunch && edge.OriginRef == origin {
				observed = append(observed, e)
			}
		case event.TypeSessionReachExpired:
			if edge, ok := e.Payload.(sdkmodel.EdgeObservation); ok && edge.OriginRef == origin {
				expired = append(expired, e)
			}
		}
	}
	return observed, expired
}

// The reach a session's start publishes is Community code, read by every consumer of the
// observation stream. The licensed build's access map turns it into edges
// (runtime_reach_accessmap_test.go, an Engineer file); this holds the publication itself
// with no access map: one folder observation for the launch, as a session projection of
// this module, its mode from the final confinement policy, and the launch's expiry when
// the session stops.
func TestSessionStart_PublishesItsFolderReachWithoutTheAccessMap(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		required bool
		mode     string
		want     sdkmodel.AccessMode
	}{
		{"writable folder", false, "default", sdkmodel.ModeReadWrite},
		{"read-only confinement", true, "plan", sdkmodel.ModeRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()),
				WithConfinement([]string{t.TempDir()}, tc.required))
			m.UseExecutionEnvironmentRef(testEnvRef)
			published := recordReachPublications(m)
			root := filepath.Join(t.TempDir(), "reach-folder")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			ws := registerTestWorkspace(t, m, tenant, root)
			profile := mustCreateProfile(t, m, tenant, CreateProfileInput{
				Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: "folder reach",
				AuthSource: AuthSourceAccountHome,
			})
			dto := startReachRun(t, m, tenant, profile, ws, tc.mode)
			origin := launchRefOf(t, dto)

			var observed []event.Event
			waitFor(t, "the session's folder reach publication", func() bool {
				observed, _ = published.launch(origin)
				return len(observed) > 0
			})
			if len(observed) != 1 {
				t.Fatalf("the launch published %d reach observations, want the folder alone: %+v", len(observed), observed)
			}
			e := observed[0]
			edge, _ := event.EdgeOf(e)
			if !e.SessionProjection || e.Source != Name || e.Tenant != tenant.String() {
				t.Errorf("projection=%v source=%q tenant=%q: the access map accepts a launch grant only as this module's session projection",
					e.SessionProjection, e.Source, e.Tenant)
			}
			if edge.OriginKind != "session" || edge.ResourceKind != "resource" || !strings.HasPrefix(edge.ResourceRef, "workspace:") {
				t.Errorf("observation = %s -> %s %q, want session -> resource workspace:…", edge.OriginKind, edge.ResourceKind, edge.ResourceRef)
			}
			if edge.Mode != tc.want {
				t.Errorf("mode = %q, want %q from the final confinement policy", edge.Mode, tc.want)
			}
			if edge.ToolRef != "claude" || edge.Confidence != sdkmodel.ConfidenceAttributed {
				t.Errorf("tool=%q confidence=%q, want claude, attributed", edge.ToolRef, edge.Confidence)
			}

			stopReachRun(t, m, tenant, dto)
			var expired []event.Event
			waitFor(t, "the launch's reach expiry", func() bool {
				_, expired = published.launch(origin)
				return len(expired) > 0
			})
			if x := expired[0]; !x.SessionProjection || x.Source != Name || x.Tenant != tenant.String() {
				t.Errorf("expiry projection=%v source=%q tenant=%q, want this module's session projection",
					x.SessionProjection, x.Source, x.Tenant)
			}
		})
	}
}
