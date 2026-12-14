// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type stubSSHConnMeta struct{ user string }

func (s stubSSHConnMeta) User() string          { return s.user }
func (s stubSSHConnMeta) SessionID() []byte     { return []byte("sid") }
func (s stubSSHConnMeta) ClientVersion() []byte { return []byte("SSH-2.0-test") }
func (s stubSSHConnMeta) ServerVersion() []byte { return []byte("SSH-2.0-olivares") }
func (s stubSSHConnMeta) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50000}
}
func (s stubSSHConnMeta) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2222}
}

// TestSFTPCredentialRevokedAndAuditedOnPersonRemoval proves that removing a person
// from their organization marks their issued SFTP SSH credentials revoked immediately
// (via closePerson) AND refuses any subsequent SSH public-key handshake while recording
// sessions.sftp.refused on the tenant audit ledger.
func TestSFTPCredentialRevokedAndAuditedOnPersonRemoval(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	f.m.CommunicationAuthority = NewCommunicationRequestAuthority(f.authr, f.authz)

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	svc := &sftpService{
		m: f.m, signer: hostSigner, ln: ln,
		creds: map[string]*sftpCredential{}, open: map[*sftpSession]struct{}{},
	}
	f.m.sftp.Store(svc)

	admin := f.adminLogin()
	tenant := f.createOrg(admin, "sftp-offboard")
	annTok := f.member(t, admin, tenant, "ann.sftp@test.io", model.ID(""))
	annP, err := f.authr.Authenticate(context.Background(), annTok)
	if err != nil {
		t.Fatal(err)
	}

	got := f.do("GET", "/v1/m/sessions/workspaces", annTok, tenantHdr(tenant))
	items, _ := got.body["items"].([]any)
	if got.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("list personal folder = %d %s", got.code, got.raw)
	}
	wsRef := items[0].(map[string]any)["workspace_ref"].(string)

	issued := f.do("POST", "/v1/m/sessions/workspaces/"+wsRef+"/sftp", annTok, tenantHdr(tenant))
	privPEM, _ := issued.body["private_key"].(string)
	if issued.code != http.StatusCreated || !strings.Contains(privPEM, "PRIVATE KEY") {
		t.Fatalf("POST /sftp = %d %s, want 201 with private key", issued.code, issued.raw)
	}
	signer, err := ssh.ParsePrivateKey([]byte(privPEM))
	if err != nil {
		t.Fatal(err)
	}

	// Before removal, PublicKeyCallback admits the key.
	cfg := svc.config()
	if perms, err := cfg.PublicKeyCallback(stubSSHConnMeta{user: sftpUser}, signer.PublicKey()); err != nil || perms == nil {
		t.Fatalf("pre-removal PublicKeyCallback = (%v, %v), want admitted", perms, err)
	}

	// Remove Ann from the organization: PublicKeyCallback MUST refuse immediately
	// even before the retirement pass runs, and record sessions.sftp.refused.
	adminP, err := f.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.authr.RemoveMember(context.Background(), adminP, tenant, annP.UserID); err != nil {
		t.Fatal(err)
	}

	// Subsequent SSH handshake with the previously issued key is refused AND recorded.
	if perms, err := cfg.PublicKeyCallback(stubSSHConnMeta{user: sftpUser}, signer.PublicKey()); err == nil || perms != nil {
		t.Fatalf("post-removal PublicKeyCallback = (%v, %v), want refusal", perms, err)
	}

	refused := 0
	if err := f.st.View(context.Background(), tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			if ev.Action == "sessions.sftp.refused" {
				refused++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if refused == 0 {
		t.Errorf("post-removal SFTP refusal wrote 0 sessions.sftp.refused audit events, want >= 1")
	}
}
