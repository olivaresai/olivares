// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// What a session was handed is not left for the next session of its home.
//
// Where the tool's sign-in lives in the home (a profile on the tool's own login, one with no
// authorized source), every session of that home runs in it: only sessions handed the same run
// there at once, and the next one is given the files the last one's tool wrote. So the tool's
// files are masked at a session's end of every value it was handed, a variable of the server's
// environment forwarded to it included.

// forwardedCanary is the server's value of the variable forwardVariable forwards.
const forwardedCanary = "forwarded-value-of-the-server-5c1e9a07"

// withForwardedValue gives this process (the engine) the variable forwardVariable forwards.
func withForwardedValue(t *testing.T) {
	t.Helper()
	t.Setenv("SESSION_VALUE_TEST_REGION", forwardedCanary)
}

// signInHomeKinds are the profiles whose home holds the sign-in, each with the launcher of the
// next session: on the tool's own login the same person, with no authorized source anybody.
var signInHomeKinds = []struct {
	name, source string
	samePerson   bool
}{
	{"on the tool's own login", AuthSourceAccountHome, true},
	{"with no authorized source", "", false},
}

// handedKinds are values a launch hands its session alone, as the session's environment holds them.
var handedKinds = []struct {
	name  string
	with  func(*CreateRunParams)
	env   string
	value string
}{
	{"an attached secret", attachSecret, "GITHUB_TOKEN", secretCanary},
	{"a forwarded variable", forwardVariable, "SESSION_VALUE_TEST_REGION", forwardedCanary},
}

