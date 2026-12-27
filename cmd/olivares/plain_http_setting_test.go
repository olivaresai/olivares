// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Plain HTTP behind a proxy that terminates TLS, chosen by a setting (olivaresai/olivares).

package main

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// TLS stays on unless the setting says true and names the proxy's https:// address, and --insecure given on the command
// line decides in its place.
func TestPlainHTTPBehindAProxyIsAChoice(t *testing.T) {
	const address = "https://olivares.example.com"
	for _, tc := range []struct {
		name          string
		setting       string
		publicURL     string
		insecureGiven bool
		plain         bool
		refusal       string
	}{
		{name: "not set"},
		{name: "empty, as Compose passes it", setting: " ", publicURL: address},
		{name: "false", setting: "false", publicURL: address},
		{name: "true, with the proxy's address", setting: "true", publicURL: address, plain: true},
		{name: "--insecure decides", setting: "true", publicURL: address, insecureGiven: true},
		{name: "true, with no address", setting: "true", refusal: publicURLEnv},
		{name: "true, with an http:// address", setting: "true", publicURL: "http://olivares.example.com", refusal: publicURLEnv},
		{name: "neither true nor false", setting: "traefik", publicURL: address, refusal: "true or false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opts serveOptions
			err := opts.readPlainHTTPBehindProxy(tc.insecureGiven, envOf(map[string]string{
				envPlainHTTPBehindProxy: tc.setting, publicURLEnv: tc.publicURL,
			}))
			if opts.insecure != tc.plain || opts.insecureAllowPublic != tc.plain {
				t.Errorf("insecure=%t allow-public-bind=%t, want both %t", opts.insecure, opts.insecureAllowPublic, tc.plain)
			}
			if tc.refusal == "" {
				if err != nil {
					t.Errorf("refused: %v", err)
				}
				return
			}
			if exitcode.From(err) != exitcode.Refused || !strings.Contains(err.Error(), envPlainHTTPBehindProxy) || !strings.Contains(err.Error(), tc.refusal) {
				t.Errorf("exit %d, %v; want exit %d naming %s and %q", exitcode.From(err), err, exitcode.Refused, envPlainHTTPBehindProxy, tc.refusal)
			}
		})
	}
}

// The setting reaches serve as a container runs it: every interface, no flag. The server answers plain HTTP, and the
// panel shows the proxy's address and says what this port must never do. Without the address nothing is created.
func TestServeSpeaksPlainHTTPToItsProxy(t *testing.T) {
	const address = "https://olivares.example.com"
	t.Setenv(envPlainHTTPBehindProxy, "true")
	everyInterface := func() string { return fmt.Sprintf("0.0.0.0:%d", freeLoopbackPort(t)) }

	t.Setenv(publicURLEnv, "")
	untouched := t.TempDir()
	refused := newServeCmd()
	refused.SetOut(&bytes.Buffer{})
	refused.SetErr(&bytes.Buffer{})
	refused.SetArgs([]string{"--data-dir", untouched, "--listen", everyInterface(), "--grpc-listen", everyInterface()})
	if err := refused.Execute(); exitcode.From(err) != exitcode.Refused {
		t.Errorf("serve without the proxy's address ended with exit %d (%v), want %d", exitcode.From(err), err, exitcode.Refused)
	}
	if entries, err := os.ReadDir(untouched); err != nil || len(entries) != 0 {
		t.Errorf("the refusal left %d entries in the data directory (err %v)", len(entries), err)
	}

	t.Setenv(publicURLEnv, address)
	dir := t.TempDir()
	panel := runEngineCommand(t, newServeCmd(), regexp.MustCompile(`(?m)^={24}$`),
		"--data-dir", dir, "--listen", everyInterface(), "--grpc-listen", everyInterface())
	for _, want := range []string{"Console:  " + address + "\n", "PLAIN HTTP to the proxy", "Never publish this port"} {
		if !strings.Contains(panel, want) {
			t.Errorf("the setup panel does not say %q", want)
		}
	}
	if strings.Contains(panel, "loopback development only") {
		t.Error("the setup panel calls a server behind a proxy a development server")
	}

	opts := serveOptions{listen: everyInterface(), grpcListen: everyInterface(), dataDir: dir, engine: "sqlite"}
	if err := opts.readPlainHTTPBehindProxy(false, osGetenv); err != nil {
		t.Fatal(err)
	}
	if res := runBindAnnounce(t, opts, &bindAnnounceBuffer{}, serveAnnounce(opts.insecure), nil); res.err != nil || !res.answered {
		t.Errorf("the server did not answer plain HTTP: answered=%t err=%v", res.answered, res.err)
	}
}

// The warning of a plain listener says what is true of it: development on loopback, a port never to publish elsewhere.
func TestPlaintextWarningNamesTheProxy(t *testing.T) {
	var log bytes.Buffer
	warnPlaintext(slog.New(slog.NewTextHandler(&log, nil)), nil, &http.Server{Addr: "127.0.0.1:8443"}, &http.Server{Addr: ":8443"})
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "never expose beyond localhost") || !strings.Contains(lines[1], "never publish this port") {
		t.Errorf("the warnings are:\n%s", log.String())
	}
}
