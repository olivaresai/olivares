// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestKeptAddons(t *testing.T) {
	cases := []struct {
		name    string
		entries []ActivationEntry
		want    []string
	}{
		{
			name:    "empty entries",
			entries: nil,
			want:    nil,
		},
		{
			name: "filters non-overlaid and sorts unique keys",
			entries: []ActivationEntry{
				{Addon: "reporting", Env: "OLIVARES_REPORTING_CONFIG", Value: "/etc/rep.json", State: ActivationActive},
				{Addon: "pending-addon", Env: "OLIVARES_PENDING", Value: "/etc/p.json", State: ActivationPending},
				{Addon: "no-env", Env: "", Value: "true", State: ActivationActive},
				{Addon: "no-value", Env: "OLIVARES_NV", Value: "", State: ActivationActive},
				{Addon: "finops", Env: "OLIVARES_FINOPS_CONFIG", Value: "/etc/fin.json", State: ActivationActive},
				{Addon: "reporting", Env: "OLIVARES_REPORTING_CONFIG", Value: "/etc/rep2.json", State: ActivationActive},
			},
			want: []string{"finops", "reporting"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := keptAddons(tc.entries); !slices.Equal(got, tc.want) {
				t.Errorf("keptAddons() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestActivationListOrEmpty(t *testing.T) {
	if got := activationListOrEmpty(nil); got == nil || len(got) != 0 {
		t.Fatalf("activationListOrEmpty(nil) = %#v, want non-nil empty slice", got)
	}
	in := []string{"a", "b"}
	if got := activationListOrEmpty(in); !slices.Equal(got, in) {
		t.Fatalf("activationListOrEmpty(%v) = %v, want same elements", in, got)
	}
}

func TestLicenseReleaseAndKeptSentences(t *testing.T) {
	if got := licenseReleaseSentence(licenseRelease{}); got != "" {
		t.Errorf("licenseReleaseSentence(empty) = %q, want empty", got)
	}
	rel := licenseReleaseSentence(licenseRelease{Released: []string{"server-tool-egress", "tool-pinning"}})
	if !strings.Contains(rel, "server-tool-egress, tool-pinning") || !strings.Contains(rel, "audit log") {
		t.Errorf("licenseReleaseSentence() = %q, want add-on list and audit log mention", rel)
	}

	if got := licenseKeptSentence(licenseRelease{}, "/var/lib/olivares"); got != "" {
		t.Errorf("licenseKeptSentence(empty) = %q, want empty", got)
	}
	kept := licenseKeptSentence(licenseRelease{Kept: []string{"finops", "reporting"}}, "/var/lib/olivares")
	for _, want := range []string{
		"finops, reporting",
		"Olivares AI Community does not start while they are on",
		"`sudo olivares enterprise disable finops reporting --data-dir /var/lib/olivares --yes`",
	} {
		if !strings.Contains(kept, want) {
			t.Errorf("licenseKeptSentence() missing %q in %q", want, kept)
		}
	}
}

func TestEnterpriseDisableCommand(t *testing.T) {
	cases := []struct {
		name    string
		keys    []string
		dataDir string
		want    string
	}{
		{
			name:    "simple path unquoted",
			keys:    []string{"finops"},
			dataDir: "/var/lib/olivares",
			want:    "`sudo olivares enterprise disable finops --data-dir /var/lib/olivares --yes`",
		},
		{
			name:    "path with space is shell-quoted",
			keys:    []string{"finops", "reporting"},
			dataDir: "/var/lib/olivares data",
			want:    "`sudo olivares enterprise disable finops reporting --data-dir '/var/lib/olivares data' --yes`",
		},
		{
			name:    "path with single quote escapes safely",
			keys:    []string{"reporting"},
			dataDir: "/tmp/o'reilly",
			want:    "`sudo olivares enterprise disable reporting --data-dir '/tmp/o'\\''reilly' --yes`",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := enterpriseDisableCommand(tc.keys, tc.dataDir); got != tc.want {
				t.Errorf("enterpriseDisableCommand() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadActivationAuditJournal(t *testing.T) {
	t.Run("missing file returns error", func(t *testing.T) {
		if _, err := readActivationAuditJournal(filepath.Join(t.TempDir(), "missing.jsonl")); err == nil {
			t.Fatal("expected error for missing journal file")
		}
	})

	t.Run("valid multi-line journal skips blank lines", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), activationAuditJournalFile)
		content := "\n" +
			`{"id":"r1","at":"2026-10-01T00:00:00Z","actor":"system:license-released","actor_kind":"system","action":"enterprise.activation.released","meta":{"via":"deactivate"}}` + "\n" +
			"   \t  \n" +
			`{"id":"r2","at":"2026-10-01T00:01:00Z","actor":"admin","actor_kind":"user","action":"enterprise.activation.disabled"}` + "\n"
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		recs, err := readActivationAuditJournal(p)
		if err != nil {
			t.Fatalf("readActivationAuditJournal() unexpected error: %v", err)
		}
		if len(recs) != 2 || recs[0].ID != "r1" || recs[1].ID != "r2" || recs[0].Meta["via"] != "deactivate" {
			t.Fatalf("readActivationAuditJournal() = %+v, want 2 parsed records", recs)
		}
	})

	t.Run("empty file returns nil records and nil error", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "empty.jsonl")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		recs, err := readActivationAuditJournal(p)
		if err != nil || len(recs) != 0 {
			t.Fatalf("readActivationAuditJournal(empty) = (%+v, %v), want empty/nil", recs, err)
		}
	})

	t.Run("malformed line reports 1-based record index", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "bad.jsonl")
		content := `{"id":"r1","action":"ok"}` + "\n{not-json\n"
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readActivationAuditJournal(p); err == nil || !strings.Contains(err.Error(), "line 2:") {
			t.Fatalf("readActivationAuditJournal(malformed) err = %v, want error naming line 2", err)
		}
	})
}

func TestReleaseLicensedDefaultsNoManifestAndOperatorOnly(t *testing.T) {
	t.Run("no manifest returns zero release and nil error", func(t *testing.T) {
		got, err := releaseLicensedDefaults(t.TempDir(), "deactivate", time.Now())
		if err != nil {
			t.Fatalf("releaseLicensedDefaults() unexpected error: %v", err)
		}
		if len(got.Released) != 0 || len(got.Kept) != 0 {
			t.Fatalf("releaseLicensedDefaults(empty dir) = %+v, want zero", got)
		}
	})

	t.Run("operator-only manifest reports kept addons without mutating", func(t *testing.T) {
		dir := t.TempDir()
		manifest := ActivationManifest{
			Version: activationManifestVersion,
			Entries: []ActivationEntry{
				{Addon: "reporting", Env: "OLIVARES_REPORTING_CONFIG", Value: "/etc/rep.json", State: ActivationActive},
				{Addon: "finops", Env: "OLIVARES_FINOPS_CONFIG", Value: "/etc/fin.json", State: ActivationActive},
			},
		}
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		mPath := ActivationManifestPath(dir)
		if err := os.WriteFile(mPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}

		got, err := releaseLicensedDefaults(dir, "deactivate", time.Now())
		if err != nil {
			t.Fatalf("releaseLicensedDefaults() unexpected error: %v", err)
		}
		if len(got.Released) != 0 || !slices.Equal(got.Kept, []string{"finops", "reporting"}) {
			t.Fatalf("releaseLicensedDefaults() = %+v, want Released=[] Kept=[finops reporting]", got)
		}
	})
}
