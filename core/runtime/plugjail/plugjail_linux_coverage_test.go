// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package plugjail

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDefaultConfinementProfile(t *testing.T) {
	c := Default("connector-alpha")
	if c.Name != "connector-alpha" {
		t.Errorf("Name = %q, want connector-alpha", c.Name)
	}
	if c.UID != defaultPluginUID || c.GID != defaultPluginGID {
		t.Errorf("UID/GID = %d/%d, want %d/%d", c.UID, c.GID, defaultPluginUID, defaultPluginGID)
	}
	if c.MemoryBytes != defaultMemoryBytes || c.PidsMax != defaultPidsMax || c.CPUMaxPercent != defaultCPUMaxPercent {
		t.Errorf("ceilings = (%d, %d, %d), want (%d, %d, %d)",
			c.MemoryBytes, c.PidsMax, c.CPUMaxPercent,
			defaultMemoryBytes, defaultPidsMax, defaultCPUMaxPercent)
	}
	if !c.Seccomp || !c.Landlock || c.HealthTimeout != defaultHealthTimeout {
		t.Errorf("flags/timeout = (%v, %v, %v), want (true, true, %v)",
			c.Seccomp, c.Landlock, c.HealthTimeout, defaultHealthTimeout)
	}
}

func TestBaselineEnvFallbackWhenPathEmpty(t *testing.T) {
	t.Setenv("PATH", "   ")
	env := ScopedEnv("FOO=bar", "  ", "INVALID_NO_EQUALS", "BAZ=qux")
	if len(env) != 3 {
		t.Fatalf("ScopedEnv len = %d (%v), want 3", len(env), env)
	}
	if env[0] != "PATH=/usr/local/bin:/usr/bin:/bin" {
		t.Errorf("fallback PATH = %q, want default hermetic PATH", env[0])
	}
	if env[1] != "FOO=bar" || env[2] != "BAZ=qux" {
		t.Errorf("extras = %v, want [FOO=bar BAZ=qux]", env[1:])
	}
}

func TestConfirmLaunchUnwrappedKeepsControlsFalse(t *testing.T) {
	cmd := exec.Command("/bin/true")
	att := Attestation{Plugin: "test-plugin", EnvScoped: true}
	got := ConfirmLaunch(cmd, att)
	if got.Landlock || got.NoNewPrivs {
		t.Errorf("unwrapped ConfirmLaunch set Landlock=%v NoNewPrivs=%v, want false/false", got.Landlock, got.NoNewPrivs)
	}
	if got.Level != LevelMinimal {
		t.Errorf("Level = %q, want %q", got.Level, LevelMinimal)
	}
}

