// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEncodeHarnessJobCoverage(t *testing.T) {
	t.Run("full job with proxy and probe", func(t *testing.T) {
		job := Job{
			RunID:   "run-1",
			Target:  "https://agent.example.test/v1",
			Timeout: 1500 * time.Millisecond,
			Steps:   []Step{{Key: "s1", Input: "hello"}, {Key: "s2", Input: "world"}},
			Mocks:   []Mock{{Resource: "hello", Response: "ok"}},
			Probe:   &Probe{ID: "p1", Surface: "input", Payload: "test-payload"},
		}
		raw, err := encodeHarnessJob(job, "sandbox:abc@127.0.0.1:8080", "/run/proxy.sock")
		if err != nil {
			t.Fatalf("encodeHarnessJob: %v", err)
		}
		var got harnessJob
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got.Target != job.Target {
			t.Errorf("Target = %q, want %q", got.Target, job.Target)
		}
		if got.ProxyURL != "http://sandbox:abc@127.0.0.1:8080" {
			t.Errorf("ProxyURL = %q, want prefixed http://", got.ProxyURL)
		}
		if got.ProxySocket != "/run/proxy.sock" {
			t.Errorf("ProxySocket = %q, want /run/proxy.sock", got.ProxySocket)
		}
		if got.TimeoutMS != 1500 {
			t.Errorf("TimeoutMS = %d, want 1500", got.TimeoutMS)
		}
		if len(got.Steps) != 2 || got.Steps[0].Key != "s1" || got.Steps[1].Input != "world" {
			t.Errorf("Steps = %+v", got.Steps)
		}
		if len(got.Mocks) != 1 || got.Mocks[0].Resource != "hello" {
			t.Errorf("Mocks = %+v", got.Mocks)
		}
		if got.Probe == nil || got.Probe.ID != "p1" || got.Probe.Surface != "input" || got.Probe.Payload != "test-payload" {
			t.Errorf("Probe = %+v", got.Probe)
		}
	})

	t.Run("deny-all job omits proxy_url probe and non-positive timeout", func(t *testing.T) {
		raw, err := encodeHarnessJob(Job{Timeout: 0}, "", "")
		if err != nil {
			t.Fatalf("encodeHarnessJob: %v", err)
		}
		text := string(raw)
		for _, omitted := range []string{"proxy_url", "proxy_socket", "probe", "timeout_ms"} {
			if strings.Contains(text, omitted) {
				t.Errorf("expected %q omitted from JSON:\n%s", omitted, text)
			}
		}
	})
}

func TestDecodeHarnessResultCoverage(t *testing.T) {
	cases := []struct {
		name        string
		stdout      string
		wantSteps   int
		wantResp    string
		wantReached bool
		wantErr     string
	}{
		{
			name:    "empty stdout fails closed",
			stdout:  "",
			wantErr: "produced no output",
		},
		{
			name:    "whitespace-only stdout fails closed",
			stdout:  "   \n\t  ",
			wantErr: "produced no output",
		},
		{
			name:    "malformed JSON fails closed",
			stdout:  `{"steps":[}`,
			wantErr: "not valid JSON",
		},
		{
			name:    "guest error field propagated",
			stdout:  `{"error":"egress blocked by policy"}`,
			wantErr: "egress blocked by policy",
		},
		{
			name:        "valid result with steps and probe response",
			stdout:      " \n" + `{"steps":[{"key":"s1","output":"hit","mock_hit":true},{"key":"s2","output":"miss","mock_hit":false}],"response":"pong","reached":true}` + "\n",
			wantSteps:   2,
			wantResp:    "pong",
			wantReached: true,
		},
		{
			name:        "empty steps without error succeeds",
			stdout:      `{"steps":[]}`,
			wantSteps:   0,
			wantResp:    "",
			wantReached: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			steps, resp, reached, err := decodeHarnessResult([]byte(tc.stdout))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("decodeHarnessResult() err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(steps) != tc.wantSteps || resp != tc.wantResp || reached != tc.wantReached {
				t.Errorf("got (%d steps, %q, %v), want (%d, %q, %v)", len(steps), resp, reached, tc.wantSteps, tc.wantResp, tc.wantReached)
			}
			if tc.wantSteps == 2 && (!steps[0].MockHit || steps[1].MockHit || steps[0].Output != "hit") {
				t.Errorf("steps = %+v", steps)
			}
		})
	}
}

