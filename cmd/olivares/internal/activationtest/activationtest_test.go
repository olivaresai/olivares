// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activationtest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRelayCarriesTheUpstreamAnswersAndOpensTheDoorToItsCredential: the relay returns the upstream's answers as
// they came (status, body), records them with the license and the credential redacted, and serves its local channel
// to the credential the upstream issued and to nothing else.
func TestRelayCarriesTheUpstreamAnswersAndOpensTheDoorToItsCredential(t *testing.T) {
	up := New(map[string]string{"OLV-UP-KEY": "business"})
	upSrv := httptest.NewServer(up)
	defer upSrv.Close()

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "apt", "dists", "entitled-stable"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "apt", "dists", "entitled-stable", "InRelease"), []byte("signed index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "download", "1.0.1", "biz"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "download", "1.0.1", "biz", "olivares_1.0.1_linux_amd64.tar.gz"), []byte("tarball"), 0o644); err != nil {
		t.Fatal(err)
	}
	relay := New(nil)
	relay.Upstream = upSrv.URL
	relay.RepoDir = repo
	srv := httptest.NewServer(relay)
	defer srv.Close()

	post := func(path string, body map[string]any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	door := func(user, pass string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/connect/v2/apt/dists/entitled-stable/InRelease", nil)
		req.SetBasicAuth(user, pass)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	fp := strings.Repeat("a", 64)
	if code, out := post("/connect/v2/activate", map[string]any{"key": "NOT-A-KEY", "fingerprint": fp}); code != http.StatusForbidden || out["error"] != "invalid_key" {
		t.Fatalf("invalid key through the relay = %d %v, want the upstream's 403 invalid_key", code, out)
	}
	code, out := post("/connect/v2/activate", map[string]any{"key": "OLV-UP-KEY", "fingerprint": fp, "hostname": "h", "version": "1.0.1"})
	if code != http.StatusOK {
		t.Fatalf("activate through the relay = %d %v", code, out)
	}
	pc, _ := out["package_credential"].(map[string]any)
	pass, _ := pc["password"].(string)
	instID, _ := out["instance_id"].(string)
	refreshTok, _ := out["refresh_token"].(string)
	if !strings.HasPrefix(pass, "och2.") || !strings.HasPrefix(instID, "inst_") || !strings.HasPrefix(refreshTok, "ort_") || out["license"] == "" {
		t.Fatalf("the upstream's activation answer did not come back whole: %v", out)
	}
	if got := door("license", "not-issued"); got != http.StatusUnauthorized {
		t.Fatalf("door with a credential nobody issued = %d, want 401", got)
	}
	if got := door("license", pass); got != http.StatusOK {
		t.Fatalf("door with the upstream's credential = %d, want 200", got)
	}
	dlReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/connect/v2/download/1.0.1/biz/olivares_1.0.1_linux_amd64.tar.gz", nil)
	dlReq.SetBasicAuth("license", pass)
	dlResp, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatal(err)
	}
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK {
		t.Fatalf("download door with upstream och2 credential = %d, want 200", dlResp.StatusCode)
	}

	// A key activation's refresh authenticates with refresh_token (no raw key), which the service
	// keeps: the answer carries none, and the same token renews again.
	for i := 0; i < 2; i++ {
		refCode, refOut := post("/connect/v2/refresh", map[string]any{"refresh_token": refreshTok, "instance_id": instID, "fingerprint": fp})
		if _, rotated := refOut["refresh_token"]; refCode != http.StatusOK || rotated || refOut["license"] == "" {
			t.Fatalf("key activation refresh %d = %d %v, want 200 with a license and no refresh_token", i+1, refCode, refOut)
		}
	}

	if len(relay.Requests) != 4 || len(up.Requests) != 4 {
		t.Fatalf("recorded %d relayed and %d upstream requests, want 4 and 4", len(relay.Requests), len(up.Requests))
	}
	got := relay.Requests[1]
	if got.Body["key"] != "[key]" || got.Status != http.StatusOK || got.Answer["instance_id"] != out["instance_id"] {
		t.Fatalf("relayed record = %+v", got)
	}
	rec, _ := json.Marshal(relay.Requests)
	if bytes.Contains(rec, []byte(pass)) || bytes.Contains(rec, []byte("OLV-UP-KEY")) || bytes.Contains(rec, []byte(refreshTok)) {
		t.Fatalf("the record carries the key, refresh_token, or credential: %s", rec)
	}

	upSrv.Close()
	resp, err := http.Post(srv.URL+"/connect/v2/refresh", "application/json", strings.NewReader(`{"key":"OLV-UP-KEY"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("an unreachable upstream = %d %q, want a 502 page", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestDoorAcceptsPreviousChannelTokenOfActiveInstanceAfterRefresh(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "dnf", "entitled-security", "repodata"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "dnf", "entitled-security", "repodata", "repomd.xml"), []byte("<repomd/>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	standin := New(map[string]string{"OLV-ROT-KEY": "business"})
	standin.RepoDir = repo
	srv := httptest.NewServer(standin)
	defer srv.Close()

	post := func(path string, body map[string]any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	door := func(pass string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/connect/v2/dnf/entitled-security/repodata/repomd.xml", nil)
		req.SetBasicAuth("license", pass)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	fp := strings.Repeat("b", 64)
	code, act := post("/connect/v2/activate", map[string]any{"key": "OLV-ROT-KEY", "fingerprint": fp, "hostname": "h", "version": "1.0.2"})
	if code != http.StatusOK {
		t.Fatalf("activate = %d %v", code, act)
	}
	tok1 := act["package_credential"].(map[string]any)["password"].(string)
	instID := act["instance_id"].(string)
	rt := act["refresh_token"].(string)

	code, ref := post("/connect/v2/refresh", map[string]any{"refresh_token": rt, "instance_id": instID, "fingerprint": fp})
	if code != http.StatusOK {
		t.Fatalf("refresh = %d %v", code, ref)
	}
	tok2 := ref["package_credential"].(map[string]any)["password"].(string)

	if got := door(tok1); got != http.StatusOK {
		t.Fatalf("door with previous unexpired token of active instance = %d, want 200", got)
	}
	if got := door(tok2); got != http.StatusOK {
		t.Fatalf("door with refreshed token of active instance = %d, want 200", got)
	}

	code, _ = post("/connect/v2/deactivate", map[string]any{"key": "OLV-ROT-KEY", "instance_id": instID})
	if code != http.StatusOK {
		t.Fatalf("deactivate = %d", code)
	}
	if got := door(tok1); got != http.StatusUnauthorized {
		t.Fatalf("door with previous token after deactivate = %d, want 401", got)
	}
	if got := door(tok2); got != http.StatusUnauthorized {
		t.Fatalf("door with refreshed token after deactivate = %d, want 401", got)
	}
}
