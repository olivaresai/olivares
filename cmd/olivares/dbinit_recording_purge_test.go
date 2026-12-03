// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// db init says what it did about the recording purge role, in the text and in -o json,
// never nothing: a deployment it could not provision reads why and the step that does.
func TestDBInitSaysWhatItDidAboutTheRecordingPurgeRole(t *testing.T) {
	spec, res := l3ProvisionFixture(true, true)
	res.RecordingPurge = "not provisioned: the role olivares_dba running db init is neither a superuser nor CREATEROLE; the recording purge refuses until it is: run `olivares db init` …"
	text, _ := l3RunRenderer(t, "", func(cmd *cobra.Command) error {
		return renderDBInitResult(cmd, spec, res, "/tmp/db-init-render-fixture")
	})
	if !strings.Contains(text, "\nrecording purge role: "+res.RecordingPurge+"\n") {
		t.Fatalf("db init text does not say what it did about the purge role:\n%s", text)
	}
	doc, _ := l3RunRenderer(t, "json", func(cmd *cobra.Command) error {
		return renderDBInitResult(cmd, spec, res, "/tmp/db-init-render-fixture")
	})
	if got, _ := mustJSONObject(t, "db init (purge role)", doc)["recording_purge"].(string); got != res.RecordingPurge {
		t.Fatalf("recording_purge = %q, want %q", got, res.RecordingPurge)
	}
}
