// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	goplugin "github.com/hashicorp/go-plugin"
)

type serveCovFailWriter struct {
	err error
}

func (w serveCovFailWriter) Write(_ []byte) (int, error) {
	return 0, w.err
}

func TestAnswerCandidateVersionTableCoverage(t *testing.T) {
	writeErr := errors.New("broken pipe")

	cases := []struct {
		name        string
		args        []string
		version     string
		commit      string
		failWrite   bool
		wantHandled bool
		wantErr     error
	}{
		{
			name:        "empty version and commit ignored",
			args:        []string{"version", "--output", "json"},
			version:     "",
			commit:      "",
			wantHandled: false,
		},
		{
			name:        "missing version ignored",
			args:        []string{"version", "--output", "json"},
			version:     "",
			commit:      "abc1234",
			wantHandled: false,
		},
		{
			name:        "missing commit ignored",
			args:        []string{"version", "--output", "json"},
			version:     "1.0.3",
			commit:      "",
			wantHandled: false,
		},
		{
			name:        "no args ignored",
			args:        nil,
			version:     "1.0.3",
			commit:      "abc1234",
			wantHandled: false,
		},
		{
			name:        "wrong format flag ignored",
			args:        []string{"version", "--output", "text"},
			version:     "1.0.3",
			commit:      "abc1234",
			wantHandled: false,
		},
		{
			name:        "extra trailing arg ignored",
			args:        []string{"version", "--output", "json", "--extra"},
			version:     "1.0.3",
			commit:      "abc1234",
			wantHandled: false,
		},
		{
			name:        "exact candidate version invocation encodes JSON",
			args:        []string{"version", "--output", "json"},
			version:     "1.0.3-rc1",
			commit:      "deadbeef",
			wantHandled: true,
		},
		{
			name:        "writer error returns handled true and error",
			args:        []string{"version", "--output", "json"},
			version:     "1.0.3",
			commit:      "cafebabe",
			failWrite:   true,
			wantHandled: true,
			wantErr:     writeErr,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.failWrite {
				handled, err := answerCandidateVersion(tc.args, serveCovFailWriter{err: writeErr}, tc.version, tc.commit)
				if handled != tc.wantHandled {
					t.Fatalf("handled = %v, want %v", handled, tc.wantHandled)
				}
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}

			var buf bytes.Buffer
			handled, err := answerCandidateVersion(tc.args, &buf, tc.version, tc.commit)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if handled != tc.wantHandled {
				t.Fatalf("handled = %v, want %v", handled, tc.wantHandled)
			}
			if !tc.wantHandled {
				if buf.Len() != 0 {
					t.Fatalf("unexpected output %q when not handled", buf.String())
				}
				return
			}

			var got struct {
				Version string `json:"version"`
				Commit  string `json:"commit"`
			}
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatalf("invalid JSON %q: %v", buf.String(), err)
			}
			if got.Version != tc.version || got.Commit != tc.commit {
				t.Fatalf("decoded = %+v, want version=%q commit=%q", got, tc.version, tc.commit)
			}
		})
	}
}

func TestPluginMapsTableCoverage(t *testing.T) {
	cases := []struct {
		name      string
		makeMap   func() goplugin.PluginSet
		wantKey   string
		checkImpl func(t *testing.T, p goplugin.Plugin)
	}{
		{
			name:    "SourcePluginMap",
			makeMap: SourcePluginMap,
			wantKey: SourcePluginName,
			checkImpl: func(t *testing.T, p goplugin.Plugin) {
				t.Helper()
				sp, ok := p.(*SourcePlugin)
				if !ok {
					t.Fatalf("got %T, want *SourcePlugin", p)
				}
				if sp.Impl != nil {
					t.Fatal("host-side SourcePlugin.Impl must be nil")
				}
			},
		},
		{
			name:    "OutputPluginMap",
			makeMap: OutputPluginMap,
			wantKey: OutputPluginName,
			checkImpl: func(t *testing.T, p goplugin.Plugin) {
				t.Helper()
				op, ok := p.(*OutputPlugin)
				if !ok {
					t.Fatalf("got %T, want *OutputPlugin", p)
				}
				if op.Impl != nil {
					t.Fatal("host-side OutputPlugin.Impl must be nil")
				}
			},
		},
		{
			name:    "ContentSourcePluginMap",
			makeMap: ContentSourcePluginMap,
			wantKey: ContentSourcePluginName,
			checkImpl: func(t *testing.T, p goplugin.Plugin) {
				t.Helper()
				cp, ok := p.(*ContentSourcePlugin)
				if !ok {
					t.Fatalf("got %T, want *ContentSourcePlugin", p)
				}
				if cp.Impl != nil {
					t.Fatal("host-side ContentSourcePlugin.Impl must be nil")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m1 := tc.makeMap()
			if len(m1) != 1 {
				t.Fatalf("len(map) = %d, want 1", len(m1))
			}
			plug, ok := m1[tc.wantKey]
			if !ok {
				t.Fatalf("missing key %q in plugin map", tc.wantKey)
			}
			tc.checkImpl(t, plug)

			// Mutating the returned map must not affect a subsequent call.
			delete(m1, tc.wantKey)
			m2 := tc.makeMap()
			if _, ok := m2[tc.wantKey]; !ok {
				t.Fatalf("subsequent call lost key %q after mutating prior map", tc.wantKey)
			}
		})
	}
}
