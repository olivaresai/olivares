// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Rights data whose age nobody could read answers 503 with its reason to a caller who waits
// and 408 to one who left, never 403 rights_data_stale: at the sign-in and at an
// administrative action. Data past its instant keeps the 403.
func TestUnreadRightsDataIsNotAnsweredAsStale(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.adminLogin()
		for _, act := range []struct {
			name, path, token string
			body              map[string]any
		}{
			{"sign-in", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}},
			{"administrative action", "/v1/users", admin, map[string]any{"email": "new@x.io", "password": "supersecret2"}},
		} {
			for _, port := range []struct {
				name   string
				answer func(ctx context.Context, leave func()) (time.Time, error)
				status int
				code   string
			}{
				{"past", func(context.Context, func()) (time.Time, error) { return time.Now().Add(-time.Second), nil },
					http.StatusForbidden, "rights_data_stale"},
				{"unread", func(context.Context, func()) (time.Time, error) {
					return time.Time{}, errors.New("directory cache unreadable")
				},
					http.StatusServiceUnavailable, "rights_data_unavailable"},
				{"left", func(ctx context.Context, leave func()) (time.Time, error) { leave(); return time.Time{}, ctx.Err() },
					http.StatusRequestTimeout, "request_abandoned"},
			} {
				t.Run(act.name+"/"+port.name, func(t *testing.T) {
					ctx, leave := context.WithCancel(context.Background())
					defer leave()
					h.authr.WithFreshnessSource(func(ctx context.Context, _ model.ID) (time.Time, error) { return port.answer(ctx, leave) })
					defer h.authr.WithFreshnessSource(nil)
					r := h.serveWithin(ctx, http.MethodPost, act.path, act.token, act.body, nil)
					refusal, _ := r.body["error"].(map[string]any)
					if code, _ := refusal["code"].(string); r.code != port.status || code != port.code {
						t.Errorf("= %d %s, want %d %s", r.code, r.raw, port.status, port.code)
					}
					if got := r.hdr.Get("Retry-After") != ""; got != (port.status == http.StatusServiceUnavailable) {
						t.Errorf("Retry-After = %q on a %d", r.hdr.Get("Retry-After"), r.code)
					}
				})
			}
		}
	})
}

const stepUpCapPerm auth.Permission = "stepupcap:item:write"

// stepUpCapModule mounts one governed collection route under an AAL3 assurance floor so
// POST /v1/auth/capabilities evaluates RequiresStepUp and StepUpRefusal on a registered
// capability descriptor.
type stepUpCapModule struct{}

func (stepUpCapModule) APINamespace() string           { return "stepupcap" }
func (stepUpCapModule) Permissions() []auth.Permission { return []auth.Permission{stepUpCapPerm} }
func (stepUpCapModule) Actions() []auth.CedarAction    { return []auth.CedarAction{"stepupcap:write"} }

func (stepUpCapModule) APIRoutes(reg api.RouteRegistrar) {
	governed, ok := reg.(interface {
		HandlePolicy(method, pattern string, perm auth.Permission, meta api.RouteMetadata, h api.ModuleHandler)
	})
	if !ok {
		panic("registrar does not implement HandlePolicy")
	}
	governed.HandlePolicy(http.MethodPost, "/items", stepUpCapPerm, api.RouteMetadata{
		RouteMetadata: auth.RouteMetadata{CedarAction: "stepupcap:write", MinimumAAL: auth.AAL3},
	}, func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
		w.WriteHeader(http.StatusNoContent)
	})
}

