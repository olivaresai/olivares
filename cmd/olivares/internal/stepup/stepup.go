// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package stepup sends the requests of the tests that make a stepped-up administrative write against a running engine.
//
// A step-up gate that cannot read the step-up policy within its bound answers 503 policy_unavailable with a
// Retry-After, and changes nothing; the same request may then succeed (core/auth, stepUpReadTimeout). A -race engine on
// a loaded host meets that bound. That answer, and only it, is sent again after the Retry-After the server gives, Tries
// times in all; any other answer is returned at once, and a policy that never reads fails the test with its 503.
package stepup

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// Tries is how many times a request is sent in all while its answer is 503 policy_unavailable.
const Tries = 3

// AskedAgain begins the line a test logs each time it sends a request again. The battery counts these lines for each
// test and run and shows the count in its summary, so a retry that happened is seen when the test passes.
const AskedAgain = "ASKED AGAIN:"

// Send sends req with client and returns the status and body of the answer the test judges. A request with a body is
// sent again only if net/http can make the body again (http.NewRequest does for a bytes or strings reader).
func Send(t testing.TB, client *http.Client, req *http.Request) (int, []byte) {
	t.Helper()
	for try := 1; ; try++ {
		code, retryAfter, body := send(t, client, req)
		if code != http.StatusServiceUnavailable || !policyUnavailable(body) {
			return code, body
		}
		wait, err := strconv.Atoi(retryAfter)
		switch {
		case try == Tries:
			t.Fatalf("%s %s = 503 %s, %d times: the step-up policy was never read", req.Method, req.URL.Path, body, Tries)
		case err != nil || wait < 0 || wait > 60:
			t.Fatalf("%s %s = 503 %s with Retry-After %q, want whole seconds up to 60", req.Method, req.URL.Path, body, retryAfter)
		case req.Body != nil && req.GetBody == nil:
			t.Fatalf("%s %s = 503 %s, and its body cannot be sent again", req.Method, req.URL.Path, body)
		}
		t.Logf("%s %s %s = 503 policy_unavailable; sending it again after its Retry-After of %ds (try %d of %d)",
			AskedAgain, req.Method, req.URL.Path, wait, try+1, Tries)
		time.Sleep(time.Duration(wait) * time.Second)
		next := req.Clone(req.Context())
		if req.GetBody != nil {
			if next.Body, err = req.GetBody(); err != nil {
				t.Fatalf("%s %s: its body cannot be sent again: %v", req.Method, req.URL.Path, err)
			}
		}
		req = next
	}
}

func send(t testing.TB, client *http.Client, req *http.Request) (int, string, []byte) {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s = %d, its body did not read: %v", req.Method, req.URL.Path, resp.StatusCode, err)
	}
	return resp.StatusCode, resp.Header.Get("Retry-After"), body
}

// policyUnavailable reports whether an error body is the step-up gate's «the policy could not be read» refusal.
func policyUnavailable(body []byte) bool {
	var answer struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &answer) == nil && answer.Error.Code == "policy_unavailable"
}
