// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// withSessionMounts makes the engine's check answer check, and the host's final refusal refused.
func withSessionMounts(t *testing.T, check, refused error) {
	t.Helper()
	savedCheck, savedAnswer, savedLast, savedDeployment := checkRestReadOnly, restReadOnlyAnswer, lastSessionMounts.Load(), deploymentOfEngine
	t.Cleanup(func() {
		checkRestReadOnly, restReadOnlyAnswer, deploymentOfEngine = savedCheck, savedAnswer, savedDeployment
		lastSessionMounts.Store(savedLast)
	})
	checkRestReadOnly = func(string) error { return check }
	restReadOnlyAnswer = func() (bool, error) { return check == nil && refused == nil, refused }
	deploymentOfEngine = func() string { return DeploymentContainer }
}

// What the engine finds about a session's read-only mounts when it starts reaches the record doctor
// reads, with the cause and, inside a container, the image's profile and every way to select it.
func TestTheEnginesCheckOfTheReadOnlyMountsIsRecorded(t *testing.T) {
	requireLandlockOrSkip(t)
	savedView, savedDir, savedRecord := processViewUnavailable, processViewCheckDir.Load(), lastProcessViewCheck.Load()
	t.Cleanup(func() {
		processViewUnavailable = savedView
		processViewCheckDir.Store(savedDir)
		lastProcessViewCheck.Store(savedRecord)
	})
	processViewUnavailable = func() error { return nil }
	denied := errors.New("make the mount namespace private: permission denied")
	full := errors.New("fork/exec: no space left on device")
	for _, c := range []struct {
		name           string
		check, refused error
		state          string
	}{
		{"given", nil, nil, SessionMountsGiven},
		{"the mount call is refused", denied, denied, SessionMountsRefused},
		{"any other failure", full, nil, SessionMountsUnanswered},
	} {
		t.Run(c.name, func(t *testing.T) {
			withSessionMounts(t, c.check, c.refused)
			dir := t.TempDir()
			got := CheckSessionMounts(dir)
			CheckProcessView(dir)
			raw, err := os.ReadFile(filepath.Join(dir, ProcessViewCheckFile))
			if err != nil {
				t.Fatal(err)
			}
			record, err := ReadProcessViewCheck(raw)
			if err != nil || record.SessionMounts == nil || *record.SessionMounts != got || got.State != c.state {
				t.Fatalf("the check = %+v, recorded %+v (%v), want state %s in both", got, record.SessionMounts, err, c.state)
			}
			if c.check == nil {
				if got.Cause != "" || got.Remedy != "" {
					t.Fatalf("given = %+v, want nothing more said", got)
				}
				return
			}
			if got.Cause != c.check.Error() || got.Remedy == "" {
				t.Fatalf("the check = %+v, want the cause and a remedy", got)
			}
			if c.refused == nil {
				// The limit of namespaces is the host's, not the container's profile or the unit.
				if !strings.Contains(got.Remedy, "user.max_user_namespaces") || strings.Contains(got.Remedy, "seccomp") {
					t.Errorf("the remedy for a host with no namespace left = %q, want its limits", got.Remedy)
				}
				// A host whose limit is higher than the example must not be told to lower it.
				if !strings.Contains(got.Remedy, "to more than it reads now (for one that is 0: ") {
					t.Errorf("the remedy = %q, want the example value only for a limit of 0", got.Remedy)
				}
				return
			}
			for _, way := range []string{"/usr/share/olivares/olivares-sessions.conf", "apparmor_parser -r", "--security-opt apparmor=olivares-sessions", "OLIVARES_APPARMOR_PROFILE=olivares-sessions", "appArmorProfile"} {
				if !strings.Contains(got.Remedy, way) {
					t.Errorf("the remedy in a container does not name %s: %s", way, got.Remedy)
				}
			}
			if strings.Contains(got.Remedy, "package") {
				t.Errorf("the remedy in a container names a package's profile, which it does not have: %s", got.Remedy)
			}
		})
	}
}

