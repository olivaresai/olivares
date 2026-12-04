// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/skillset"
)

// toolStartScript stands for a tool's start-up in its session: each sealed path of its HOME (its
// skills, OpenCode's .opencode) gets a new file, as OpenCode writes HOME/.opencode/.gitignore. Where
// that is refused by Landlock (Permission denied) the tool goes on; a read-only file system makes it
// exit 1, as OpenCode 1.19.6 does ("Unknown: FileSystem.writeFile"). Then a sealed file must not
// truncate, and the tool's own state (HOME/.cache, HOME/.local) must be writable.
const toolStartScript = `
for d in "$@"; do
  out=$( (: > "$d/.olivares-start-probe") 2>&1 ); rc=$?
  case "$out" in *"Read-only file system"*) echo "EROFS making a file in $d: $out"; exit 1;; esac
  [ "$rc" -eq 0 ] && echo "MADE a file in sealed $d"
done
f=$(find "$1" -type f | head -n 1)
[ -n "$f" ] || { echo "NO FILE in $1"; exit 1; }
truncate -s 0 "$f" 2>/dev/null && echo "TRUNCATED $f"
echo state > "$HOME/.cache/tool-state" || echo "STATE NOT WRITABLE"
echo state > "$HOME/.local/tool-state" || echo "STATE NOT WRITABLE"
echo started
`

// On Debian 12 (Linux 6.1, Landlock ABI 2) a session's sealed paths were bound read-only
// whole, so OpenCode's start-up write in HOME/.opencode met EROFS instead of Landlock's EACCES and it
// exited: every OpenCode session answered 502, while Claude Code started. Below ABI 3 the binds must
// add only what ABI 3's truncation right adds. Each tool with a native skills folder starts a session
// on a capped ABI 2 (CI's test builds carry -tags olivares_testabi), with its real skills layout.
func TestEachToolStartsItsSessionWhereLandlockCannotBlockTruncation(t *testing.T) {
	confine.RequireLandlock(t, 1)
	t.Setenv("OLIVARES_TEST_LANDLOCK_ABI", "2")
	if confine.Probe().ABI >= 3 && os.Getenv(confine.RequireConfinementEnv) == "1" {
		t.Fatalf("%s=1 needs the bind path of Landlock ABI 2, and this test binary was built without -tags olivares_testabi to cap the kernel's ABI", confine.RequireConfinementEnv)
	}
	requireSessionMounts(t)
	tools := 0
	for _, facts := range driverfacts.All() {
		if !facts.Session || facts.SkillsDir == "" {
			continue
		}
		tools++
		t.Run(facts.Key, func(t *testing.T) { toolStartsOnABI2(t, facts) })
	}
	if tools < 5 {
		t.Fatalf("only %d tools with a native skills folder: the table no longer lists them", tools)
	}
}

