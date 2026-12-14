// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activationtest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

func postJSON(t *testing.T, url string, body map[string]any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// grantEnd is the expires_at of the base grant of a signed license, read from its payload.
func grantEnd(t *testing.T, blob string) (time.Time, map[string]any) {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.SplitN(blob, ".", 2)[0])
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	grants, _ := payload["grants"].([]any)
	base, _ := grants[0].(map[string]any)
	end, err := time.Parse(time.RFC3339, base["expires_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return end, payload
}

// TestLeaseEndsTheLicenseAndARefreshRenewsIt: with a Lease, a license ends at the lease as the service's does (a
// term grant, local clock policy, the instance as the deployment), the development build verifies it, and a refresh
// signs a new one that ends a lease later while the refresh token stays the one the activation gave.
func TestLeaseEndsTheLicenseAndARefreshRenewsIt(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s := New(map[string]string{"OLV-LEASE": "business"})
	s.Lease = 5 * time.Minute
	s.Now = func() time.Time { return now }
	srv := httptest.NewServer(s)
	defer srv.Close()

	fp := strings.Repeat("b", 64)
	code, act := postJSON(t, srv.URL+"/connect/v2/activate", map[string]any{"key": "OLV-LEASE", "fingerprint": fp})
	if code != http.StatusOK {
		t.Fatalf("activate = %d %v", code, act)
	}
	end, payload := grantEnd(t, act["license"].(string))
	if !end.Equal(now.Add(5*time.Minute)) || payload["clock_policy"] != "local" || payload["deployment_id"] != act["instance_id"] {
		t.Fatalf("leased license: end %s, payload %v", end, payload)
	}
	if after, _ := time.Parse(time.RFC3339, act["refresh_after"].(string)); !after.Equal(now.Add(150 * time.Second)) {
		t.Fatalf("refresh_after = %v, want half the lease", act["refresh_after"])
	}
	v, err := license.VerifyEnvelope(act["license"].(string), license.DevPrivateKey().Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("the development key does not verify the leased license: %v", err)
	}
	if got := v.Edition(v.Status(now)); got != license.EditionBusiness {
		t.Fatalf("edition within the lease = %q, want business", got)
	}

	now = now.Add(4 * time.Minute)
	code, ref := postJSON(t, srv.URL+"/connect/v2/refresh", map[string]any{
		"refresh_token": act["refresh_token"], "instance_id": act["instance_id"], "fingerprint": fp})
	if code != http.StatusOK {
		t.Fatalf("refresh = %d %v", code, ref)
	}
	if renewed, _ := grantEnd(t, ref["license"].(string)); !renewed.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("renewed license ends %s, want %s", renewed, now.Add(5*time.Minute))
	}
	// The same refresh token works again: a refresh does not rotate it.
	if code, _ := postJSON(t, srv.URL+"/connect/v2/refresh", map[string]any{
		"refresh_token": act["refresh_token"], "instance_id": act["instance_id"], "fingerprint": fp}); code != http.StatusOK {
		t.Fatalf("second refresh with the activation's token = %d, want 200", code)
	}
	// The activation key refreshes too, as the service allows.
	if code, _ := postJSON(t, srv.URL+"/connect/v2/refresh", map[string]any{
		"key": "OLV-LEASE", "instance_id": act["instance_id"], "fingerprint": fp}); code != http.StatusOK {
		t.Fatalf("refresh with the key = %d, want 200", code)
	}
	// The same key and fingerprint again (a second replica of one deployment) is the same instance and rotates the
	// refresh token; another fingerprint is another server and is refused.
	code, again := postJSON(t, srv.URL+"/connect/v2/activate", map[string]any{"key": "OLV-LEASE", "fingerprint": fp})
	if code != http.StatusOK || again["instance_id"] != act["instance_id"] || again["refresh_token"] == act["refresh_token"] {
		t.Fatalf("second activation of the same server = %d %v", code, again)
	}
	if code, _ := postJSON(t, srv.URL+"/connect/v2/refresh", map[string]any{
		"refresh_token": act["refresh_token"], "instance_id": act["instance_id"], "fingerprint": fp}); code != http.StatusForbidden {
		t.Fatalf("refresh with the token the second activation replaced = %d, want 403", code)
	}
	if code, out := postJSON(t, srv.URL+"/connect/v2/activate", map[string]any{"key": "OLV-LEASE", "fingerprint": strings.Repeat("c", 64)}); code != http.StatusConflict || out["error"] != "activation_limit" {
		t.Fatalf("activation from another server = %d %v, want 409 activation_limit", code, out)
	}
}

// TestDownloadServesTheSetByVersionToALiveCredential: /connect/v2/download/<segment>/<set>/<file> serves
// DownloadDir/<segment>/<set>/<file> to a live instance's credential, Engineer reads the Business publication, a set
// outside the license is refused, an unknown version is 404 and a deactivated instance reads nothing.
func TestDownloadServesTheSetByVersionToALiveCredential(t *testing.T) {
	dir := t.TempDir()
	put := func(rel, body string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("stable/biz/manifest.json", `{"version":"1.0.3"}`)
	put("1.0.2/biz/manifest.json", `{"version":"1.0.2"}`)
	put("1.0.2/biz/manifest.json.sig", "sig-1.0.2")
	put("1.0.2/biz/olivares_1.0.2_linux_amd64.tar.gz", "archive")
	put("1.0.2/ent/manifest.json", `{"version":"1.0.2"}`)

	s := New(map[string]string{"OLV-ENGINEER": "engineer"})
	s.DownloadDir = dir
	srv := httptest.NewServer(s)
	defer srv.Close()
	fp := strings.Repeat("d", 64)
	_, act := postJSON(t, srv.URL+"/connect/v2/activate", map[string]any{"key": "OLV-ENGINEER", "fingerprint": fp})
	pass := act["package_credential"].(map[string]any)["password"].(string)

	get := func(path, pass string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if pass != "" {
			req.SetBasicAuth("license", pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, c := range []struct {
		path, pass string
		code       int
		body       string
	}{
		{"/connect/v2/download/1.0.2/biz/manifest.json", pass, 200, `{"version":"1.0.2"}`},
		{"/connect/v2/download/1.0.2/eng/manifest.json.sig", pass, 200, "sig-1.0.2"},
		{"/connect/v2/download/stable/biz/manifest.json", pass, 200, `{"version":"1.0.3"}`},
		{"/connect/v2/download/1.0.2/biz/olivares_1.0.2_linux_amd64.tar.gz", pass, 200, "archive"},
		{"/connect/v2/download/1.0.1/biz/manifest.json", pass, 404, ""},
		{"/connect/v2/download/1.0.2/ent/manifest.json", pass, 403, ""},
		{"/connect/v2/download/1.0.2/biz/manifest.json", "", 401, ""},
		{"/connect/v2/download/../biz/manifest.json", pass, 404, ""},
	} {
		code, body := get(c.path, c.pass)
		if code != c.code || (c.body != "" && body != c.body) {
			t.Errorf("GET %s = %d %q, want %d %q", c.path, code, body, c.code, c.body)
		}
	}
	postJSON(t, srv.URL+"/connect/v2/deactivate", map[string]any{"key": "OLV-ENGINEER", "instance_id": act["instance_id"]})
	if code, _ := get("/connect/v2/download/1.0.2/biz/manifest.json", pass); code != http.StatusUnauthorized {
		t.Fatalf("download after deactivation = %d, want 401", code)
	}
}
