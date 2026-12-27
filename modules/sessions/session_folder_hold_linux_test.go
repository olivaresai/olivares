// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// noTick leaves the watch of a terminal and of an SFTP session no tick of its own within a
// test, so what ends one is the change that told it.
func noTick(t *testing.T) {
	t.Helper()
	old := sftpRecheckInterval
	sftpRecheckInterval = time.Hour
	t.Cleanup(func() { sftpRecheckInterval = old })
}

// A terminal open in a folder ends when its person's grant on the folder is revoked, not at
// the next tick of its watch, and a colleague's terminal in the same folder stays.
func TestRevokingAFolderGrantEndsTheTerminalsInItAtOnce(t *testing.T) {
	noTick(t)
	k := newFolderKill(t, license.EditionBusiness)
	WithConfinement([]string{t.TempDir()}, false)(k.f.m)
	k.f.m.UseAccountsRoot(t.TempDir())
	k.f.m.CommunicationAuthority = NewCommunicationRequestAuthority(k.f.authr, k.f.authz)
	open := func(token string) *terminal {
		t.Helper()
		p, err := k.f.authr.Authenticate(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		mc := api.ModuleContext{Tenant: k.tenant, Principal: p, Resource: auth.ResourceAttrs{Kind: "resource", ID: k.accounting.ResourceID.String()},
			Admission: func(ctx context.Context, q auth.Request) bool { return k.f.authz.Authorize(ctx, q).Allow }}
		term, err := k.f.m.startTerminal(context.Background(), k.tenant, k.accounting.WorkspaceRef, terminalWhoOf(mc), 24, 80)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.close("test") })
		go k.f.m.terminalWatch(term, mc)
		return term
	}
	elena, otto := open(k.elena), open(k.otto)

	k.revoke(k.elenaID, k.accounting, auth.RoleEditor)
	select {
	case <-elena.done():
		if got := elena.closeReason(); got != "access_revoked" {
			t.Errorf("her terminal ended as %q, want access_revoked", got)
		}
	case <-time.After(folderKillPrompt):
		t.Errorf("her terminal is still open %s after the revoke", folderKillPrompt)
	}
	select {
	case <-otto.done():
		t.Errorf("a colleague's terminal ended as %q", otto.closeReason())
	default:
	}
}

// An SFTP session open in a folder ends when a change took its person's right, not at the
// next tick of its watch.
func TestAChangeOfFolderRightsEndsAnSFTPSessionAtOnce(t *testing.T) {
	noTick(t)
	r := newSFTPRig(t)
	var revoked atomic.Bool
	key, _ := r.connect(r.person(func(auth.TrusteeRight) bool { return revoked.Load() }))
	client := r.command(key)
	in, err := client.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Process.Kill(); _ = client.Wait() })
	_, _ = fmt.Fprintln(in, "ls")
	waitFor(t, "the session to open", func() bool { return r.openSessions() == 1 })

	r.m.StopForLostFolders(t.Context(), r.tenant)
	if open := r.openSessions(); open != 1 {
		t.Fatalf("a change that left the right ended the session (%d open)", open)
	}
	revoked.Store(true)
	r.m.StopForLostFolders(t.Context(), r.tenant)
	waitFor(t, "the session to end", func() bool { return r.openSessions() == 0 })
}