// The remaining core step-up surfaces — console exposure, lowering the step-up policy,
// and the self-capability projection — answer 503 (or unknown/evidence_unavailable
// inside a capability batch) when the caller waits on an unread rights check, 408 when the
// caller left, and keep their present answers when the data is really out of date.
// GET /v1/auth/whoami is identity rather than a gate: it stays 200 with
// step_up_satisfied=false whenever freshness is unread or past its instant.
func TestUnreadRightsDataOnRemainingCoreStepUpGates(t *testing.T) {
	onEachEngine(t, func(o *api.Options) {
		o.PrincipalEvidenceProducer = o.Authenticator
		o.Modules = append(o.Modules, stepUpCapModule{})
	}, func(t *testing.T, h *harness) {
		root := h.elevatedAdmin()
		tenant := h.createOrg(root, "stepup-gates")
		if err := h.authr.SetAdminStepUp(context.Background(), h.principalOf(root), auth.StepUpPasskey); err != nil {
			t.Fatalf("require passkeys: %v", err)
		}
		defer h.authr.WithFreshnessSource(nil)

		for _, tc := range []struct {
			name   string
			answer func(ctx context.Context, leave func(), call int) (time.Time, error)
			mode   string
		}{
			{
				name: "past",
				answer: func(context.Context, func(), int) (time.Time, error) {
					return time.Now().Add(-time.Second), nil
				},
				mode: "past",
			},
			{
				name: "unread",
				answer: func(context.Context, func(), int) (time.Time, error) {
					return time.Time{}, errors.New("directory cache unreadable")
				},
				mode: "unread",
			},
			{
				name: "left",
				answer: func(ctx context.Context, leave func(), _ int) (time.Time, error) {
					leave()
					return time.Time{}, ctx.Err()
				},
				mode: "left",
			},
		} {
			for _, gate := range []struct {
				name, method, path string
				body               map[string]any
				hdr                map[string]string
			}{
				{"console-exposure", http.MethodPut, "/v1/console/exposure", map[string]any{"public_url": "https://olivares.example.test"}, nil},
				{"lower-step-up", http.MethodPut, "/v1/auth/step-up-policy", map[string]any{"admin_step_up": "none"}, nil},
				{"whoami", http.MethodGet, "/v1/auth/whoami", nil, nil},
				{"capabilities", http.MethodPost, "/v1/auth/capabilities", map[string]any{
					"schema_version": 2,
					"questions":      []map[string]any{{"id": "q1", "kind": "surface", "operation": "POST /v1/m/stepupcap/items"}},
				}, tenantHdr(tenant)},
			} {
				t.Run(gate.name+"/"+tc.name, func(t *testing.T) {
					ctx, leave := context.WithCancel(context.Background())
					defer leave()
					calls := 0
					h.authr.WithFreshnessSource(func(fctx context.Context, _ model.ID) (time.Time, error) {
						calls++
						return tc.answer(fctx, leave, calls)
					})
					r := h.serveWithin(ctx, gate.method, gate.path, root, gate.body, gate.hdr)
					if gate.name == "whoami" {
						// Authenticate already read the session and grants before WithFreshnessSource
						// ran; whoami reports identity (200) with step_up_satisfied=false, not 503.
						if r.code != http.StatusOK || r.body["step_up_satisfied"] != false {
							t.Fatalf("whoami (%s) = %d %s, want 200 step_up_satisfied=false", tc.mode, r.code, r.raw)
						}
						return
					}
					switch tc.mode {
					case "left":
						refusal, _ := r.body["error"].(map[string]any)
						if code, _ := refusal["code"].(string); r.code != http.StatusRequestTimeout || code != "request_abandoned" {
							t.Fatalf("= %d %s, want 408 request_abandoned", r.code, r.raw)
						}
						if got := r.hdr.Get("Retry-After"); got != "" {
							t.Fatalf("Retry-After = %q on 408", got)
						}
					case "unread":
						if gate.name == "capabilities" {
							if r.code != http.StatusOK {
								t.Fatalf("capabilities = %d %s, want 200", r.code, r.raw)
							}
							results, _ := r.body["results"].([]any)
							row, _ := results[0].(map[string]any)
							if row["state"] != "unknown" || row["code"] != "evidence_unavailable" {
								t.Fatalf("capabilities row = %v, want unknown/evidence_unavailable", row)
							}
							return
						}
						refusal, _ := r.body["error"].(map[string]any)
						if code, _ := refusal["code"].(string); r.code != http.StatusServiceUnavailable || code != "rights_data_unavailable" {
							t.Fatalf("= %d %s, want 503 rights_data_unavailable", r.code, r.raw)
						}
						if r.hdr.Get("Retry-After") == "" {
							t.Fatalf("missing Retry-After on 503")
						}
					case "past":
						switch gate.name {
						case "capabilities":
							if r.code != http.StatusOK {
								t.Fatalf("capabilities on past rights = %d %s, want 200", r.code, r.raw)
							}
							results, _ := r.body["results"].([]any)
							row, _ := results[0].(map[string]any)
							if row["state"] != "unknown" || row["code"] != "step_up_required" {
								t.Fatalf("capabilities on past rights = %v, want unknown/step_up_required", row)
							}
						default:
							refusal, _ := r.body["error"].(map[string]any)
							if code, _ := refusal["code"].(string); r.code != http.StatusForbidden || code != "step_up_required" {
								t.Fatalf("= %d %s, want 403 step_up_required", r.code, r.raw)
							}
						}
					}
				})
			}
		}
	})
}