// A launch that got the answer after the start is what the posture reports.
func TestTheReadOnlyMountsAnsweredAfterTheStart(t *testing.T) {
	requireLandlockOrSkip(t)
	withSessionMounts(t, errors.New("fork/exec: resource temporarily unavailable"), nil)
	CheckSessionMounts(t.TempDir())
	if got, ok := SessionMounts(); !ok || got.State != SessionMountsUnanswered {
		t.Fatalf("SessionMounts = %+v, %v, want unanswered", got, ok)
	}
	restReadOnlyAnswer = func() (bool, error) { return false, errors.New("bind /data: operation not permitted") }
	if got, ok := SessionMounts(); !ok || got.State != SessionMountsRefused || !strings.Contains(got.Cause, "bind /data") {
		t.Fatalf("SessionMounts = %+v, %v, want the refusal a launch met", got, ok)
	}
}

// A launch that gets the mounts after a start that could not try them is recorded, so doctor and the
// posture stop saying that no session starts.
func TestALaunchThatGetsTheReadOnlyMountsIsRecorded(t *testing.T) {
	requireLandlockOrSkip(t)
	savedView, savedDir, savedRecord := processViewUnavailable, processViewCheckDir.Load(), lastProcessViewCheck.Load()
	t.Cleanup(func() {
		processViewUnavailable = savedView
		processViewCheckDir.Store(savedDir)
		lastProcessViewCheck.Store(savedRecord)
	})
	processViewUnavailable = func() error { return nil }
	dir, folder := t.TempDir(), t.TempDir()
	recorded := func() string {
		raw, err := os.ReadFile(filepath.Join(dir, ProcessViewCheckFile))
		if err != nil {
			t.Fatal(err)
		}
		record, err := ReadProcessViewCheck(raw)
		if err != nil || record.SessionMounts == nil {
			t.Fatalf("the record = %s (%v)", raw, err)
		}
		return record.SessionMounts.State
	}
	for _, launcher := range []struct {
		name   string
		launch func() (func(), error)
	}{
		{"a tool's own command", func() (func(), error) {
			_, _, release, err := ConfinedToolCommand(t.Context(), ServerToolChild, "a version check", dir, confine.Policy{ReadWrite: []string{folder}}, "true")
			return release, err
		}},
		{"a session", func() (func(), error) {
			spec := LaunchSpec{Program: "/bin/true", Dir: folder, Confinement: &confine.Policy{ReadWrite: []string{folder}}}
			_, _, _, release, err := (&procRunner{}).command(t.Context(), &spec)
			return release, err
		}},
	} {
		t.Run(launcher.name, func(t *testing.T) {
			withSessionMounts(t, errors.New("fork/exec: no space left on device"), nil)
			CheckSessionMounts(dir)
			CheckProcessView(dir)
			launch := func() {
				release, err := launcher.launch()
				if err != nil {
					t.Fatal(err)
				}
				release()
			}
			launch()
			if got := recorded(); got != SessionMountsUnanswered {
				t.Fatalf("before the host answered the record says %q", got)
			}
			restReadOnlyAnswer = func() (bool, error) { return true, nil }
			launch()
			if got := recorded(); got != SessionMountsGiven {
				t.Errorf("after a launch got the mounts the record says %q, want %q", got, SessionMountsGiven)
			}
			if got, ok := SessionMounts(); !ok || got != (SessionMountsCheck{State: SessionMountsGiven}) {
				t.Errorf("SessionMounts = %+v, %v, want them given and nothing more said", got, ok)
			}
		})
	}
}

