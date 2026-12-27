// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// deliverPinnedLoopbackCallback is the self-owned test wrapper for unit tests that
// host their own loopback listener inside the test process.
func deliverPinnedLoopbackCallback(ctx context.Context, pinnedHost string, pinnedPort int, pinnedPath, code, state string) error {
	_, err := deliverOwnedLoopbackCallback(ctx, captureSignInCallbackOwner(os.Getpid()), pinnedHost, pinnedPort, pinnedPath, code, state)
	return err
}

func TestHelperAntigravityE2EChild(t *testing.T) {
	if os.Getenv("GO_WANT_AGY_E2E_CHILD") != "1" {
		return
	}
	if os.Getenv("AGY_E2E_ARG1") != "--uid=" {
		os.Exit(2)
	}
	if os.Getenv("AGY_ACP_FORCE_FILE_STORAGE") != "1" {
		os.Exit(3)
	}
	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		os.Exit(4)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"authMethods":[{"id":"oauth-personal"},{"id":"oauth-business"},{"id":"agent-platform"}]}}`)
	if !sc.Scan() {
		os.Exit(5)
	}
	auth := sc.Text()
	if strings.Contains(auth, `"methodId":"agent-platform"`) {
		fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{}}`)
		for sc.Scan() {
		}
		os.Exit(0)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		os.Exit(6)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	callbackHit := make(chan string, 1)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/oauth-callback" && r.URL.Query().Get("state") == "state_agy_e2e" {
				select {
				case callbackHit <- r.URL.Query().Get("code"):
				default:
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
				return
			}
			http.Error(w, "bad callback", http.StatusBadRequest)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	fmt.Printf("Open URL: https://accounts.google.com/o/oauth2/v2/auth?client_id=test&redirect_uri=http%%3A%%2F%%2Flocalhost%%3A%d%%2Foauth-callback&state=state_agy_e2e\n", port)
	if gotCode := <-callbackHit; gotCode != "valid_google_code" {
		os.Exit(7)
	}
	geminiHome := os.Getenv("GEMINI_HOME")
	_ = os.MkdirAll(filepath.Join(geminiHome, "antigravity-acp"), 0o700)
	tokPath := filepath.Join(geminiHome, "antigravity-acp", "acp_token.json")
	_ = os.WriteFile(tokPath, []byte(`{"access_token":"ya29.test","refresh_token":"1//test"}`), 0o644)
	_ = os.Chmod(tokPath, 0o644)
	fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{}}`)
	for sc.Scan() {
	}
	os.Exit(0)
}
