// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/secure"
)

// A Community build does not carry privileged-session recording: the module set
// holds no recorder, so the API records no route and break-glass keeps its deny-closed
// gate, and the recording namespace is the registry placeholder, which declares no
// permission. The licensed build's recorder is held by TestBuildModulesComposesRecordingByEdition.
func TestCommunityComposesNoRecorder(t *testing.T) {
	dir := t.TempDir()
	priv, _, err := secure.LoadOrCreateSigningKey(filepath.Join(dir, "audit-signing.key"))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	set, err := buildModules(nil, signer, nil, nil, nil, nil, nil, sourcesConfig{}, EditionConfig{DataDir: dir}, dir, log)
	if err != nil {
		t.Fatalf("build modules: %v", err)
	}
	if set.recorder != nil {
		t.Fatalf("Community module set holds a recorder %T", set.recorder)
	}
	if rec := sessionRecorderOf(set.recorder, func(string) bool { return true }); rec != nil {
		t.Fatalf("Community route recorder = %#v, want nil", rec)
	}
	held := false
	for _, m := range set.all {
		if m.APINamespace() != "recording" {
			continue
		}
		held = true
		if perms := m.Permissions(); len(perms) != 0 {
			t.Errorf("the Community recording namespace declares permissions %v, want the placeholder's none", perms)
		}
	}
	if !held {
		t.Fatal("the Community module set holds no recording namespace")
	}
}

func TestCommunityHelpHidesRecording(t *testing.T) {
	// Where the build withholds it, it holds no node (TestEveryWithheldCommandRefusesNamingItsEdition).
	skipWithheldCommand(t, "recording")
	command, _, err := newRootCmd().Find([]string{"recording"})
	if err != nil || command == nil || command.Name() != "recording" {
		t.Fatalf("published command recording disappeared: %v", err)
	}
	if !command.Hidden {
		t.Error("Community advertises recording in help")
	}
}

func TestCommunityRecordingRefusalIsTheEditionExit(t *testing.T) {
	// Where the build withholds it, it holds no node (TestEveryWithheldCommandRefusesNamingItsEdition).
	skipWithheldCommand(t, "recording")
	for _, args := range [][]string{
		{"recording", "notice"},
		{"recording", "sessions", "ls"},
		{"recording", "sessions", "export", "rs-1"},
		{"recording", "config", "get"},
	} {
		t.Run(strings.Join(args, "-"), func(t *testing.T) {
			server := newLot3Server(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotImplemented)
				_, _ = w.Write([]byte(`{"error":{"code":"business_required","message":"Privileged-session recording requires Olivares AI Business."}}`))
			})
			_, _, err := execRoot(t, lot3Args(server.URL, args...)...)
			if exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), "Session recording is part of Olivares AI Business") || !strings.Contains(err.Error(), pricingURL) {
				t.Fatalf("recording refusal = %v; want the Business sentence and exit %d", err, exitcode.Edition)
			}
		})
	}
}

// The Business summarizer answers 501 when no inference credential is wired. That is not an
// edition refusal and keeps its own wording and exit code.
func TestRecordingSummarizerUnwiredIsNotAnEditionRefusal(t *testing.T) {
	// Where the build withholds recording, it holds no node and no summarizer to ask.
	skipWithheldCommand(t, "recording")
	server := newLot3Server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error":{"code":"module_error","message":"no summarizer configured"}}`))
	})
	_, _, err := execRoot(t, lot3Args(server.URL, "recording", "sessions", "summarize", "rs-1")...)
	if err == nil || exitcode.From(err) == exitcode.Edition || !strings.Contains(err.Error(), "no summarizer configured") {
		t.Fatalf("unwired summarizer = %v; want its own 501 text, not the Business exit", err)
	}
}