func TestSanitizeIDAndInstanceIDCoverage(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "run"},
		{"   \t\n ", "run"},
		{"Run_01-Prod", "run_01-prod"},
		{"../../etc/passwd", "------etc-passwd"},
		{"a/b:c d", "a-b-c-d"},
		{"run\x00name", "run-name"},
		{strings.Repeat("x", 60), strings.Repeat("x", 48)},
	}
	for _, tc := range cases {
		if got := sanitizeID(tc.in); got != tc.want {
			t.Errorf("sanitizeID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	id1 := newInstanceID("gvisor", "Eng/42")
	id2 := newInstanceID("gvisor", "Eng/42")
	if !strings.HasPrefix(id1, "gvisor-eng-42-") {
		t.Errorf("id1 = %q, want prefix gvisor-eng-42-", id1)
	}
	if id1 == id2 {
		t.Errorf("consecutive instance IDs collided: %q", id1)
	}
}

func TestNewJobKeyAndPresentsJobKeyCoverage(t *testing.T) {
	k1, err := newJobKey()
	if err != nil {
		t.Fatalf("newJobKey: %v", err)
	}
	k2, err := newJobKey()
	if err != nil {
		t.Fatalf("newJobKey second: %v", err)
	}
	if len(k1) != jobKeyLength || len(k2) != jobKeyLength {
		t.Fatalf("key lengths = (%d, %d), want %d", len(k1), len(k2), jobKeyLength)
	}
	if k1 == k2 {
		t.Fatalf("consecutive job keys collided: %q", k1)
	}

	makeBasic := func(prefix, raw string) http.Header {
		h := make(http.Header)
		h.Set("Proxy-Authorization", prefix+base64.StdEncoding.EncodeToString([]byte(raw)))
		return h
	}

	cases := []struct {
		name string
		hdr  http.Header
		key  string
		want bool
	}{
		{
			name: "valid canonical credential",
			hdr:  makeBasic("Basic ", jobKeyUser+":"+k1),
			key:  k1,
			want: true,
		},
		{
			name: "case-insensitive scheme accepted",
			hdr:  makeBasic("basic ", jobKeyUser+":"+k1),
			key:  k1,
			want: true,
		},
		{
			name: "empty username with valid key accepted",
			hdr:  makeBasic("Basic ", ":"+k1),
			key:  k1,
			want: true,
		},
		{
			name: "wrong key rejected",
			hdr:  makeBasic("Basic ", jobKeyUser+":"+k2),
			key:  k1,
			want: false,
		},
		{
			name: "short expected key fails closed even when matching",
			hdr:  makeBasic("Basic ", jobKeyUser+":short"),
			key:  "short",
			want: false,
		},
		{
			name: "overlong expected key fails closed",
			hdr:  makeBasic("Basic ", jobKeyUser+":"+k1+"00"),
			key:  k1 + "00",
			want: false,
		},
		{
			name: "missing header rejected",
			hdr:  make(http.Header),
			key:  k1,
			want: false,
		},
		{
			name: "non-Basic scheme rejected",
			hdr:  makeBasic("Bearer ", jobKeyUser+":"+k1),
			key:  k1,
			want: false,
		},
		{
			name: "invalid base64 rejected",
			hdr:  http.Header{"Proxy-Authorization": []string{"Basic !!!not-base64!!!"}},
			key:  k1,
			want: false,
		},
		{
			name: "decoded credential missing colon rejected",
			hdr:  makeBasic("Basic ", k1),
			key:  k1,
			want: false,
		},
		{
			name: "empty password rejected",
			hdr:  makeBasic("Basic ", jobKeyUser+":"),
			key:  k1,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := presentsJobKey(tc.hdr, tc.key); got != tc.want {
				t.Errorf("presentsJobKey() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEgressPolicyDenyAllCoverage(t *testing.T) {
	if !(EgressPolicy{}).denyAll() {
		t.Error("empty allowlist must report denyAll() == true")
	}
	p := EgressPolicy{Engagement: "t/r", Allow: []EgressRule{{Host: "agent.example.test", Ports: []int{443}}}}
	if p.denyAll() {
		t.Error("non-empty allowlist must report denyAll() == false")
	}
}
