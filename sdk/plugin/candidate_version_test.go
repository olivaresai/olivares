// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"bytes"
	"strings"
	"testing"
)

func TestCandidateVersionAnswer(t *testing.T) {
	commit := strings.Repeat("a", 40)
	query := []string{"version", "--output", "json"}
	for _, tc := range []struct {
		name, version, commit string
		args                  []string
		want                  bool
	}{
		{"candidate", "1.0-rc.7", commit, query, true},
		{"unstamped plugin", "", "", query, false},
		{"missing revision", "1.0-rc.7", "", query, false},
		{"missing version", "", commit, query, false},
		{"ordinary handshake", "1.0-rc.7", commit, nil, false},
		{"different command", "1.0-rc.7", commit, []string{"version"}, false},
		{"additional argument", "1.0-rc.7", commit, append(append([]string{}, query...), "other"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			answered, err := answerCandidateVersion(tc.args, &output, tc.version, tc.commit)
			if err != nil || answered != tc.want {
				t.Fatalf("answered = %v, err = %v", answered, err)
			}
			want := ""
			if tc.want {
				want = "{\"version\":\"1.0-rc.7\",\"commit\":\"" + commit + "\"}\n"
			}
			if output.String() != want {
				t.Fatalf("version response = %q, want %q", output.String(), want)
			}
		})
	}
}
