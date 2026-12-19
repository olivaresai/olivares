// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcpaudit

import (
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCategoryFromLogNameTable(t *testing.T) {
	cases := []struct {
		name    string
		logName string
		want    auditCategory
	}{
		{
			name:    "encoded admin activity",
			logName: "projects/p1/logs/cloudaudit.googleapis.com%2Factivity",
			want:    catAdminActivity,
		},
		{
			name:    "raw slash admin activity",
			logName: "organizations/123/logs/cloudaudit.googleapis.com/activity",
			want:    catAdminActivity,
		},
		{
			name:    "encoded data access",
			logName: "projects/p1/logs/cloudaudit.googleapis.com%2Fdata_access",
			want:    catDataAccess,
		},
		{
			name:    "raw slash data access",
			logName: "projects/p1/logs/cloudaudit.googleapis.com/data_access",
			want:    catDataAccess,
		},
		{
			name:    "encoded system event",
			logName: "projects/p1/logs/cloudaudit.googleapis.com%2Fsystem_event",
			want:    catSystemEvent,
		},
		{
			name:    "raw slash system event",
			logName: "projects/p1/logs/cloudaudit.googleapis.com/system_event",
			want:    catSystemEvent,
		},
		{
			name:    "encoded policy denied",
			logName: "projects/p1/logs/cloudaudit.googleapis.com%2Fpolicy",
			want:    catPolicyDenied,
		},
		{
			name:    "raw slash policy denied",
			logName: "projects/p1/logs/cloudaudit.googleapis.com/policy",
			want:    catPolicyDenied,
		},
		{
			name:    "unknown cloudaudit suffix",
			logName: "projects/p1/logs/cloudaudit.googleapis.com%2Fother",
			want:    catUnknown,
		},
		{
			name:    "non-audit log ending in activity is unknown",
			logName: "projects/p1/logs/custom.example.com/activity",
			want:    catUnknown,
		},
		{
			name:    "empty logName",
			logName: "",
			want:    catUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := categoryFromLogName(tc.logName); got != tc.want {
				t.Fatalf("categoryFromLogName(%q) = %v, want %v", tc.logName, got, tc.want)
			}
		})
	}
}

func TestShortMethodTable(t *testing.T) {
	cases := []struct {
		name   string
		method string
		want   string
	}{
		{name: "AIP-136 dotted method", method: "google.iam.admin.v1.CreateServiceAccount", want: "CreateServiceAccount"},
		{name: "storage object get", method: "storage.objects.get", want: "get"},
		{name: "bare verb without dots", method: "SetIamPolicy", want: "SetIamPolicy"},
		{name: "empty method", method: "", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortMethod(tc.method); got != tc.want {
				t.Fatalf("shortMethod(%q) = %q, want %q", tc.method, got, tc.want)
			}
		})
	}
}

func TestClassifyMethodTable(t *testing.T) {
	cases := []struct {
		name   string
		cat    auditCategory
		method string
		want   model.AccessMode
	}{
		{
			name:   "admin activity always write even with read verb",
			cat:    catAdminActivity,
			method: "google.iam.admin.v1.GetServiceAccount",
			want:   model.ModeWrite,
		},
		{
			name:   "data access write verb create",
			cat:    catDataAccess,
			method: "google.iam.admin.v1.CreateServiceAccount",
			want:   model.ModeWrite,
		},
		{
			name:   "data access write verb set",
			cat:    catDataAccess,
			method: "google.cloud.resourcemanager.v3.Projects.SetIamPolicy",
			want:   model.ModeWrite,
		},
		{
			name:   "data access read verb get",
			cat:    catDataAccess,
			method: "storage.objects.get",
			want:   model.ModeRead,
		},
		{
			name:   "data access read verb test",
			cat:    catDataAccess,
			method: "google.iam.v1.IAMPolicy.TestIamPermissions",
			want:   model.ModeRead,
		},
		{
			name:   "unknown category read verb list",
			cat:    catUnknown,
			method: "v1.compute.instances.aggregatedList",
			want:   model.ModeRead,
		},
		{
			name:   "unrecognized verb yields unknown",
			cat:    catDataAccess,
			method: "google.custom.v1.Frobnicate",
			want:   model.ModeUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyMethod(tc.cat, tc.method); got != tc.want {
				t.Fatalf("classifyMethod(%v, %q) = %v, want %v", tc.cat, tc.method, got, tc.want)
			}
		})
	}
}

