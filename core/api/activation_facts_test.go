// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestActivationAddonFactsPreserveUnknownAndKnownFalse(t *testing.T) {
	for _, value := range []*bool{nil, new(bool), new(true)} {
		data, err := json.Marshal(ActivationAddonDTO{Key: "control", InBuild: value, LicenseCovered: value})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"in_build", "license_covered"} {
			got, exists := fields[key]
			if value == nil {
				if exists {
					t.Errorf("unknown %s must be omitted, got %v", key, got)
				}
			} else if !exists || got != *value {
				t.Errorf("known %s = %v (present=%v), want %v", key, got, exists, *value)
			}
		}
	}
}

// A request names a preset or one family, never both and never neither; a family
// reaches the service as the selection "family:<key>", which a preset name can
// never spell (the regulated preset and the regulated family are different sets).
func TestActivationSelectionFromARequest(t *testing.T) {
	for _, tc := range []struct {
		name, preset, family, want string
		wantErr                    bool
	}{
		{name: "preset", preset: "starter", want: "starter"},
		{name: "family", family: "regulated", want: "family:regulated"},
		{name: "family with surrounding space", family: " regulated ", want: "family:regulated"},
		{name: "a list is not a family", family: "regulated,enterprise", wantErr: true},
		{name: "a combination is not a family", family: "regulated+business", wantErr: true},
		{name: "both", preset: "starter", family: "business", wantErr: true},
		{name: "neither", wantErr: true},
		{name: "blank", preset: " ", family: " ", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := activationSelection(tc.preset, tc.family)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("activationSelection(%q, %q) = %q, %v; want %q, error=%v", tc.preset, tc.family, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

type configurationActivation struct {
	called  int
	request ActivationApplyRequest
}

func (*configurationActivation) ActivationStatus(context.Context) (ActivationStatusDTO, error) {
	return ActivationStatusDTO{}, nil
}
func (*configurationActivation) ActivationPreview(context.Context, string) (ActivationPlanDTO, error) {
	return ActivationPlanDTO{}, nil
}
func (s *configurationActivation) ActivationApply(_ context.Context, request ActivationApplyRequest) (ActivationStatusDTO, error) {
	s.called++
	s.request = request
	return ActivationStatusDTO{Edition: "enterprise"}, nil
}

func TestActivationConfigurationUsesTheExistingApplyAuthority(t *testing.T) {
	secret := "fixture-" + t.Name()
	configuration, err := json.Marshal(map[string]string{"credential": secret})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"action": "configure", "addon": "example", "configuration": json.RawMessage(configuration), "validate_only": true})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []bool{false, true} {
		service := &configurationActivation{}
		server := &Server{activation: service}
		principal := auth.Principal{Kind: auth.KindUser, AAL: auth.AAL1, CredID: model.NewID(), UserID: model.NewID(), Superadmin: true, DisplayName: "Configuration administrator"}
		expected := http.StatusOK
		if token {
			principal.Kind = auth.KindToken
			principal.AAL = 0
			expected = http.StatusForbidden
		}
		ctx := auth.WithStepUpSource(context.Background(), func(context.Context) (string, error) { return auth.StepUpNone, nil })
		request := httptest.NewRequest(http.MethodPost, "/v1/console/activation/apply", strings.NewReader(string(payload))).WithContext(ctx)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		server.handleActivationApply(response, request, ModuleContext{Principal: principal})
		if response.Code != expected {
			t.Fatalf("token=%v: HTTP %d, want %d: %s", token, response.Code, expected, response.Body.String())
		}
		if token {
			if service.called != 0 {
				t.Fatal("a token bypassed the existing session requirement")
			}
			continue
		}
		if service.called != 1 || string(service.request.Configuration) != string(configuration) || service.request.Actor != principal.DisplayName || !service.request.ValidateOnly {
			t.Fatalf("configuration did not use the authenticated apply service: calls=%d actor=%q", service.called, service.request.Actor)
		}
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("configuration secret returned in activation status")
		}
	}
}
