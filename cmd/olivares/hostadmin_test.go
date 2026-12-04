// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/secure"
)

// spoolHost is a host tree for the spool: /etc/group with an empty wheel, /etc/olivares-appliance,
// and the spool directory the product unit's drop-in makes.
func spoolHost(t *testing.T) (*hostAdminSpool, string) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"etc/olivares-appliance", strings.TrimPrefix(secure.HostAdminSpoolDir, "/")} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeGroup(t, root, "")
	writePasswd(t, root, "")
	return &hostAdminSpool{root: root, poll: 5 * time.Millisecond, timeout: 2 * time.Second}, root
}

func writeGroup(t *testing.T, root, wheel string) {
	t.Helper()
	group := "root:x:0:\nwheel:x:10:" + wheel + "\nusers:x:100:\n"
	if err := os.WriteFile(filepath.Join(root, "etc/group"), []byte(group), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePasswd writes the account file: root, the product's account, and the extra lines given.
func writePasswd(t *testing.T, root, extra string) {
	t.Helper()
	passwd := "root:x:0:0:root:/root:/bin/bash\nolivares:x:990:990::/var/lib/olivares:/sbin/nologin\n" + extra
	if err := os.WriteFile(filepath.Join(root, "etc/passwd"), []byte(passwd), 0o644); err != nil {
		t.Fatal(err)
	}
}

// helperOnce plays the root helper once: it reads the request, when accept is true adds the
// account to wheel and closes the path, and then removes the request, as olivares-host-admin does.
func helperOnce(t *testing.T, root string, accept bool) <-chan api.HostAdminRequest {
	t.Helper()
	got := make(chan api.HostAdminRequest, 1)
	request := filepath.Join(root, secure.HostAdminSpoolDir, secure.HostAdminRequestFile)
	go func() {
		for range 400 {
			data, err := os.ReadFile(request)
			if err != nil {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			var req api.HostAdminRequest
			_ = json.Unmarshal(data, &req)
			if accept {
				group := "root:x:0:\nwheel:x:10:" + req.Account + "\nusers:x:100:\n"
				_ = os.WriteFile(filepath.Join(root, "etc/group"), []byte(group), 0o644)
				_ = os.WriteFile(filepath.Join(root, secure.HostAdminClosedMarker), []byte(req.Account+"\n"), 0o644)
			}
			// Last, as olivares-host-admin: the engine measures once the request is gone.
			_ = os.Remove(request)
			got <- req
			return
		}
		close(got)
	}()
	return got
}

func TestHostAdminSpool_StateFollowsTheHost(t *testing.T) {
	h, root := spoolHost(t)
	ctx := context.Background()
	if s, err := h.State(ctx); err != nil || s != api.HostAdminOpen {
		t.Fatalf("fresh host: %s %v, want open", s, err)
	}
	writeGroup(t, root, "seeded")
	if s, _ := h.State(ctx); s != api.HostAdminExists {
		t.Fatalf("wheel has a member: %s, want admin_exists", s)
	}
	writeGroup(t, root, "")
	// An account whose primary group is wheel is an administrator too (found in review).
	writePasswd(t, root, "alice:x:1000:10::/home/alice:/bin/bash\n")
	if s, err := h.State(ctx); err != nil || s != api.HostAdminExists {
		t.Fatalf("alice has wheel as her primary group: %s %v, want admin_exists", s, err)
	}
	writePasswd(t, root, "")
	writeGroup(t, root, "")
	if err := os.WriteFile(filepath.Join(root, secure.HostAdminClosedMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Closed for good: even with wheel empty again (the account removed from it), the path stays shut.
	if s, _ := h.State(ctx); s != api.HostAdminClosed {
		t.Fatalf("after the marker: %s, want closed", s)
	}

	other, otherRoot := spoolHost(t)
	if err := os.Remove(filepath.Join(otherRoot, secure.HostAdminSpoolDir)); err != nil {
		t.Fatal(err)
	}
	if s, _ := other.State(ctx); s != api.HostAdminUnavailable {
		t.Fatalf("no spool directory: %s, want unavailable", s)
	}
}

func TestHostAdminSpool_HandsOverOnlyTheHashAndMeasuresTheAccount(t *testing.T) {
	h, root := spoolHost(t)
	hash := "$6$rounds=100000$" + strings.Repeat("a", 16) + "$" + strings.Repeat("b", 86)
	got := helperOnce(t, root, true)
	if err := h.Create(context.Background(), api.HostAdminRequest{Account: "ana", PasswordHash: hash, SetupToken: "olst_t"}); err != nil {
		t.Fatal(err)
	}
	req := <-got
	if req.Account != "ana" || req.PasswordHash != hash || req.SetupToken != "olst_t" {
		t.Fatalf("the helper got %+v", req)
	}
	if _, err := os.Lstat(filepath.Join(root, secure.HostAdminSpoolDir, secure.HostAdminRequestFile+".new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the staging file was left behind")
	}
}

func TestHostAdminSpool_ARefusalIsAnError(t *testing.T) {
	h, root := spoolHost(t)
	helperOnce(t, root, false)
	if err := h.Create(context.Background(), api.HostAdminRequest{Account: "ana"}); err == nil {
		t.Fatal("a refused request was reported as created")
	}
}

func TestHostAdminSpool_BusyAndTimeout(t *testing.T) {
	h, root := spoolHost(t)
	request := filepath.Join(root, secure.HostAdminSpoolDir, secure.HostAdminRequestFile)
	if err := os.WriteFile(request, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.Create(context.Background(), api.HostAdminRequest{Account: "ana"}); !errors.Is(err, api.ErrHostAdminBusy) {
		t.Fatalf("a pending request: %v, want busy", err)
	}
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	h.timeout = 30 * time.Millisecond
	if err := h.Create(context.Background(), api.HostAdminRequest{Account: "ana"}); err == nil {
		t.Fatal("no helper, yet created")
	}
	if _, err := os.Lstat(request); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a request nobody took was left for a late helper")
	}
}
