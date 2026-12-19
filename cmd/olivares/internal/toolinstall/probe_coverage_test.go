// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestCappedBufferCoverage(t *testing.T) {
	cases := []struct {
		name          string
		writes        []string
		wantTruncated bool
		wantLen       int
	}{
		{
			name:          "empty buffer",
			writes:        nil,
			wantTruncated: false,
			wantLen:       0,
		},
		{
			name:          "short writes under cap",
			writes:        []string{"hello ", "world"},
			wantTruncated: false,
			wantLen:       11,
		},
		{
			name:          "exact cap is not truncated",
			writes:        []string{strings.Repeat("a", probeOutputCap)},
			wantTruncated: false,
			wantLen:       probeOutputCap,
		},
		{
			name:          "single write exceeding cap truncates",
			writes:        []string{strings.Repeat("b", probeOutputCap+10)},
			wantTruncated: true,
			wantLen:       probeOutputCap + len("…[truncated]"),
		},
		{
			name:          "multiple writes crossing and exceeding cap",
			writes:        []string{strings.Repeat("c", probeOutputCap-4), "12345678", "extra"},
			wantTruncated: true,
			wantLen:       probeOutputCap + len("…[truncated]"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b cappedBuffer
			for _, w := range tc.writes {
				n, err := b.Write([]byte(w))
				if err != nil {
					t.Fatalf("Write() error = %v", err)
				}
				if n != len(w) {
					t.Fatalf("Write() = %d, want %d", n, len(w))
				}
			}
			if b.truncated != tc.wantTruncated {
				t.Errorf("truncated = %v, want %v", b.truncated, tc.wantTruncated)
			}
			got := b.String()
			if len(got) != tc.wantLen {
				t.Errorf("len(String()) = %d, want %d", len(got), tc.wantLen)
			}
			if tc.wantTruncated && !strings.HasSuffix(got, "…[truncated]") {
				t.Errorf("String() missing truncation suffix")
			}
		})
	}
}

