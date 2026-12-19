// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package plugjail

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultConfinementP23(t *testing.T) {
	t.Parallel()

	c := Default("connector-slack")
	if c.Name != "connector-slack" {
		t.Fatalf("Name = %q, want connector-slack", c.Name)
	}
	if c.UID != defaultPluginUID || c.GID != defaultPluginGID {
		t.Fatalf("UID/GID = %d/%d, want %d/%d", c.UID, c.GID, defaultPluginUID, defaultPluginGID)
	}
	if c.MemoryBytes != defaultMemoryBytes {
		t.Fatalf("MemoryBytes = %d, want %d", c.MemoryBytes, defaultMemoryBytes)
	}
	if c.PidsMax != defaultPidsMax {
		t.Fatalf("PidsMax = %d, want %d", c.PidsMax, defaultPidsMax)
	}
	if c.CPUMaxPercent != defaultCPUMaxPercent {
		t.Fatalf("CPUMaxPercent = %d, want %d", c.CPUMaxPercent, defaultCPUMaxPercent)
	}
	if !c.Seccomp || !c.Landlock {
		t.Fatalf("Seccomp=%v Landlock=%v, want both true", c.Seccomp, c.Landlock)
	}
	if c.HealthTimeout != defaultHealthTimeout {
		t.Fatalf("HealthTimeout = %v, want %v", c.HealthTimeout, defaultHealthTimeout)
	}

	var zero Confinement
	if zero.UID != 0 || zero.MemoryBytes != 0 || zero.Seccomp || zero.Landlock {
		t.Fatalf("zero Confinement should leave controls unset: %+v", zero)
	}
}

func TestResolveLevelP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		att  Attestation
		want Level
	}{
		{
			name: "zero attestation is minimal",
			att:  Attestation{},
			want: LevelMinimal,
		},
		{
			name: "env scoped and caps/no_new_privs without os isolation is minimal",
			att:  Attestation{EnvScoped: true, CapsDropped: true, NoNewPrivs: true},
			want: LevelMinimal,
		},
		{
			name: "dedicated uid alone is partial",
			att:  Attestation{DedicatedUID: true},
			want: LevelPartial,
		},
		{
			name: "cgroup alone is partial",
			att:  Attestation{Cgroup: true},
			want: LevelPartial,
		},
		{
			name: "seccomp alone is partial",
			att:  Attestation{Seccomp: true},
			want: LevelPartial,
		},
		{
			name: "landlock alone is partial",
			att:  Attestation{Landlock: true},
			want: LevelPartial,
		},
		{
			name: "missing seccomp prevents strong",
			att: Attestation{
				DedicatedUID: true,
				CapsDropped:  true,
				NoNewPrivs:   true,
				Cgroup:       true,
				Landlock:     true,
			},
			want: LevelPartial,
		},
		{
			name: "missing caps_dropped prevents strong",
			att: Attestation{
				DedicatedUID: true,
				NoNewPrivs:   true,
				Cgroup:       true,
				Seccomp:      true,
				Landlock:     true,
			},
			want: LevelPartial,
		},
		{
			name: "all six controls yield strong",
			att: Attestation{
				DedicatedUID: true,
				CapsDropped:  true,
				NoNewPrivs:   true,
				Cgroup:       true,
				Seccomp:      true,
				Landlock:     true,
			},
			want: LevelStrong,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := resolveLevel(tc.att); got != tc.want {
				t.Fatalf("resolveLevel(%+v) = %q, want %q", tc.att, got, tc.want)
			}
		})
	}
}

func TestScopedEnvAndBaselineP23(t *testing.T) {
	t.Run("empty PATH falls back to hermetic default", func(t *testing.T) {
		t.Setenv("PATH", "   ")
		env := baselineEnv()
		if !slices.Equal(env, []string{"PATH=/usr/local/bin:/usr/bin:/bin"}) {
			t.Fatalf("baselineEnv() = %v, want default PATH", env)
		}
	})

	t.Run("custom PATH preserved and extras filtered", func(t *testing.T) {
		t.Setenv("PATH", "/custom/bin")
		env := ScopedEnv("", "   ", "MALFORMED", "KEY=", "FOO=bar=baz", "LANG=C.UTF-8")
		want := []string{"PATH=/custom/bin", "KEY=", "FOO=bar=baz", "LANG=C.UTF-8"}
		if !slices.Equal(env, want) {
			t.Fatalf("ScopedEnv() = %v, want %v", env, want)
		}
	})
}

func TestConfirmLaunchUnwrappedP23(t *testing.T) {
	t.Parallel()

	cmd := exec.Command("/bin/true")
	in := Attestation{
		Plugin:    "sample-plugin",
		Platform:  "linux",
		EnvScoped: true,
		Level:     LevelMinimal,
	}
	got := ConfirmLaunch(cmd, in)
	if got.Landlock || got.NoNewPrivs {
		t.Fatalf("unwrapped command must not claim Landlock/NoNewPrivs: %+v", got)
	}
	if got.Level != LevelMinimal {
		t.Fatalf("Level = %q, want %q", got.Level, LevelMinimal)
	}

	inWithCgroup := in
	inWithCgroup.Cgroup = true
	gotPartial := ConfirmLaunch(cmd, inWithCgroup)
	if gotPartial.Level != LevelPartial {
		t.Fatalf("Level = %q, want %q", gotPartial.Level, LevelPartial)
	}
}

func TestNoopCleanupAndAttestationJSONP23(t *testing.T) {
	t.Parallel()

	noopCleanup()
	noopCleanup()

	reasons := []KillReason{KillNone, KillTimeout, KillOOM, KillResource, KillShutdown, KillAdmission}
	seen := make(map[KillReason]bool, len(reasons))
	for _, r := range reasons {
		if seen[r] {
			t.Fatalf("duplicate KillReason %q", r)
		}
		seen[r] = true
	}

	att := Attestation{
		Plugin:    "p23-plugin",
		Platform:  "linux",
		Level:     LevelMinimal,
		EnvScoped: true,
		At:        time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
	}
	raw, err := json.Marshal(att)
	if err != nil {
		t.Fatalf("marshal attestation: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, `"uid"`) || strings.Contains(text, `"degraded"`) {
		t.Fatalf("expected omitempty on zero uid/degraded, got %s", text)
	}
	var decoded Attestation
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal attestation: %v", err)
	}
	if decoded.Plugin != att.Plugin || decoded.Level != att.Level || !decoded.At.Equal(att.At) {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", decoded, att)
	}
}