// A server that requires full confinement starts nothing on a host that refuses the mounts. One that
// does not goes on with one person, and starts nothing with two.
func TestRequiredConfinementRefusesAHostWithoutTheReadOnlyMounts(t *testing.T) {
	requireLandlockOrSkip(t)
	withSessionMounts(t, nil, errors.New("make the mount namespace private: permission denied"))
	serverOfPeople(t, nil, 1)
	folder := t.TempDir()
	launch := func() error {
		ran := filepath.Join(folder, "ran")
		_ = os.Remove(ran)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
			Program: "/bin/sh", Args: []string{"-c", "echo ran > " + ran}, Dir: folder, WaitDelay: time.Second,
			Confinement: &confine.Policy{ReadWrite: []string{folder}},
		})
		if err != nil {
			if _, statErr := os.Stat(ran); statErr == nil {
				t.Error("the refused program ran")
			}
			return err
		}
		for range proc.Output() {
		}
		_, _ = proc.Wait()
		return nil
	}
	t.Setenv(SessionConfinementEnv, "required")
	var refusal *runErr
	if err := launch(); !errors.As(err, &refusal) || refusal.status != http.StatusBadGateway ||
		!strings.Contains(err.Error(), SessionConfinementEnv+"=required") || !strings.Contains(err.Error(), "permission denied") ||
		!strings.Contains(err.Error(), "--security-opt apparmor=olivares-sessions") {
		t.Fatalf("required confinement = %v, want a refusal naming the setting, the cause and what allows it", err)
	}
	t.Setenv(SessionConfinementEnv, "")
	if err := launch(); err != nil {
		t.Fatalf("without the requirement: %v, want the session started", err)
	}
	serverOfPeople(t, nil, 2)
	if err := launch(); !errors.As(err, &refusal) || refusal.status != http.StatusBadGateway ||
		!strings.Contains(err.Error(), "more than one person") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("a server of two people = %v, want a refusal naming the people and the cause", err)
	}
}

// A tool's own command is refused as a session is where the host refuses the read-only mounts and the
// server has two people. One person's runs, and so does an administrator's on the host.
func TestAToolCommandOfSeveralPeopleNeedsTheReadOnlyMounts(t *testing.T) {
	requireLandlockOrSkip(t)
	withSessionMounts(t, nil, errors.New("make the mount namespace private: permission denied"))
	dir, folder := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		name    string
		owner   ToolChildOwner
		people  int
		refused bool
	}{
		{"one person", ServerToolChild, 1, false},
		{"two people", ServerToolChild, 2, true},
		{"an administrator on the host", HostAdministratorToolChild, 2, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			serverOfPeople(t, nil, c.people)
			// The answer a caller outside this package gets, which confines its child itself.
			if why := SeveralPeopleNeedReadOnlyMounts(t.Context()); (why != "") != (c.people > 1) {
				t.Errorf("why a child is not started for %d people = %q", c.people, why)
			}
			_, _, release, err := ConfinedToolCommand(t.Context(), c.owner, "a version check", dir, confine.Policy{ReadWrite: []string{folder}}, "true")
			if release != nil {
				release()
			}
			if errors.Is(err, ErrToolChildNotWalled) != c.refused || (err != nil) != c.refused {
				t.Fatalf("the command = %v, want refused: %v", err, c.refused)
			}
			if c.refused && (!strings.Contains(err.Error(), "a version check") || !strings.Contains(err.Error(), "permission denied")) {
				t.Errorf("the refusal %q does not name the command and the cause", err)
			}
		})
	}
}

// A command an administrator runs on the host is not the engine: it checks the read-only mounts on
// the engine's data directory itself, so where the host refuses them it runs as a session does. A
// child of the engine relies on the check of the engine's start.
func TestAnAdministratorsToolCommandChecksTheHostItself(t *testing.T) {
	requireLandlockOrSkip(t)
	withSessionMounts(t, nil, nil)
	var asked []string
	checkRestReadOnly = func(dir string) error {
		asked = append(asked, dir)
		return errors.New("refused")
	}
	dir := t.TempDir()
	for _, c := range []struct {
		owner ToolChildOwner
		dir   string
		want  int
	}{{ServerToolChild, dir, 0}, {HostAdministratorToolChild, filepath.Join(dir, "none"), 0}, {HostAdministratorToolChild, dir, 1}} {
		_, _, release, err := ConfinedToolCommand(t.Context(), c.owner, "a version check", c.dir, confine.Policy{ReadWrite: []string{t.TempDir()}, ReadOnly: []string{"/usr"}}, "true")
		if err != nil {
			t.Fatal(err)
		}
		release()
		if len(asked) != c.want || c.want == 1 && asked[0] != dir {
			t.Fatalf("owner %v on %s: the host was asked on %q, want %d", c.owner, c.dir, asked, c.want)
		}
	}
}
