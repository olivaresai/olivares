// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/sessions"
)

const folderRemoteCanary = "folder-remote-credential-canary-7171"

// fakeFolderRemotes is the sessions module's side of a folder's remote.
type fakeFolderRemotes struct {
	remotes map[model.ID]sessions.FolderRemote
	opens   int
}

func (f *fakeFolderRemotes) FolderRemoteOf(_ context.Context, _ model.TenantID, folder model.ID) (sessions.FolderRemote, error) {
	r, ok := f.remotes[folder]
	if !ok {
		return sessions.FolderRemote{}, store.ErrNotFound
	}
	return r, nil
}

func (f *fakeFolderRemotes) OpenFolderRemoteCredential(_ context.Context, _ model.TenantID, folder model.ID) ([]byte, error) {
	r, ok := f.remotes[folder]
	if !ok {
		return nil, store.ErrNotFound
	}
	f.opens++
	if r.Kind == "git" {
		// A plain Git server's credential is <user>:<token>, as the remote's PUT requires.
		return []byte("bot:" + folderRemoteCanary), nil
	}
	return []byte(folderRemoteCanary), nil
}

// A folder's remote resolves as the target kind of its server binds a roster row, with
// the folder's own token: GitHub (github.com and an enterprise server), GitLab, Gitea,
// Forgejo, and a plain Git server that takes only the push. Its host opens with the
// folder's credential, read once for that publication; a remote set again since the
// publication was admitted refuses.
func TestAFoldersRemoteOpensTheHostOfItsServerWithItsOwnCredential(t *testing.T) {
	ctx := context.Background()
	c, secrets, _ := newTestGitpublishCustody(t)
	folders := &fakeFolderRemotes{remotes: map[model.ID]sessions.FolderRemote{}}
	c.folders = folders
	// A plain Git remote opens through the closed executor, as in production.
	plain, _, _ := newPlainCustody(t, map[string]string{
		gp.PublicationRemoteKey: "https://plain.brezo.test/acme/other.git", gp.PublicationCredentialKey: "store:git-host/plain",
	})
	c.exec = plain.exec
	resolveFolderRemotes(t, map[string]string{"plain.brezo.test": "203.0.113.7"})
	for _, tc := range []struct {
		kind, remote, push string
		pulls              bool
	}{
		{"github", "https://github.com/acme/widgets.git", "https://github.com/acme/widgets.git", true},
		{"github", "https://ghe.brezo.test/acme/widgets.git", "https://ghe.brezo.test/acme/widgets.git", true},
		{"gitlab", "https://gitlab.brezo.test/acme/widgets.git", "https://gitlab.brezo.test/acme/widgets.git", true},
		{"gitea", "https://git.brezo.test/acme/widgets.git", "https://git.brezo.test/acme/widgets.git", true},
		{"forgejo", "https://forge.brezo.test/acme/widgets.git", "https://forge.brezo.test/acme/widgets.git", true},
		{"git", "https://plain.brezo.test/acme/widgets.git", "https://plain.brezo.test/acme/widgets.git", false},
	} {
		t.Run(tc.kind+" "+tc.remote, func(t *testing.T) {
			folder := model.NewID()
			host := strings.Split(strings.TrimPrefix(tc.remote, "https://"), "/")[0]
			remote := sessions.FolderRemote{Ref: "ws-" + folder.String(), ResourceID: folder, Remote: tc.remote, Kind: tc.kind, Base: "main",
				Host: host, Owner: "acme", Name: "widgets", SetAt: "2026-11-19T10:00:00Z"}
			folders.remotes[folder] = remote
			binding := gitpublish.FolderBinding(folder)
			cb, err := c.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, binding)
			if err != nil || cb.Host != tc.kind || cb.ID != binding || len(cb.AllowedOwners) != 1 {
				t.Fatalf("credential binding = %+v, %v", cb, err)
			}
			rb, err := c.RepositoryBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, binding)
			// A plain Git remote's repository is its path, .git included.
			if err != nil || rb.Owner != "acme" || strings.TrimSuffix(rb.Name, ".git") != "widgets" || rb.ID != binding {
				t.Fatalf("repository binding = %+v, %v", rb, err)
			}
			before := folders.opens
			h, err := c.OpenHost(ctx, gitpublishTestTenant, cb, rb)
			if err != nil {
				t.Fatalf("opening the folder's host: %v", err)
			}
			if folders.opens != before+1 || len(secrets.reads) != 0 {
				t.Fatalf("the folder's credential was read %d times and the roster's %d, want once and never", folders.opens-before, len(secrets.reads))
			}
			if got := gp.TargetCapabilitiesFor(tc.kind).Supports(gp.EffectPullRequest, ""); got != tc.pulls {
				t.Fatalf("pull requests on %s = %v, want %v", tc.kind, got, tc.pulls)
			}
			if tc.kind != "github" {
				url, _, _ := h.PushTarget(gp.NewToken(gp.NewSecret(folderRemoteCanary)))
				if url != tc.push {
					t.Fatalf("push target = %q, want %q", url, tc.push)
				}
			}
			// Set again (another credential, another time): what was admitted no longer opens.
			remote.SetAt = "2026-11-19T11:00:00Z"
			folders.remotes[folder] = remote
			if _, err := c.OpenHost(ctx, gitpublishTestTenant, cb, rb); !errors.Is(err, errGitpublishBindingChanged) {
				t.Fatalf("a remote set again since admission = %v, want the binding-changed refusal", err)
			}
		})
	}
	// A folder with no remote, or a binding naming none, is not approved.
	if _, err := c.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, gitpublish.FolderBinding(model.NewID())); !errors.Is(err, gitpublish.ErrBindingNotApproved) {
		t.Fatalf("a folder with no remote = %v, want ErrBindingNotApproved", err)
	}
	c.folders = nil
	if _, err := c.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, gitpublish.FolderBinding(model.NewID())); !errors.Is(err, gitpublish.ErrBindingNotApproved) {
		t.Fatalf("a folder binding with no folder reader = %v, want ErrBindingNotApproved", err)
	}
}