func TestNormalizeOrgIDAndSplitCSVTable(t *testing.T) {
	orgCases := []struct {
		name string
		in   string
		want string
	}{
		{name: "bare number", in: "123456789012", want: "123456789012"},
		{name: "prefixed org", in: "organizations/123456789012", want: "123456789012"},
		{name: "trimmed with spaces", in: "  organizations/ 998877  ", want: "998877"},
		{name: "blank", in: "   ", want: ""},
	}
	for _, tc := range orgCases {
		t.Run("org/"+tc.name, func(t *testing.T) {
			if got := normalizeOrgID(tc.in); got != tc.want {
				t.Fatalf("normalizeOrgID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	csvCases := []struct {
		name string
		in   string
		want []string
	}{
		{name: "multiple items", in: "proj-a, proj-b , , proj-c,", want: []string{"proj-a", "proj-b", "proj-c"}},
		{name: "empty", in: "  ,  ", want: nil},
	}
	for _, tc := range csvCases {
		t.Run("csv/"+tc.name, func(t *testing.T) {
			got := splitCSV(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("splitCSV(%q) = %v, want %v", tc.in, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("splitCSV(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestAuditResourceNamesTable(t *testing.T) {
	cases := []struct {
		name string
		cfg  config
		want []string
	}{
		{
			name: "org and projects",
			cfg:  config{orgID: "111", projects: []string{"p1", "p2"}},
			want: []string{"organizations/111", "projects/p1", "projects/p2"},
		},
		{
			name: "projects only",
			cfg:  config{projects: []string{"p1"}},
			want: []string{"projects/p1"},
		},
		{
			name: "empty scope",
			cfg:  config{},
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cfg.auditResourceNames()
			if len(got) != len(tc.want) {
				t.Fatalf("auditResourceNames() = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("resource[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestEdgeAndFindingBuilders(t *testing.T) {
	at := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

	inv := inventoryEdge(originOrganization, "123", resProject, "proj-a", at)
	if inv.OriginKind != originOrganization || inv.ResourceKind != resProject || inv.Source != signalGCP || inv.Mode != model.ModeUnknown || inv.Confidence != model.ConfidenceAttributed || !inv.ObservedAt.Equal(at) {
		t.Fatalf("unexpected inventoryEdge: %#v", inv)
	}

	act := activityEdge("alice@example.com", "iam.googleapis.com:CreateServiceAccount", "iam.googleapis.com", model.ModeWrite, model.ConfidenceAttributed, at)
	if act.OriginKind != identity.OriginKind || act.ResourceKind != resGCPAPI || act.Source != signalGCPAudit || act.Mode != model.ModeWrite || act.ToolRef != "iam.googleapis.com" {
		t.Fatalf("unexpected activityEdge: %#v", act)
	}

	rawErr := errors.New("http 403 forbidden with token=secret-value")
	hf := healthFinding(subjectAudit, "projects/p1", "audit list failed", rawErr, at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.DetailHash == "" || hf.DetailHash == rawErr.Error() {
		t.Fatalf("unexpected healthFinding: %#v", hf)
	}

	cf := coverageFinding(subjectInventory, "organizations/123", "pagination cap hit", at)
	if cf.Kind != "health" || cf.Severity != model.SeverityLow || cf.DetailHash != "" || !cf.OccurredAt.Equal(at) {
		t.Fatalf("unexpected coverageFinding: %#v", cf)
	}
}

func TestLoadConfigDefaultsAndErrorsTable(t *testing.T) {
	client := &http.Client{Timeout: time.Second}
	missingFile := filepath.Join(t.TempDir(), "missing-sa.json")

	cases := []struct {
		name        string
		settings    map[string]string
		wantErr     bool
		wantOffline bool
		wantOrg     string
		wantProjs   int
	}{
		{
			name: "offline clamps non-positive bounds to defaults",
			settings: map[string]string{
				cfgLookback:  "-5m",
				cfgMaxEvents: "0",
				cfgMaxPages:  "-1",
				cfgTimeout:   "0s",
			},
			wantOffline: true,
		},
		{
			name: "static token with org and projects succeeds",
			settings: map[string]string{
				cfgAccessToken:    "tok-123",
				cfgOrganizationID: "organizations/555",
				cfgProjects:       "p1, p2",
			},
			wantOrg:   "555",
			wantProjs: 2,
		},
		{
			name: "token with enabled services and no scope errors",
			settings: map[string]string{
				cfgAccessToken: "tok-123",
			},
			wantErr: true,
		},
		{
			name: "token with all services disabled and no scope allowed",
			settings: map[string]string{
				cfgAccessToken:     "tok-123",
				cfgEnableInventory: "false",
				cfgEnableAudit:     "false",
			},
		},
		{
			name: "unreadable credentials_file errors",
			settings: map[string]string{
				cfgCredentialsFile: missingFile,
				cfgProjects:        "p1",
			},
			wantErr: true,
		},
		{
			name: "malformed credentials_json errors",
			settings: map[string]string{
				cfgCredentialsJSON: "{not-json",
				cfgProjects:        "p1",
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings}, client)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (cfg=%#v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantOffline && got.tokens != nil {
				t.Errorf("expected nil tokens for offline config")
			}
			if !tc.wantOffline && got.tokens == nil {
				t.Errorf("expected non-nil tokens")
			}
			if got.orgID != tc.wantOrg {
				t.Errorf("orgID = %q, want %q", got.orgID, tc.wantOrg)
			}
			if len(got.projects) != tc.wantProjs {
				t.Errorf("projects = %v, want len %d", got.projects, tc.wantProjs)
			}
			if got.lookback <= 0 || got.maxEvents <= 0 || got.maxPages <= 0 || got.timeout <= 0 {
				t.Errorf("expected positive defaults, got %#v", got)
			}
		})
	}
}