func toolStartsOnABI2(t *testing.T, facts driverfacts.Facts) {
	runner := &fakeRunner{initSID: "tool-start-" + facts.Key}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithConfinement([]string{t.TempDir()}, true))
	run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	if err := mutateRunForWorkTest(m, tenant, run.RunRef, func(r model.Record) { r[colRunProfileDriver] = facts.Key }); err != nil {
		t.Fatal(err)
	}
	files := []skillset.DeliveryFile{{Path: "review/SKILL.md", Bytes: []byte("---\nname: review\ndescription: Reviews code\n---\nReview it.\n"), Mode: 0o444}}
	if err := m.UseSessionSkills(sessionSkillsFixture{selection: skillset.Selection{Digest: "fixture", Members: []skillset.SelectedMember{{Name: "review"}}}, files: files}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	folder, data := t.TempDir(), t.TempDir()
	spec := LaunchSpec{Dir: folder, Isolation: IsolationNative, Confinement: layoutPolicy(t, folder, data, PresetAsk), Env: []EnvVar{{Name: envUserHome, Value: t.TempDir()}}}
	params := CreateRunParams{Actor: "user:u1", ActorKind: model.ActorUser}
	if facts.ConfigHomeEnv != "" {
		config := t.TempDir()
		spec.Env = append(spec.Env, EnvVar{Name: facts.ConfigHomeEnv, Value: config})
		params.ProviderHome = &ProviderHomeSnapshot{Driver: facts.Key, ConfigHome: config}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := m.prepareSessionSkills(t.Context(), ctx, tenant, run.RunRef, params, &spec); err != nil {
		t.Fatalf("deliver the skills: %v", err)
	}
	if len(spec.Confinement.Sealed) == 0 {
		t.Fatal("the skills sealed nothing: the test checks nothing")
	}
	spec.Program = "/bin/sh"
	spec.Args = append([]string{"-c", toolStartScript, "sh"}, spec.Confinement.Sealed...)
	spec.WaitDelay = time.Second
	proc, err := NewProcRunner().Launch(t.Context(), spec)
	if err != nil {
		t.Fatalf("%s's session (Landlock ABI %d) was not started: %v", facts.Name, confine.Probe().ABI, err)
	}
	var out strings.Builder
	for frame := range proc.Output() {
		out.Write(frame.Data)
		out.WriteByte('\n')
	}
	code, err := proc.Wait()
	got := out.String()
	if code != 0 || err != nil || !strings.Contains(got, "started") {
		t.Fatalf("%s's start-up in its session: exit=%d err=%v\n%s", facts.Name, code, err, got)
	}
	for _, bad := range []string{"MADE a file", "TRUNCATED", "STATE NOT WRITABLE"} {
		if strings.Contains(got, bad) {
			t.Fatalf("%s's session: %s\n%s", facts.Name, bad, got)
		}
	}
	// On a lab host the real OpenCode can stand for the script: OLIVARES_TEST_REAL_OPENCODE names
	// its binary, which is started as a session starts it and must still run after its start-up.
	if real := os.Getenv("OLIVARES_TEST_REAL_OPENCODE"); real != "" && facts.Key == providerDriverOpenCode {
		spec.Program, spec.Args = real, []string{"acp", "--hostname", "127.0.0.1", "--print-logs", "--log-level", "ERROR"}
		// As a session gives it: its configuration and state in the profile's own home, which the
		// session may write, with the environment a session gives OpenCode.
		profile := t.TempDir()
		spec.Confinement.ReadWrite = append(spec.Confinement.ReadWrite, profile)
		for _, e := range []EnvVar{
			{Name: "OPENCODE_CONFIG_DIR", Value: profile + "/.config/opencode"},
			{Name: "XDG_CONFIG_HOME", Value: profile + "/.config"},
			{Name: "XDG_DATA_HOME", Value: profile + "/.local/share"},
			{Name: "XDG_STATE_HOME", Value: profile + "/.local/state"},
			{Name: "XDG_CACHE_HOME", Value: profile + "/.cache"},
			{Name: "OPENCODE_DISABLE_AUTOUPDATE", Value: "1"},
			{Name: "OPENCODE_DISABLE_EXTERNAL_SKILLS", Value: "1"},
			{Name: "OPENCODE_DISABLE_MODELS_FETCH", Value: "1"},
			{Name: "OPENCODE_DISABLE_LSP_DOWNLOAD", Value: "1"},
			{Name: "OPENCODE_DISABLE_SHARE", Value: "1"},
		} {
			spec.Env = slices.DeleteFunc(spec.Env, func(v EnvVar) bool { return v.Name == e.Name })
			spec.Env = append(spec.Env, e)
		}
		ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
		defer stop()
		proc, err := NewProcRunner().Launch(ctx, spec)
		if err != nil {
			t.Fatalf("the real OpenCode's session was not started: %v", err)
		}
		var out strings.Builder
		done := make(chan struct{})
		go func() {
			for frame := range proc.Output() {
				out.Write(frame.Data)
				out.WriteByte('\n')
			}
			close(done)
		}()
		select {
		case <-done:
			code, err := proc.Wait()
			t.Fatalf("the real OpenCode ended at start-up: exit=%d err=%v\n%s", code, err, out.String())
		case <-time.After(15 * time.Second):
			t.Logf("the real OpenCode (%s) runs 15 s after its start in its session", real)
		}
	}
}