// resolveFolderRemotes makes each named host resolve to its address for the test; any
// other host does not resolve.
func resolveFolderRemotes(t *testing.T, hosts map[string]string) {
	t.Helper()
	prev := folderRemoteLookup
	folderRemoteLookup = func(_ context.Context, host string) ([]net.IPAddr, error) {
		addr, ok := hosts[host]
		if !ok {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return []net.IPAddr{{IP: net.ParseIP(addr)}}, nil
	}
	t.Cleanup(func() { folderRemoteLookup = prev })
}

// A plain Git push dials through the git binary, not the adapter's client that refuses
// loopback and link-local peers: a plain Git remote whose host resolves
// to this machine, a link-local or unspecified address, or to nothing, refuses before
// its credential is read; a LAN forge opens.
func TestAPlainGitRemoteOnThisMachineRefusesItsPush(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newTestGitpublishCustody(t)
	folders := &fakeFolderRemotes{remotes: map[model.ID]sessions.FolderRemote{}}
	c.folders = folders
	plain, _, _ := newPlainCustody(t, map[string]string{
		gp.PublicationRemoteKey: "https://plain.brezo.test/acme/other.git", gp.PublicationCredentialKey: "store:git-host/plain",
	})
	c.exec = plain.exec
	resolveFolderRemotes(t, map[string]string{
		"loop.brezo.test": "127.0.0.1", "loop6.brezo.test": "::1", "meta.brezo.test": "169.254.169.254",
		"any.brezo.test": "0.0.0.0", "lan.brezo.test": "10.20.0.4",
	})
	for _, tc := range []struct {
		host  string
		opens bool
	}{
		{"loop.brezo.test", false}, {"loop6.brezo.test", false}, {"meta.brezo.test", false},
		{"any.brezo.test", false}, {"gone.brezo.test", false}, {"lan.brezo.test", true},
	} {
		t.Run(tc.host, func(t *testing.T) {
			folder := model.NewID()
			folders.remotes[folder] = sessions.FolderRemote{Ref: "ws-" + folder.String(), ResourceID: folder,
				Remote: "https://" + tc.host + "/acme/widgets.git", Kind: "git", Base: "main",
				Host: tc.host, Owner: "acme", Name: "widgets", SetAt: "2026-11-19T10:00:00Z"}
			binding := gitpublish.FolderBinding(folder)
			cb, err := c.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, binding)
			if err != nil {
				t.Fatal(err)
			}
			rb, err := c.RepositoryBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, binding)
			if err != nil {
				t.Fatal(err)
			}
			before := folders.opens
			_, err = c.OpenHost(ctx, gitpublishTestTenant, cb, rb)
			if tc.opens {
				if err != nil || folders.opens != before+1 {
					t.Fatalf("a LAN forge = %v, credential read %d times", err, folders.opens-before)
				}
				return
			}
			if !errors.Is(err, gitpublish.ErrBindingNotApproved) || folders.opens != before {
				t.Fatalf("a remote on %s = %v, credential read %d times; want refused before the credential", tc.host, err, folders.opens-before)
			}
		})
	}
}

