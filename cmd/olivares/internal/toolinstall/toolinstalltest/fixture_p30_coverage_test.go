// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstalltest

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestServerSetGetDeleteAndCountP30(t *testing.T) {
	srv := NewServer(t)

	srv.Set("v1/manifest.json", []byte(`{"version":"1.0.0"}`))
	if got := string(srv.Get("/v1/manifest.json")); got != `{"version":"1.0.0"}` {
		t.Fatalf("Get normalized path = %q", got)
	}

	resp, err := http.Get(srv.URL + "/v1/manifest.json")
	if err != nil {
		t.Fatalf("GET manifest: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != `{"version":"1.0.0"}` {
		t.Fatalf("GET status=%d body=%q", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Length") == "" {
		t.Fatal("expected Content-Length header on non-chunked response")
	}
	if got := srv.Count("v1/manifest.json"); got != 1 {
		t.Fatalf("Count = %d, want 1", got)
	}

	srv.Delete("/v1/manifest.json")
	if srv.Get("v1/manifest.json") != nil {
		t.Fatal("expected nil after Delete")
	}

	resp404, err := http.Get(srv.URL + "/v1/manifest.json")
	if err != nil {
		t.Fatalf("GET deleted manifest: %v", err)
	}
	resp404.Body.Close()
	if resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("GET deleted status = %d, want 404", resp404.StatusCode)
	}
	if got := srv.Count("/v1/manifest.json"); got != 2 {
		t.Fatalf("Count after 404 = %d, want 2", got)
	}
}

func TestServerSetPointerAndArtifactPathP30(t *testing.T) {
	srv := NewServer(t)
	srv.SetPointer("latest", "2.4.0")
	srv.SetPointer("stable", "2.3.9")

	for name, want := range map[string]string{
		"latest": "2.4.0\n",
		"stable": "2.3.9\n",
	} {
		resp, err := http.Get(srv.URL + "/" + name)
		if err != nil {
			t.Fatalf("GET /%s: %v", name, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != want {
			t.Fatalf("GET /%s = (%d, %q), want (200, %q)", name, resp.StatusCode, body, want)
		}
	}

	if got := ArtifactPath("2.4.0", "linux-x64"); got != "/2.4.0/linux-x64/claude" {
		t.Fatalf("ArtifactPath = %q, want /2.4.0/linux-x64/claude", got)
	}
}

func TestServerChunkedResponseOmitsContentLengthP30(t *testing.T) {
	srv := NewServer(t)
	srv.Set("/chunked/bin", []byte("streamed-payload"))
	srv.SetChunked("chunked/bin", true)

	resp, err := http.Get(srv.URL + "/chunked/bin")
	if err != nil {
		t.Fatalf("GET chunked: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "streamed-payload" {
		t.Fatalf("GET chunked = (%d, %q)", resp.StatusCode, body)
	}
	if resp.ContentLength != -1 {
		t.Fatalf("chunked ContentLength = %d, want -1", resp.ContentLength)
	}

	srv.SetChunked("/chunked/bin", false)
	resp2, err := http.Get(srv.URL + "/chunked/bin")
	if err != nil {
		t.Fatalf("GET unchunked: %v", err)
	}
	resp2.Body.Close()
	if resp2.ContentLength != int64(len("streamed-payload")) {
		t.Fatalf("unchunked ContentLength = %d, want %d", resp2.ContentLength, len("streamed-payload"))
	}
}

func TestServerGateBlocksUntilClosedP30(t *testing.T) {
	srv := NewServer(t)
	srv.Set("/gated/file", []byte("released"))
	gate := srv.Gate("gated/file")

	done := make(chan string, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/gated/file")
		if err != nil {
			done <- "err:" + err.Error()
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		done <- string(b)
	}()

	select {
	case got := <-done:
		t.Fatalf("request finished before gate closed: %q", got)
	case <-time.After(30 * time.Millisecond):
	}

	close(gate)
	select {
	case got := <-done:
		if got != "released" {
			t.Fatalf("gated response = %q, want %q", got, "released")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for gated response after closing gate")
	}
}

func TestExecutableVersionReporterAndStubbornScriptsP30(t *testing.T) {
	plain := string(Executable("2.1.0", ""))
	if !strings.HasPrefix(plain, "#!/bin/sh\n") || !strings.Contains(plain, "Claude Code") || !strings.Contains(plain, "2.1.0") {
		t.Fatalf("unexpected Executable script: %q", plain)
	}
	if strings.Contains(plain, ">>") {
		t.Fatalf("Executable without marker should not append to a marker file: %q", plain)
	}

	withMarker := string(VersionReporter("Codex", "0.9.1", "/tmp/marker.log"))
	if !strings.Contains(withMarker, ">> '/tmp/marker.log'") || !strings.Contains(withMarker, "(Codex)") || !strings.Contains(withMarker, "'0.9.1'") {
		t.Fatalf("unexpected VersionReporter script: %q", withMarker)
	}

	stubborn := string(StubbornExecutable("/tmp/stubborn.pid"))
	if !strings.HasPrefix(stubborn, "#!/bin/sh\n") || !strings.Contains(stubborn, "trap '' TERM") || !strings.Contains(stubborn, "/tmp/stubborn.pid") {
		t.Fatalf("unexpected StubbornExecutable script: %q", stubborn)
	}
}
