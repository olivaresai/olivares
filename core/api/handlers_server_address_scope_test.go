// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// A declared IP address is compared as an address with the addresses the local authority
// permits (each exactly one, /32 or /128), not as text: an IPv6 address written in another
// form is the same address, and a DNS name never covers an IP address by its suffix.
func TestTheDeclaredIPAddressIsComparedAsAnAddress(t *testing.T) {
	cases := []struct {
		declared string
		names    []string
		covered  bool
	}{
		{"https://192.0.2.7:8443", []string{"olivares.local", "192.0.2.7"}, true},
		{"https://192.0.2.8:8443", []string{"olivares.local", "192.0.2.7"}, false},
		{"https://[fd00:0:0:0::0007]:8443", []string{"fd00::7"}, true},
		{"https://[FD00::7]:8443", []string{"fd00::7"}, true},
		{"https://[fd00::8]:8443", []string{"fd00::7"}, false},
		// a permitted DNS name that is the tail of the address's text covers nothing
		{"https://10.1.2.3:8443", []string{"2.3"}, false},
		{"https://olivares.local:8443", []string{"olivares.local"}, true},
		{"https://ai.olivares.local:8443", []string{"olivares.local"}, true},
		{"https://olivares.example:8443", []string{"192.0.2.7"}, false},
	}
	for _, c := range cases {
		declared := c.declared
		s := &Server{serverAddress: func() (string, bool) { return declared, true }}
		if got := s.caCoversDeclaredHost(c.names); got != c.covered {
			t.Errorf("caCoversDeclaredHost(%q) with %v = %v, want %v", c.declared, c.names, got, c.covered)
		}
	}
}

// A body asks for a new authority only when it is one JSON document that says so. A second document
// or a stray bracket after it is no request, and a call without a body is the call from before the body.
func TestABodyThatIsNotOneDocumentAsksForNoNewAuthority(t *testing.T) {
	const ask = `{"new_authority":true,"reason":" a key was read ","later":1}`
	for body, want := range map[string]caReplaceRequest{
		ask:        {NewAuthority: true, Reason: "a key was read"},
		ask + "\n": {NewAuthority: true, Reason: "a key was read"},
		"":         {},
		ask + `{}`: {},
		ask + `}`:  {},
		ask[:20]:   {},
	} {
		r := httptest.NewRequest("POST", "/v1/server/ca/replace", strings.NewReader(body))
		if got := readCAReplaceRequest(httptest.NewRecorder(), r); got != want {
			t.Errorf("the body %q asks for %+v, want %+v", body, got, want)
		}
	}
}