// TestAFoldersRemoteBindsNoNetwork: a folder's remote is where its
// Changes publish, never a network destination. The approved remotes a session of the
// workspace is given leave every folder's target out, and handing them reads no secret;
// an administrator's target keeps its place.
func TestAFoldersRemoteBindsNoNetwork(t *testing.T) {
	ctx := context.Background()
	forge := gitpublishTestSource("fg", "forgejo", map[string]string{
		"api_base": "https://git.example.com", "owner": "acme",
		gp.PublicationRepositoriesKey: "acme/widgets", gp.PublicationCredentialKey: "store:git-host/forge-token",
	})
	c, secrets, _ := newTestGitpublishCustody(t, forge)
	folder := model.NewID()
	folders := &fakeFolderRemotes{remotes: map[model.ID]sessions.FolderRemote{folder: {ResourceID: folder,
		Remote: "https://code.brezo.test/team/app.git", Kind: "gitea", Base: "main", Host: "code.brezo.test", Owner: "team", Name: "app"}}}
	c.folders = folders
	remotes, err := gitpublishSessionRemotes{targets: workspaceTargets{
		{RepositoryBinding: "fg:acme/widgets"},
		{ID: folder, Folder: folder, CredentialBinding: gitpublish.FolderBinding(folder), RepositoryBinding: gitpublish.FolderBinding(folder)},
	}, custody: c}.ApprovedRemotes(ctx, gitpublishTestTenant, gitpublishTestWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range remotes {
		if strings.Contains(r, "code.brezo.test") {
			t.Fatalf("a folder's remote became a session's network destination: %v", remotes)
		}
	}
	if len(remotes) != 1 || !strings.Contains(remotes[0], "git.example.com") {
		t.Fatalf("approved remotes = %v, want the administrator's target only", remotes)
	}
	if folders.opens != 0 || len(secrets.reads) != 0 {
		t.Fatal("handing a session its approved remotes read a credential")
	}
}

// A folder's target follows its remote: set, it is kept in the folder's department or
// else the organization's default workspace, by the registrar; removed, it is withdrawn.
func TestTheFolderRemoteHookKeepsTheFoldersTarget(t *testing.T) {
	rec := &recordingFolderTargets{}
	department := model.NewID()
	hook := folderRemoteTargets(rec, nil)
	folder := model.NewID()
	if err := hook(context.Background(), gitpublishTestTenant, folder, &sessions.FolderRemote{Ref: "ws-app", Department: department, Base: "develop"}, auth.Principal{Kind: auth.KindUser, UserID: "0193a3c4-1111-7000-8000-000000007171"}); err != nil {
		t.Fatal(err)
	}
	if len(rec.set) != 1 || rec.set[0].Folder != folder || rec.set[0].Workspace != department || rec.set[0].Base != "develop" || rec.set[0].Ref != "ws-app" || rec.set[0].Actor == "" {
		t.Fatalf("set = %+v", rec.set)
	}
	if err := hook(context.Background(), gitpublishTestTenant, folder, nil, auth.Principal{Kind: auth.KindUser, UserID: "0193a3c4-1111-7000-8000-000000007171"}); err != nil || len(rec.removed) != 1 || rec.removed[0] != folder {
		t.Fatalf("removed = %v, %v", rec.removed, err)
	}
}

type recordingFolderTargets struct {
	set     []gitpublish.FolderTarget
	removed []model.ID
}

func (r *recordingFolderTargets) SetFolderTarget(_ context.Context, _ model.TenantID, ft gitpublish.FolderTarget) (gitpublish.Target, error) {
	r.set = append(r.set, ft)
	return gitpublish.Target{ID: ft.Folder, Folder: ft.Folder}, nil
}

func (r *recordingFolderTargets) RemoveFolderTarget(_ context.Context, _ model.TenantID, folder model.ID, _, _ string) error {
	r.removed = append(r.removed, folder)
	return nil
}

// The approval of a publication to a folder's remote is the session's request: the gate
// passes the session to the approval bridge.
func TestShipGateAsksAFolderPublicationAsItsSession(t *testing.T) {
	bridge := &fakeShipBridge{status: nbPending, ref: "a1"}
	g := shipGate{policy: fakeShipPolicy{}, bridge: bridge}
	d, err := g.Authorize(context.Background(), gitpublishTestTenant, gitpublish.GateRequest{Action: "gitpublish.push", SubjectKind: gitpublish.FolderGateSubject,
		SubjectRef: "f1", PlanHash: "p", RequestedBy: "user:ivan", ConsumerID: "op-1", RequireApproval: true, SessionRef: "run-7"})
	if err != nil || d.State != gitpublish.GatePending || bridge.gated != 1 || bridge.change.SessionRef != "run-7" || bridge.requestedBy != "user:ivan" {
		t.Fatalf("decision %+v %v, bridge asked %d with session %q by %q", d, err, bridge.gated, bridge.change.SessionRef, bridge.requestedBy)
	}
}
