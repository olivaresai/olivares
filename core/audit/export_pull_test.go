// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package audit_test

import (
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
)

// The pull export offers two file formats beside the SIEM dialects (A8 row 8.3). They are
// not in the SIEM registry: a push destination renders only what Formats() lists.
func TestPullFormatsAddCSVAndJSONToTheSIEMRegistryWithoutChangingIt(t *testing.T) {
	siem := audit.Formats()
	pull := audit.PullFormats()
	want := append(append([]audit.Format(nil), siem...), audit.FormatCSV, audit.FormatJSON)
	if !reflect.DeepEqual(pull, want) {
		t.Fatalf("PullFormats() = %v, want the SIEM registry then csv and json: %v", pull, want)
	}
	if got, wantList := audit.PullFormatList(), "cef|leef|syslog|otlp|otlp_envelope|otlp_log_record|ocsf|csv|json"; got != wantList {
		t.Errorf("PullFormatList() = %q, want %q", got, wantList)
	}
	for _, f := range []audit.Format{audit.FormatCSV, audit.FormatJSON} {
		if !audit.ValidPullFormat(f) {
			t.Errorf("%q is not a valid pull format", f)
		}
		if audit.ValidFormat(f) {
			t.Errorf("%q is in the SIEM registry: push and the case export would be offered it", f)
		}
	}
	for _, f := range siem {
		if !audit.ValidPullFormat(f) {
			t.Errorf("%q is a SIEM format and not a valid pull format", f)
		}
	}
	for _, f := range []audit.Format{"CSV", " csv", "csv ", "xlsx", ""} {
		if audit.ValidPullFormat(f) {
			t.Errorf("%q was accepted as a pull format", f)
		}
	}
	if audit.FormatCSV != "csv" || audit.FormatJSON != "json" {
		t.Errorf("tokens = %q, %q", audit.FormatCSV, audit.FormatJSON)
	}
}