// writeToolRecord writes what a tool records of value into path, as Claude Code does: a JSON
// line with the value as it is, and once more in base64.
func writeToolRecord(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"content":[{"type":"tool_result","content":"` + value + ` b64 ` +
		base64.StdEncoding.EncodeToString([]byte(value)) + `"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

// refuseHeld fails when a file of paths holds value in any form the tool writes it.
func refuseHeld(t *testing.T, who string, value string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %s: %v (masked in place, it is still there)", who, path, err)
		}
		for _, form := range []string{value, base64.StdEncoding.EncodeToString([]byte(value))} {
			if bytes.Contains(raw, []byte(form)) {
				t.Fatalf("%s: %s still holds the value", who, path)
			}
		}
		if !json.Valid(bytes.TrimSpace(raw)) {
			t.Fatalf("%s: the mask broke %s", who, path)
		}
	}
}

// THE DEFECT (B1). A session handed a value runs in a home that holds the tool's sign-in, its
// tool writes the value into its conversation, and the session ends. The next session of that
// home runs in the same HOME and is given the same files: they no longer hold the value, for a
// forwarded variable as for an attached secret.
func TestAValueHandedToASessionIsNotLeftForTheNextSessionOfAHomeThatHoldsTheSignIn(t *testing.T) {
	withForwardedValue(t)
	for _, handed := range handedKinds {
		for _, home := range signInHomeKinds {
			t.Run(handed.name+" "+home.name, func(t *testing.T) {
				f := newSessionValueFixture(t)
				prof := f.loginProfile(t, "Sign-in in the home", home.source)
				actor := "user:" + model.NewID().String()
				runA, a := f.start(t, prof.Ref, actor, handed.with)
				if handed.env == "SESSION_VALUE_TEST_REGION" && !slices.Contains(a.EnvAllow, handed.env) {
					t.Fatalf("the launch does not forward %s: %v", handed.env, a.EnvAllow)
				}
				homeA, configA := homeOf(t, a)
				if homeA != prof.UserHome {
					t.Fatalf("the session runs in %q, want the profile's home %q (it holds the sign-in)", homeA, prof.UserHome)
				}
				written := []string{
					filepath.Join(configA, "projects", "-work", "a.jsonl"),
					filepath.Join(configA, "history.jsonl"),
					filepath.Join(configA, ".claude.json"),
				}
				for _, path := range written {
					writeToolRecord(t, path, handed.value)
				}
				f.end(t, runA, actor)

				next := actor
				if !home.samePerson {
					next = "user:" + model.NewID().String()
				}
				_, b := f.start(t, prof.Ref, next, nil)
				if homeB, _ := homeOf(t, b); homeB != homeA {
					t.Fatalf("the next session runs in %q, want the same home %q", homeB, homeA)
				}
				granted := false
				for _, grant := range grantsOf(b) {
					granted = granted || pathsOverlap(grant, written[0])
				}
				if !granted {
					t.Fatal("the next session is not given the tool's files of its home: this test no longer shows the case")
				}
				refuseHeld(t, "after the session ended", handed.value, written...)
			})
		}
	}
}

// A session handed a forwarded variable in a home of its own: what its tool wrote of the value is
// masked at its end too, as an attached secret's is, so the home a backup carries holds none.
func TestAForwardedValueIsMaskedInASessionsOwnHomeAtItsEnd(t *testing.T) {
	withForwardedValue(t)
	f := newSessionValueFixture(t)
	actor := "user:" + model.NewID().String()
	run, spec := f.start(t, f.profile.Ref, actor, forwardVariable)
	home, config := homeOf(t, spec)
	if home == f.profile.UserHome || !strings.Contains(home, ".session-") {
		t.Fatalf("the session runs in %q, want a home of its own", home)
	}
	file := filepath.Join(config, "projects", "-work", "a.jsonl")
	writeToolRecord(t, file, forwardedCanary)
	f.end(t, run, actor)
	refuseHeld(t, "after the session ended", forwardedCanary, file)
}

// A launch that forwards a variable leaves, for an engine that starts after this one died, the
// variable's name, never its value.
func TestALaunchThatForwardsAVariableLeavesItsNameForTheNextStart(t *testing.T) {
	withForwardedValue(t)
	f := newSessionValueFixture(t, WithCredentialDataDir(t.TempDir()))
	actor := "user:" + model.NewID().String()
	run, _ := f.start(t, f.profile.Ref, actor, forwardVariable)
	raw, err := os.ReadFile(filepath.Join(f.m.runFileRoots()[0], run, toolFilesManifestName))
	if err != nil {
		t.Fatalf("the launch left no account of its tool's files: %v", err)
	}
	if bytes.Contains(raw, []byte(forwardedCanary)) {
		t.Fatal("the account holds the forwarded value")
	}
	var left struct {
		Forwarded []string `json:"forwarded"`
	}
	if err := json.Unmarshal(raw, &left); err != nil || !slices.Equal(left.Forwarded, []string{"SESSION_VALUE_TEST_REGION"}) {
		t.Fatalf("the account is %s (%v); want the forwarded variable's name", raw, err)
	}
}

// An engine killed before its session ended: the next start masks the tool's files of the
// forwarded values the run's account kept sealed under the secret store's key, even when the
// server's environment no longer holds them. An account that kept no sealed values cannot know
// what the session was forwarded: nothing is masked with the server's environment now, the run's
// directory stays, and the tool's files are listed so a backup names them.
func TestTheNextStartMasksTheForwardedValuesOfARunAnEngineLeftBehind(t *testing.T) {
	withForwardedValue(t)
	for _, c := range []struct {
		name   string
		names  []string
		sealed bool
	}{
		{"kept sealed in the run's account", []string{"SESSION_VALUE_TEST_REGION"}, true},
		{"not kept sealed in the run's account", []string{"SESSION_VALUE_TEST_REGION", "SESSION_VALUE_TEST_GONE"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, tenant := leftRunHarness(t)
			data := t.TempDir()
			m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
			confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
			t.Cleanup(func() { confine.UseChildTempRoot("") })
			runRef := string(model.NewID())
			run := filepath.Join(data, "run", runRef)
			config := filepath.Join(t.TempDir(), "profile-homes", "claude", ".claude")
			seedLeftRun(t, m, tenant, runRef, config, filepath.Dir(config))
			manifest := map[string]any{
				"tenant":    tenant.String(),
				"run":       runRef,
				"roots":     []string{config},
				"since":     time.Now().Add(-time.Minute),
				"forwarded": c.names,
			}
			if c.sealed {
				sealer := newKeptSealer(t)
				m.rt.MaskSealer = sealer
				sealed, err := sealKeptValues(t.Context(), sealer, tenant.String(), runRef, []string{forwardedCanary})
				if err != nil {
					t.Fatal(err)
				}
				manifest["sealed"] = sealed
			}
			raw, _ := json.Marshal(manifest)
			if err := os.MkdirAll(run, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(run, toolFilesManifestName), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			transcript := filepath.Join(config, "projects", "-work", "s.jsonl")
			writeToolRecord(t, transcript, forwardedCanary)

			sweptRunRoots.Delete(filepath.Join(data, "run"))
			m.sweepRunFiles()

			_, err := os.Stat(run)
			listed, lerr := UnprovenToolFiles(data)
			if c.sealed {
				refuseHeld(t, "after the next start", forwardedCanary, transcript)
				if !errors.Is(err, os.ErrNotExist) || len(listed) != 0 {
					t.Fatalf("the run's directory = %v, listed %+v; want it gone and nothing listed", err, listed)
				}
				return
			}
			got, rerr := os.ReadFile(transcript)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if !bytes.Contains(got, []byte(forwardedCanary)) || bytes.Contains(got, []byte("****")) {
				t.Fatal("the tool's files were masked without a sealed value proving what the session had")
			}
			if err != nil || lerr != nil || len(listed) == 0 || listed[0].Run != runRef {
				t.Fatalf("the run's directory = %v, listed %+v (%v); want it kept and the tool's files listed", err, listed, lerr)
			}
		})
	}
}