func TestEnvNamesCoverage(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		want []string
	}{
		{
			name: "empty slice",
			env:  nil,
			want: []string{},
		},
		{
			name: "unsorted entries sorted by key",
			env:  []string{"Z_VAR=1", "A_VAR=2=3", "M_VAR="},
			want: []string{"A_VAR", "M_VAR", "Z_VAR"},
		},
		{
			name: "entry without equals sign kept as key",
			env:  []string{"BARE", "ALPHA=ok"},
			want: []string{"ALPHA", "BARE"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := envNames(tc.env)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("envNames(%v) = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}

func TestProbeOutputExcerptCoverage(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantExact string
		wantElide bool
	}{
		{
			name:      "short trimmed output returned intact",
			input:     "  error: flag unknown \n",
			wantExact: "error: flag unknown",
		},
		{
			name:      "exact bound returned intact",
			input:     strings.Repeat("x", probeRefusalBytes),
			wantExact: strings.Repeat("x", probeRefusalBytes),
		},
		{
			name:      "long output keeps head and tail with ellipsis",
			input:     strings.Repeat("H", probeRefusalHead) + strings.Repeat("M", 500) + strings.Repeat("T", probeRefusalBytes-probeRefusalHead),
			wantElide: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := probeOutputExcerpt(tc.input)
			if tc.wantElide {
				if !strings.Contains(got, "\n…\n") {
					t.Fatalf("expected ellipsis separator in %q", got)
				}
				if !strings.HasPrefix(got, strings.Repeat("H", 16)) {
					t.Errorf("excerpt missing head prefix")
				}
				if !strings.HasSuffix(got, strings.Repeat("T", 16)) {
					t.Errorf("excerpt missing tail suffix")
				}
				return
			}
			if got != tc.wantExact {
				t.Errorf("probeOutputExcerpt() = %q, want %q", got, tc.wantExact)
			}
		})
	}
}

func TestFirstLineCoverage(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty string", input: "", want: ""},
		{name: "whitespace and newlines only", input: " \t\n  \n", want: ""},
		{name: "leading blank lines skipped", input: "\n  \n  hello world  \nsecond line", want: "hello world"},
		{name: "single line trimmed", input: "  v1.2.3 ", want: "v1.2.3"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstLine(tc.input); got != tc.want {
				t.Errorf("firstLine(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestFirstVersionTokenCoverage(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{name: "empty line", line: "", want: ""},
		{name: "version first format", line: "2.1.275 (Claude Code)", want: "2.1.275"},
		{name: "name then version format", line: "grok 1.0.34 (5e9a58528b76)", want: "1.0.34"},
		{name: "codex-cli format", line: "codex-cli 0.154.0", want: "0.154.0"},
		{name: "leading v prefix stripped", line: "opencode v2.4.4", want: "2.4.4"},
		{name: "no valid version falls back to first field", line: "unknown-tool dev-build", want: "unknown-tool"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstVersionToken(tc.line); got != tc.want {
				t.Errorf("firstVersionToken(%q) = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

func TestProbeVersionCoverage(t *testing.T) {
	cases := []struct {
		name   string
		driver string
		output string
		want   string
	}{
		{
			name:   "ollama warning line takes client version over daemon version",
			driver: DriverOllama,
			output: "ollama version is 0.6.1\nWarning: client version is 0.6.5\n",
			want:   "0.6.5",
		},
		{
			name:   "ollama plain version without warning",
			driver: DriverOllama,
			output: "ollama version is 0.6.5\n",
			want:   "0.6.5",
		},
		{
			name:   "standard driver reads first version token",
			driver: DriverCodex,
			output: "codex-cli 0.154.0\n",
			want:   "0.154.0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := probeVersion(tc.driver, tc.output); got != tc.want {
				t.Errorf("probeVersion(%q, %q) = %q, want %q", tc.driver, tc.output, got, tc.want)
			}
		})
	}
}

func TestWithChildCommandAndNewProbeCmdCoverage(t *testing.T) {
	t.Run("nil builders return original context unchanged", func(t *testing.T) {
		base := context.Background()
		if got := withChildCommand(base, nil); got != base {
			t.Error("withChildCommand(base, nil) did not return base")
		}
		if got := withTrackedChildCommand(base, nil); got != base {
			t.Error("withTrackedChildCommand(base, nil) did not return base")
		}
	})

	t.Run("default unconfined builder wires Env Dir Stdout Stderr Stdin", func(t *testing.T) {
		var out cappedBuffer
		spec := probeSpec{
			Exe:  "/bin/true",
			Args: []string{"--version"},
			Env:  []string{"HOME=/tmp"},
			Dir:  "/tmp",
		}
		cmd, release, err := newProbeCmd(context.Background(), spec, &out)
		if err != nil {
			t.Fatalf("newProbeCmd() error = %v", err)
		}
		if release == nil {
			t.Fatal("expected non-nil release func")
		}
		release()
		if !reflect.DeepEqual(cmd.Env, spec.Env) || cmd.Dir != spec.Dir {
			t.Errorf("cmd Env/Dir = (%v, %q), want (%v, %q)", cmd.Env, cmd.Dir, spec.Env, spec.Dir)
		}
		if cmd.Stdout != &out || cmd.Stderr != &out || cmd.Stdin != nil {
			t.Error("cmd stdio wiring mismatch")
		}
	})

	t.Run("withChildCommand builder is invoked and error stops without fallback", func(t *testing.T) {
		boom := errors.New("confine failed")
		var gotRW, gotRO []string
		ctx := withChildCommand(context.Background(), func(_ context.Context, rw, ro []string, _ string, _ ...string) (*exec.Cmd, error) {
			gotRW, gotRO = rw, ro
			return nil, boom
		})
		var out cappedBuffer
		_, _, err := newProbeCmd(ctx, probeSpec{Exe: "/bin/true", Write: []string{"/w"}, Read: []string{"/r"}}, &out)
		if !errors.Is(err, boom) {
			t.Fatalf("newProbeCmd() error = %v, want %v", err, boom)
		}
		if !reflect.DeepEqual(gotRW, []string{"/w"}) || !reflect.DeepEqual(gotRO, []string{"/r"}) {
			t.Errorf("builder received rw=%v ro=%v, want [/w] [/r]", gotRW, gotRO)
		}
	})

	t.Run("withTrackedChildCommand nil release normalized to non-nil", func(t *testing.T) {
		ctx := withTrackedChildCommand(context.Background(), func(ctx context.Context, _, _ []string, program string, args ...string) (*exec.Cmd, func(), error) {
			return exec.CommandContext(ctx, program, args...), nil, nil
		})
		var out cappedBuffer
		cmd, release, err := newProbeCmd(ctx, probeSpec{Exe: "/bin/true"}, &out)
		if err != nil {
			t.Fatalf("newProbeCmd() error = %v", err)
		}
		if cmd == nil || release == nil {
			t.Fatal("expected non-nil cmd and release")
		}
		release()
	})
}
