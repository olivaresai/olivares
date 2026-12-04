// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/sessions"
)

// gitpublishfolders.go is the custody of a registered folder's own remote:
// the bindings "folder:<id>" of the folder's target (modules/gitpublish
// folder_targets.go) resolve from the folder's record, which its registrar set, and its
// host opens with the folder's credential, sealed by the sessions module and read here
// for the one publication that uses it. It never enters a session.

// gitpublishFolderReader is the sessions module's side of a folder's remote.
type gitpublishFolderReader interface {
	FolderRemoteOf(ctx context.Context, tenant model.TenantID, folder model.ID) (sessions.FolderRemote, error)
	OpenFolderRemoteCredential(ctx context.Context, tenant model.TenantID, folder model.ID) ([]byte, error)
}

// folderSource is a folder's remote as a target row.
type folderSource struct {
	remote sessions.FolderRemote
	kind   gp.TargetKind
	row    gp.TargetRow
	path   string // the repository's path on its server: owner/name
}

// folderRemoteRow binds a folder's remote as the target kind of its server binds a
// roster row: the API base of the server, the one repository, its owner, and a token
// credential.
func folderRemoteRow(r sessions.FolderRemote) (folderSource, error) {
	kind, ok := gp.LookupTargetKind(r.Kind)
	if !ok || r.Host == "" || r.Owner == "" || r.Name == "" {
		return folderSource{}, gitpublish.ErrBindingNotApproved
	}
	path := r.Owner + "/" + r.Name
	cfg := map[string]string{
		gp.PublicationRepositoriesKey: path, gp.TokenCredentialKey: "true",
		"org": r.Owner, "group": r.Owner, "owner": r.Owner,
	}
	switch r.Kind {
	case "github":
		cfg["api_base"] = "https://" + r.Host + "/api/v3"
		if r.Host == "github.com" {
			cfg["api_base"] = "https://api.github.com"
		}
	case "git":
		cfg[gp.PublicationRemoteKey] = r.Remote
		u, err := url.Parse(r.Remote)
		if err != nil {
			return folderSource{}, gitpublish.ErrBindingNotApproved
		}
		path = strings.TrimPrefix(u.Path, "/")
	default: // gitlab, gitea, forgejo: the server's own origin
		cfg["api_base"] = "https://" + r.Host
	}
	row, err := kind.Bind(cfg)
	if err != nil {
		return folderSource{}, gitpublish.ErrBindingNotApproved
	}
	return folderSource{remote: r, kind: kind, row: row, path: path}, nil
}

// folderBindingVersion pins a folder's remote as it was set: a remote set again is a
// new version, so a publication approved for the old one does not use the new one.
func folderBindingVersion(r sessions.FolderRemote) int64 {
	sum := sha256.Sum256([]byte(r.Kind + "\x00" + r.Remote + "\x00" + r.Base + "\x00" + r.SetAt))
	return int64(binary.BigEndian.Uint64(sum[:8]) >> 1)
}

func (c *gitpublishCustody) folderSource(ctx context.Context, tenant model.TenantID, folder model.ID) (folderSource, error) {
	if c.folders == nil || folder.IsZero() {
		return folderSource{}, gitpublish.ErrBindingNotApproved
	}
	r, err := c.folders.FolderRemoteOf(ctx, tenant, folder)
	if errors.Is(err, store.ErrNotFound) {
		return folderSource{}, gitpublish.ErrBindingNotApproved
	}
	if err != nil {
		return folderSource{}, err
	}
	return folderRemoteRow(r)
}

func (c *gitpublishCustody) folderCredentialBinding(ctx context.Context, tenant model.TenantID, folder model.ID) (gitpublish.CredentialBinding, error) {
	src, err := c.folderSource(ctx, tenant, folder)
	if err != nil {
		return gitpublish.CredentialBinding{}, err
	}
	return gitpublish.CredentialBinding{ID: gitpublish.FolderBinding(folder), Version: folderBindingVersion(src.remote),
		Host: src.remote.Kind, AllowedOwners: []string{src.row.Owner()}}, nil
}

func (c *gitpublishCustody) folderRepositoryBinding(ctx context.Context, tenant model.TenantID, folder model.ID) (gitpublish.RepositoryBinding, folderSource, error) {
	src, err := c.folderSource(ctx, tenant, folder)
	if err != nil {
		return gitpublish.RepositoryBinding{}, src, err
	}
	repo, err := src.row.Repository(src.path)
	if err != nil {
		return gitpublish.RepositoryBinding{}, src, fmt.Errorf("%w: %w", gitpublish.ErrBindingNotApproved, err)
	}
	sum := sha256.Sum256([]byte(tenant.String() + "\x00folder\x00" + folder.String() + "\x00" + strings.ToLower(src.remote.Remote)))
	return gitpublish.RepositoryBinding{
		ID: gitpublish.FolderBinding(folder), Version: folderBindingVersion(src.remote),
		RepoID: repo.ID, Owner: repo.Owner, Name: repo.Name,
		LocalPath: filepath.Join(c.root, "folder-"+hex.EncodeToString(sum[:16])+".git"),
	}, src, nil
}

