// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

func TestNewJobKeyP18(t *testing.T) {
	t.Parallel()

	k1, err := newJobKey()
	if err != nil {
		t.Fatalf("newJobKey #1: %v", err)
	}
	k2, err := newJobKey()
	if err != nil {
		t.Fatalf("newJobKey #2: %v", err)
	}
	if len(k1) != jobKeyLength || len(k2) != jobKeyLength {
		t.Fatalf("key lengths = (%d, %d), want %d", len(k1), len(k2), jobKeyLength)
	}
	if _, err := hex.DecodeString(k1); err != nil {
		t.Fatalf("key #1 is not valid hex: %v", err)
	}
	if k1 == k2 {
		t.Fatalf("two generated job keys collided")
	}
}

func TestPresentsJobKeyP18(t *testing.T) {
	t.Parallel()

	validKey := strings.Repeat("ab", jobKeyLength/2)
	wrongKey := strings.Repeat("cd", jobKeyLength/2)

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
			name: "valid Basic credential with sandbox user",
			hdr:  makeBasic("Basic ", jobKeyUser+":"+validKey),
			key:  validKey,
			want: true,
		},
		{
			name: "case-insensitive scheme and arbitrary user",
			hdr:  makeBasic("bAsIc ", "anyuser:"+validKey),
			key:  validKey,
			want: true,
		},
		{
			name: "empty username with valid password",
			hdr:  makeBasic("Basic ", ":"+validKey),
			key:  validKey,
			want: true,
		},
		{
			name: "wrong password rejected",
			hdr:  makeBasic("Basic ", jobKeyUser+":"+wrongKey),
			key:  validKey,
			want: false,
		},
		{
			name: "missing Proxy-Authorization header",
			hdr:  make(http.Header),
			key:  validKey,
			want: false,
		},
		{
			name: "non-Basic scheme rejected",
			hdr:  makeBasic("Bearer ", jobKeyUser+":"+validKey),
			key:  validKey,
			want: false,
		},
		{
			name: "malformed base64 rejected",
			hdr:  http.Header{"Proxy-Authorization": []string{"Basic !!!not-base64!!!"}},
			key:  validKey,
			want: false,
		},
		{
			name: "decoded credential without colon rejected",
			hdr:  makeBasic("Basic ", validKey),
			key:  validKey,
			want: false,
		},
		{
			name: "short expected key admits nobody",
			hdr:  makeBasic("Basic ", jobKeyUser+":short"),
			key:  "short",
			want: false,
		},
		{
			name: "empty expected key admits nobody",
			hdr:  makeBasic("Basic ", jobKeyUser+":"),
			key:  "",
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := presentsJobKey(tc.hdr, tc.key); got != tc.want {
				t.Fatalf("presentsJobKey = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEgressPolicyDenyAllAndSentinelsP18(t *testing.T) {
	t.Parallel()

	if !(EgressPolicy{Engagement: "t/r"}).denyAll() {
		t.Fatalf("empty allowlist must report denyAll() == true")
	}
	if (EgressPolicy{Engagement: "t/r", Allow: []EgressRule{{Host: "example.invalid", Ports: []int{443}}}}).denyAll() {
		t.Fatalf("non-empty allowlist must report denyAll() == false")
	}

	sentinels := []error{ErrNoIsolation, ErrEgressDenied, ErrDestroyUnverified, ErrNoTarget}
	for i, err := range sentinels {
		if err == nil || !strings.HasPrefix(err.Error(), "sandboxrt:") {
			t.Fatalf("sentinel[%d] = %v, want non-nil with sandboxrt: prefix", i, err)
		}
	}
	if !strings.Contains(keylessAnswer, "407 Proxy Authentication Required") {
		t.Fatalf("keylessAnswer missing 407 status line: %q", keylessAnswer)
	}
}
