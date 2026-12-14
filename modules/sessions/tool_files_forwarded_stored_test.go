// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// THE STORED CASE. Sessions of earlier versions ended without masking a forwarded value. After
// the update the server masks, once and without holding its start, the present values of the
// variables its own records say were forwarded, in the homes where another person's session can
// run after the one handed the value, and nothing else: an update never rewrites a person's files
// on a guess.

// Values of the server's environment no session was forwarded: ordinary text.
const (
	storedTimeZone = "Europe/Madrid"
	storedProxy    = "http://proxy.corp.example:3128"
)

// withServerEnvironment gives the engine the forwarded variable and two values no session was
// forwarded.
func withServerEnvironment(t *testing.T) {
	t.Helper()
	withForwardedValue(t)
	t.Setenv("SESSION_VALUE_TEST_TIMEZONE", storedTimeZone)
	t.Setenv("SESSION_VALUE_TEST_PROXY", storedProxy)
}

// storedFixture is a node whose engine has a data directory and lists its organization.
func storedFixture(t *testing.T) *sessionValueFixture {
	t.Helper()
	f := newSessionValueFixture(t, WithCredentialDataDir(t.TempDir()))
	f.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{f.tenant}, nil }
	return f
}

// recordForwarded is a run row of an earlier session that kept the names it forwarded.
func recordForwarded(t *testing.T, f *sessionValueFixture, names ...string) {
	t.Helper()
	ctx := context.Background()
	stored, _ := json.Marshal(names)
	if err := f.m.runtimeData(ctx).Mutate(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colRunRef: model.NewID().String(), colState: stateStopped,
			colTransport: string(TransportStreamJSON), colPermissionMode: "default",
			colIsolation: string(IsolationNative), colLastEventSeq: int64(0), colRunEnvAllow: string(stored)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// earlierLine is what a tool of an earlier session wrote: the forwarded value beside ordinary text.
func earlierLine(value string) string {
	return `{"type":"user","message":{"content":"` + value + ` in ` + storedTimeZone + ` via ` + storedProxy + `"}}` + "\n"
}

// writeEarlier writes body at path.
func writeEarlier(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// waitForMarker waits until the one-time mask is marked done.
func waitForMarker(t *testing.T, f *sessionValueFixture) {
	t.Helper()
	marker := filepath.Join(f.m.engineDataDir(), "forwarded-values-masked")
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			listed, _ := UnprovenToolFiles(f.m.engineDataDir())
			t.Fatalf("the one-time mask was not marked done (listed unproven: %+v)", listed)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// startEngine starts the module as the engine's start does.
func startEngine(t *testing.T, f *sessionValueFixture) {
	t.Helper()
	if err := f.m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	stopModuleAtCleanup(t, f.m)
}

// With a record naming the forwarded variable, only that variable's value is masked, in the homes
// another person's session can run in; the time zone and the proxy address stay byte for byte, and
// a person's own profile's home is not touched.
func TestTheUpdateMasksOnlyWhatTheRecordsSayWasForwardedWhereOthersRun(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		withServerEnvironment(t)
		f := storedFixture(t)
		recordForwarded(t, f, "SESSION_VALUE_TEST_REGION")
		var shared []string
		for _, home := range signInHomeKinds {
			prof := f.loginProfile(t, "Sign-in in the home "+home.name, home.source)
			file := filepath.Join(prof.ConfigHome, "projects", "-work", "earlier.jsonl")
			writeEarlier(t, file, earlierLine(forwardedCanary))
			shared = append(shared, file)
		}
		own := f.keyProfile(t, "A person's own", model.NewID().String(), t.TempDir())
		if own.OwnerRef == "" || own.ConfigHome == "" {
			t.Fatalf("the fixture made no person's own profile with a home: %+v", own)
		}
		ownFile := filepath.Join(own.ConfigHome, "projects", "-work", "own.jsonl")
		writeEarlier(t, ownFile, earlierLine(forwardedCanary))

		startEngine(t, f)
		waitForMarker(t, f)

		want := earlierLine(string(maskOf([]byte(forwardedCanary))))
		for _, file := range shared {
			if raw, _ := os.ReadFile(file); string(raw) != want {
				t.Fatalf("%s after the update:\n%s\nwant only the forwarded value masked:\n%s", file, raw, want)
			}
		}
		if raw, _ := os.ReadFile(ownFile); string(raw) != earlierLine(forwardedCanary) {
			t.Fatalf("a person's own profile's home was rewritten:\n%s", raw)
		}
	})
}

// With no record of a forwarded variable, the update opens no file of the tools: a folder nobody
// may read sits among the tool's files and nothing reports it, no file changes, and the mask is
// marked done.
func TestWithNoRecordTheUpdateOpensNoToolFile(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		withServerEnvironment(t)
		f := storedFixture(t)
		prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
		file := filepath.Join(prof.ConfigHome, "projects", "-work", "earlier.jsonl")
		writeEarlier(t, file, earlierLine(forwardedCanary))
		closed := filepath.Join(prof.ConfigHome, "projects", "-closed")
		writeEarlier(t, filepath.Join(closed, "x.jsonl"), earlierLine(forwardedCanary))
		if err := os.Chmod(closed, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
		if os.Geteuid() == 0 {
			t.Skip("root reads a folder nobody may read")
		}

		startEngine(t, f)
		waitForMarker(t, f)

		if raw, _ := os.ReadFile(file); string(raw) != earlierLine(forwardedCanary) {
			t.Fatalf("a tool file was rewritten with no record of a forwarded variable:\n%s", raw)
		}
		if listed, err := UnprovenToolFiles(f.m.engineDataDir()); err != nil || len(listed) != 0 {
			t.Fatalf("the update looked into the tool's folders (listed %+v, %v)", listed, err)
		}
	})
}

// goroutineID is the running goroutine's number.
func goroutineID() string {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	id, _, _ := strings.Cut(strings.TrimPrefix(string(buf), "goroutine "), " ")
	return id
}

// The start answers while the mask runs: what the mask lists of the organizations is held until the
// start has returned, the tool's file still holds the value then, and the mask ends afterwards.
func TestTheStartAnswersWhileTheUpdatesMaskRuns(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		withServerEnvironment(t)
		f := storedFixture(t)
		recordForwarded(t, f, "SESSION_VALUE_TEST_REGION")
		prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
		file := filepath.Join(prof.ConfigHome, "projects", "-work", "earlier.jsonl")
		writeEarlier(t, file, earlierLine(forwardedCanary))
		starter := goroutineID()
		release := make(chan struct{})
		f.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
			if goroutineID() != starter {
				select {
				case <-release:
				case <-time.After(30 * time.Second):
				}
			}
			return []model.TenantID{f.tenant}, nil
		}

		startEngine(t, f)
		raw, _ := os.ReadFile(file)
		close(release)
		if !bytes.Contains(raw, []byte(forwardedCanary)) {
			t.Fatal("the start returned only after the mask had run: it held the start")
		}
		waitForMarker(t, f)
		if raw, _ := os.ReadFile(file); bytes.Contains(raw, []byte(forwardedCanary)) {
			t.Fatal("the mask did not run after the start")
		}
	})
}