// openFolderHost opens the host of a folder's remote, after reading the remote again:
// a remote changed since the publication was admitted refuses, as a moved roster row does.
func (c *gitpublishCustody) openFolderHost(ctx context.Context, tenant model.TenantID, folder model.ID, cb gitpublish.CredentialBinding, rb gitpublish.RepositoryBinding) (gp.Host, error) {
	if cb.ID != gitpublish.FolderBinding(folder) || rb.ID != cb.ID {
		return nil, gitpublish.ErrBindingNotApproved
	}
	current, src, err := c.folderRepositoryBinding(ctx, tenant, folder)
	if err != nil {
		return nil, err
	}
	if current != rb || cb.Version != current.Version || cb.Host != src.remote.Kind {
		return nil, errGitpublishBindingChanged
	}
	// A plain Git push dials through the git binary, not the adapter's client that refuses
	// loopback and link-local peers. A person chooses this host, so its addresses are
	// checked here, before the credential is read.
	if src.remote.Kind == "git" {
		if err := plainRemoteReachable(ctx, src.remote.Host); err != nil {
			return nil, err
		}
	}
	// The vault records the use with the person and session the publication named in
	// ctx (modules/gitpublish publish.go), as every publication credential's use is, and
	// the folder's binding as its consumer.
	use := auth.SecretUseFrom(ctx, auth.SecretUsePublish)
	if use.Via == "" {
		use.Via = rb.ID
	}
	value, err := c.folders.OpenFolderRemoteCredential(auth.WithSecretUse(ctx, use), tenant, folder)
	if err != nil {
		return nil, errors.New("gitpublish custody: the folder remote's credential is unavailable")
	}
	credential := gp.NewSecret(string(value))
	clear(value)
	return src.row.Open(src.path, credential, gp.HostDependencies{HTTP: c.doer, Git: c.exec})
}

// folderTargets is what keeps a folder's target: modules/gitpublish folder_targets.go.
type folderTargets interface {
	SetFolderTarget(ctx context.Context, tenant model.TenantID, ft gitpublish.FolderTarget) (gitpublish.Target, error)
	RemoveFolderTarget(ctx context.Context, tenant model.TenantID, folder model.ID, actor, actorKind string) error
}

// folderRemoteTargets is the sessions module's FolderRemoteHook: a folder's remote set
// or set again keeps its target, in the folder's department or else the organization's
// default workspace, where its sessions are authorized; a remote removed withdraws it.
func folderRemoteTargets(targets folderTargets, st store.Store) sessions.FolderRemoteHook {
	return func(ctx context.Context, tenant model.TenantID, folder model.ID, remote *sessions.FolderRemote, actor auth.Principal) error {
		if remote == nil {
			return targets.RemoveFolderTarget(ctx, tenant, folder, actor.Actor(), actor.ActorKind())
		}
		workspace := remote.Department
		if workspace.IsZero() {
			if err := st.View(ctx, tenant, func(sc store.Scope) error {
				ws, err := sc.DefaultWorkspace(ctx)
				workspace = ws.ID
				return err
			}); err != nil {
				return err
			}
		}
		_, err := targets.SetFolderTarget(ctx, tenant, gitpublish.FolderTarget{
			Folder: folder, Ref: remote.Ref, Workspace: workspace, Base: remote.Base, Actor: actor.Actor(), ActorKind: actor.ActorKind(),
		})
		return err
	}
}

// folderRemoteLookup resolves a plain Git remote's host. A variable so a test can name
// the addresses a host resolves to.
var folderRemoteLookup = net.DefaultResolver.LookupIPAddr

// plainRemoteReachable refuses a plain Git remote whose host resolves to an address a
// publication may not reach (gp.RefusedPeer), or does not resolve.
func plainRemoteReachable(ctx context.Context, host string) error {
	addrs, err := folderRemoteLookup(ctx, host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("%w: the folder's remote host %s does not resolve", gitpublish.ErrBindingNotApproved, host)
	}
	for _, a := range addrs {
		if gp.RefusedPeer(a.IP) {
			return fmt.Errorf("%w: the folder's remote host %s resolves to an address a publication may not reach", gitpublish.ErrBindingNotApproved, host)
		}
	}
	return nil
}