func TestSanitizeCgroupNameCases(t *testing.T) {
	longName := strings.Repeat("a", 80)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty defaults to plugin", in: "", want: "plugin"},
		{name: "whitespace defaults to plugin", in: "   \t ", want: "plugin"},
		{name: "safe chars preserved", in: "my-Plugin_01", want: "my-Plugin_01"},
		{name: "unsafe chars replaced", in: "../evil/name:with spaces!", want: "___evil_name_with_spaces_"},
		{name: "truncated to 64 chars", in: longName, want: strings.Repeat("a", 64)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeCgroupName(tc.in); got != tc.want {
				t.Errorf("sanitizeCgroupName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestReadTrimmedAndReadCgroupPids(t *testing.T) {
	dir := t.TempDir()

	if got := readTrimmed(dir, "missing"); got != "" {
		t.Errorf("readTrimmed missing = %q, want empty", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "memory.max"), []byte("  1048576 \n"), 0o600); err != nil {
		t.Fatalf("write memory.max: %v", err)
	}
	if got := readTrimmed(dir, "memory.max"); got != "1048576" {
		t.Errorf("readTrimmed = %q, want 1048576", got)
	}

	if got := readCgroupPids(dir); got != nil {
		t.Errorf("readCgroupPids missing = %v, want nil", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte("101\n0\n-5\nnotapid\n202\n"), 0o600); err != nil {
		t.Fatalf("write cgroup.procs: %v", err)
	}
	pids := readCgroupPids(dir)
	if len(pids) != 2 || pids[0] != 101 || pids[1] != 202 {
		t.Errorf("readCgroupPids = %v, want [101 202]", pids)
	}
}

func TestCloseSpawnFDNilAndDisabledSafe(t *testing.T) {
	CloseSpawnFD(nil)
	CloseSpawnFD(&exec.Cmd{})
	CloseSpawnFD(&exec.Cmd{SysProcAttr: &syscall.SysProcAttr{UseCgroupFD: false, CgroupFD: -1}})
}

func TestCgroupCleanupIdempotentOnTempDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "leaf")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cleanup := cgroupCleanup(dir)
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("dir still exists after cleanup: %v", err)
	}
	// Second call must be a safe no-op.
	cleanup()
}

func TestCanonicalPathAndExecutableRuntime(t *testing.T) {
	dir := t.TempDir()

	t.Run("canonicalPath resolves symlinks and cleans missing paths", func(t *testing.T) {
		target := filepath.Join(dir, "real-bin")
		if err := os.WriteFile(target, []byte("plain"), 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		link := filepath.Join(dir, "link-bin")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		resolvedTarget, err := filepath.EvalSymlinks(target)
		if err != nil {
			t.Fatalf("EvalSymlinks: %v", err)
		}
		if got := canonicalPath(link); got != resolvedTarget {
			t.Errorf("canonicalPath(link) = %q, want %q", got, resolvedTarget)
		}
		missing := filepath.Join(dir, "sub", "..", "does-not-exist")
		if got := canonicalPath(missing); got != filepath.Clean(missing) {
			t.Errorf("canonicalPath(missing) = %q, want %q", got, filepath.Clean(missing))
		}
	})

	t.Run("executableRuntime handles missing, plain, malformed ELF, and shebang", func(t *testing.T) {
		interp, dyn, err := executableRuntime(filepath.Join(dir, "nonexistent"))
		if err != nil || interp != "" || dyn {
			t.Errorf("missing = (%q, %v, %v), want (\"\", false, nil)", interp, dyn, err)
		}

		plainFile := filepath.Join(dir, "plain")
		if err := os.WriteFile(plainFile, []byte("not an executable"), 0o600); err != nil {
			t.Fatalf("write plain: %v", err)
		}
		interp, dyn, err = executableRuntime(plainFile)
		if err != nil || interp != "" || dyn {
			t.Errorf("plain = (%q, %v, %v), want (\"\", false, nil)", interp, dyn, err)
		}

		badELF := filepath.Join(dir, "bad.elf")
		if err := os.WriteFile(badELF, []byte("\x7fELFtruncated"), 0o600); err != nil {
			t.Fatalf("write badELF: %v", err)
		}
		interp, dyn, err = executableRuntime(badELF)
		if err != nil || interp != "" || dyn {
			t.Errorf("badELF = (%q, %v, %v), want (\"\", false, nil)", interp, dyn, err)
		}

		emptyShebang := filepath.Join(dir, "empty.sh")
		if err := os.WriteFile(emptyShebang, []byte("#!   \n"), 0o600); err != nil {
			t.Fatalf("write emptyShebang: %v", err)
		}
		interp, dyn, err = executableRuntime(emptyShebang)
		if err != nil || interp != "" || dyn {
			t.Errorf("emptyShebang = (%q, %v, %v), want (\"\", false, nil)", interp, dyn, err)
		}

		scriptFile := filepath.Join(dir, "run.sh")
		if err := os.WriteFile(scriptFile, []byte("#!/nonexistent/interp --flag\necho hi\n"), 0o600); err != nil {
			t.Fatalf("write script: %v", err)
		}
		interp, dyn, err = executableRuntime(scriptFile)
		if err != nil || interp != "/nonexistent/interp" || dyn {
			t.Errorf("script = (%q, %v, %v), want (\"/nonexistent/interp\", false, nil)", interp, dyn, err)
		}
	})
}

func TestPluginPolicyIncludesScratchAndReadableRoots(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "plugin-bin")
	if err := os.WriteFile(prog, []byte("plain"), 0o700); err != nil {
		t.Fatalf("write prog: %v", err)
	}
	scratch := filepath.Join(dir, "scratch")
	extra := filepath.Join(dir, "extra-ro")

	p, err := pluginPolicy(prog, []string{extra}, scratch)
	if err != nil {
		t.Fatalf("pluginPolicy: %v", err)
	}
	if len(p.ReadWrite) != 1 || p.ReadWrite[0] != scratch {
		t.Errorf("ReadWrite = %v, want [%s]", p.ReadWrite, scratch)
	}
	hasExtra, hasResolv := false, false
	for _, ro := range p.ReadOnly {
		if ro == extra {
			hasExtra = true
		}
		if ro == "/etc/resolv.conf" {
			hasResolv = true
		}
	}
	if !hasExtra || !hasResolv {
		t.Errorf("ReadOnly missing expected grants: hasExtra=%v hasResolv=%v (%v)", hasExtra, hasResolv, p.ReadOnly)
	}
}

func TestUIDAllocatorBaseFallbackAndMinUID(t *testing.T) {
	alloc := &uidAllocator{live: map[int]bool{}}
	uid, ok := alloc.acquire(0)
	if !ok || uid != defaultPluginUID {
		t.Fatalf("acquire(0) = (%d, %v), want (%d, true)", uid, ok, defaultPluginUID)
	}
	alloc.release(uid)
	uidAgain, ok := alloc.acquire(0)
	if !ok || uidAgain != defaultPluginUID {
		t.Fatalf("re-acquire after release = (%d, %v), want (%d, true)", uidAgain, ok, defaultPluginUID)
	}

	lowAlloc := &uidAllocator{live: map[int]bool{}}
	lowUID, ok := lowAlloc.acquire(500)
	if !ok || lowUID < minPluginUID {
		t.Fatalf("acquire(500) = (%d, %v), want >= %d", lowUID, ok, minPluginUID)
	}
}
