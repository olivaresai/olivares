// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEngineLoopbackAcceptsValidURLsP54(t *testing.T) {
	valid := []struct {
		raw        string
		wantScheme string
		wantHost   string
		wantPath   string
	}{
		{"http://localhost:8080/hook", "http", "localhost:8080", "/hook"},
		{"https://127.0.0.1:443/v1/origin", "https", "127.0.0.1:443", "/v1/origin"},
		{"http://[::1]:9000/check", "http", "[::1]:9000", "/check"},
	}
	for _, tc := range valid {
		u, err := engineLoopback(tc.raw)
		if err != nil {
			t.Fatalf("engineLoopback(%q) unexpected error: %v", tc.raw, err)
		}
		if u.Scheme != tc.wantScheme || u.Host != tc.wantHost || u.Path != tc.wantPath {
			t.Fatalf("engineLoopback(%q) = %s://%s%s, want %s://%s%s",
				tc.raw, u.Scheme, u.Host, u.Path, tc.wantScheme, tc.wantHost, tc.wantPath)
		}
	}
}

func TestEngineLoopbackRejectsInvalidAndRemoteURLsP54(t *testing.T) {
	invalid := []string{
		"",
		"://bad-url",
		"ftp://localhost:21/file",
		"file:///etc/passwd",
		"http://user:pass@localhost:8080/hook",
		"http:localhost/hook",
		"http:///no-host",
		"http://192.0.2.1:8080/hook",
		"https://example.com/hook",
	}
	for _, raw := range invalid {
		if u, err := engineLoopback(raw); err == nil {
			t.Errorf("engineLoopback(%q) = %v, want error", raw, u)
		}
	}
}

func TestOriginOnceLoopbackServerAndRefusalP54(t *testing.T) {
	var hits atomic.Int32
	var gotMethod, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotMethod = r.Method
		gotContentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	if code := originOnce(srv.URL + "/origin"); code != 0 {
		t.Fatalf("originOnce(loopback) = %d, want 0", code)
	}
	if hits.Load() != 1 || gotMethod != http.MethodPost || gotContentType != "application/json" {
		t.Fatalf("unexpected loopback request: hits=%d method=%q contentType=%q",
			hits.Load(), gotMethod, gotContentType)
	}

	if code := originOnce("https://example.com/refused"); code != 0 {
		t.Fatalf("originOnce(remote) = %d, want 0", code)
	}
}

func TestOriginHookExecutesFixtureScriptP54(t *testing.T) {
	dir := t.TempDir()
	outFile := filepath.Join(dir, "captured.json")
	argFile := filepath.Join(dir, "arg.txt")
	scriptPath := filepath.Join(dir, "fake-hook.sh")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > \"" + argFile + "\"\ncat > \"" + outFile + "\"\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	if code := originHook(scriptPath); code != 0 {
		t.Fatalf("originHook() = %d, want 0", code)
	}
	gotArg, err := os.ReadFile(argFile)
	if err != nil {
		t.Fatalf("read captured arg: %v", err)
	}
	if string(gotArg) != "claude-hook" {
		t.Fatalf("hook arg = %q, want claude-hook", string(gotArg))
	}
	gotBody, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read captured stdin: %v", err)
	}
	if !strings.Contains(string(gotBody), `"session_id":"origin-hook"`) ||
		!strings.Contains(string(gotBody), `"hook_event_name":"PostToolUse"`) {
		t.Fatalf("unexpected hook payload: %q", string(gotBody))
	}
}

func TestOriginHookMissingBinaryAndConstantsP54(t *testing.T) {
	if originOnceArg != "fixture-origin-once" {
		t.Fatalf("originOnceArg = %q, want fixture-origin-once", originOnceArg)
	}
	if originHookArg != "fixture-origin-hook" {
		t.Fatalf("originHookArg = %q, want fixture-origin-hook", originHookArg)
	}
	if code := originHook(filepath.Join(t.TempDir(), "does-not-exist")); code != 0 {
		t.Fatalf("originHook(missing) = %d, want 0", code)
	}
}
