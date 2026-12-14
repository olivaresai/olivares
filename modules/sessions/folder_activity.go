// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// WHAT THE PRODUCT WRITES IN A FOLDER FOR A PERSON (folder_activity). A ship commits what the
// session's tool wrote (run_ship_own.go); the product also writes in a folder for a person,
// and each such writer is kept here, with the folder, who and when, so a ship leaves what it
// wrote out:
//
//   - at known paths: the Files routes (write, mkdir, move with both its paths, delete), a
//     rewind of a session (each path it restored or removed) and a document's conversion
//     (the Markdown file written beside the document);
//   - at paths the engine does not see, from open to close: a terminal of the folder, an SFTP
//     connection that may write (its sftp-server writes), and a Git action of the Git pane
//     that changes the work tree (switch, merge, continue, abort, resolve with the session).
//
// A row is written in the transaction that seals the write in the audit ledger, before the
// write: no row, no write. A presence is closed when it ends; one a restart ended (a terminal
// does not outlive the engine) counts as open until the engine started again.
//
// ponytail: rows are kept as long as the audit ledger keeps its entries (no pruning).

const folderActivityKind model.Kind = "sessions.folder_activity"

const (
	colActivityFolder  = "folder"
	colActivityPaths   = "paths"
	colActivityActor   = "actor"
	colActivityUser    = "user_id"
	colActivitySource  = "source"
	colActivityNode    = "node"
	colActivityBoot    = "boot"
	colActivityStarted = "started_at"
	colActivityEnded   = "ended_at"
)

func (m *Module) registerFolderActivitySchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind: folderActivityKind, Table: "sessions_folder_activity",
		Fields: []model.FieldSpec{
			{Name: colActivityFolder, Kind: model.KindText, Principal: model.None("the absolute path of a host folder the product wrote in for a person, never an account: folder_activity.go:120, folder_activity.go:150")},
			{Name: colActivityPaths, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of the folder's relative paths a write touched, none for a presence whose paths the engine does not see: folder_activity.go:120")},
			{Name: colActivityActor, Kind: model.KindText, Principal: pdeclActorRef},
			{Name: colActivityUser, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
			{Name: colActivitySource, Kind: model.KindText, Principal: model.None("the writer, a closed set with the engine's own id of a terminal or an SFTP connection: files:<op>, rewind, document, git:<op>, terminal:<id>, sftp:<id>, never an account: folder_activity.go:120, folder_activity.go:150")},
			{Name: colActivityNode, Kind: model.KindText, Principal: model.None("the host name of the engine that wrote the row: folder_activity.go:120")},
			{Name: colActivityBoot, Kind: model.KindText, Principal: model.None("a random id of the engine process that wrote the row, compared for equality only: folder_activity.go:72")},
			{Name: colActivityStarted, Kind: model.KindTimestamp},
			{Name: colActivityEnded, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{
			{Name: "ended", Columns: []string{model.ColTenantID, colActivityEnded}},
			{Name: "source", Columns: []string{model.ColTenantID, colActivitySource}},
		},
		// A folder activity row belongs to the person who made the write, never to a single
		// department (a confined person may write in an organization folder granted to them).
		// Declaring OwnerLineage admits a confined caller to record and close their own
		// writes inside sealWorkspaceMutation while keeping other people's rows unreachable.
		OwnerLineage: model.OwnerLineageSpec{Column: colActivityUser, Encoding: model.OwnerLineageUserID},
	})
}

// engineBoot names this engine process in the rows it writes, and engineStarted is when it
// started: a presence an earlier process left open ended by then.
var (
	engineBoot    = newEngineBoot()
	engineStarted = time.Now()
)

func newEngineBoot() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func engineNode() string {
	name, _ := os.Hostname()
	return name
}

// folderActivity is one writer of a folder: Paths (relative to Folder) when they are known,
// none for a presence; Ended zero while it lasts.
type folderActivity struct {
	Folder  string
	Paths   []string
	Actor   string
	User    model.ID
	Source  string
	Started time.Time
	Ended   time.Time
	// open: a presence that is open now (its row has no end yet).
	open bool
}

// actingUserKey carries the person a route writes for, so the row names the person even
// when the request came with one of their API tokens.
type actingUserKey struct{}

func withActingUser(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, actingUserKey{}, p.UserID)
}

// actingUser is the person a write is made for: the request's, or the one an actor
// "user:<id>" names.
func actingUser(ctx context.Context, actor string) model.ID {
	if id, ok := ctx.Value(actingUserKey{}).(model.ID); ok && !id.IsZero() {
		return id
	}
	if id, ok := strings.CutPrefix(actor, "user:"); ok {
		return model.ID(id)
	}
	return ""
}

// insertFolderActivity writes a's row in the caller's transaction.
func insertFolderActivity(ctx context.Context, sc store.Scope, a folderActivity) error {
	repo, err := sc.Ext(folderActivityKind)
	if err != nil {
		return err
	}
	rec := model.Record{
		colActivityFolder:  filepath.Clean(a.Folder),
		colActivityActor:   orSystem(a.Actor),
		colActivitySource:  a.Source,
		colActivityNode:    engineNode(),
		colActivityBoot:    engineBoot,
		colActivityStarted: model.NewTimestamp(a.Started).String(),
	}
	if !a.User.IsZero() {
		rec[colActivityUser] = a.User.String()
	}
	if a.Paths != nil {
		raw, err := json.Marshal(a.Paths)
		if err != nil {
			return err
		}
		rec[colActivityPaths] = string(raw)
	}
	if !a.Ended.IsZero() {
		rec[colActivityEnded] = model.NewTimestamp(a.Ended).String()
	}
	_, err = repo.Create(ctx, rec)
	return err
}

// recordFolderActivity writes a's row in its own transaction.
func (m *Module) recordFolderActivity(ctx context.Context, tenant model.TenantID, a folderActivity) error {
	if m.Data == nil || a.Folder == "" {
		return nil
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		return insertFolderActivity(ctx, sc, a)
	})
}

// endFolderActivity closes the presence source opened, now.
func (m *Module) endFolderActivity(ctx context.Context, tenant model.TenantID, source string) error {
	if m.Data == nil {
		return nil
	}
	now := model.NewTimestamp(m.now()).String()
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(folderActivityKind)
		if err != nil {
			return err
		}
		rows, err := listAll(ctx, repo, eq(colActivitySource, source), model.Filter{Column: colActivityEnded, Op: model.OpIsNull})
		if err != nil {
			return err
		}
		for _, r := range rows {
			r[colActivityEnded] = now
			if _, err := repo.Update(ctx, r); err != nil {
				return err
			}
		}
		return nil
	})
}

// folderActivitySince lists every writer of tenant's folders that wrote, or was present,
// after since. A presence still open lasts until now; one an earlier engine process of this
// host left open ended when this one started.
func (m *Module) folderActivitySince(ctx context.Context, sc store.Scope, since time.Time) ([]folderActivity, error) {
	repo, err := sc.Ext(folderActivityKind)
	if err != nil {
		return nil, err
	}
	rows, err := listAll(ctx, repo, model.Filter{Column: colActivityEnded, Op: model.OpUnsetOrGt, Value: model.NewTimestamp(since.Add(-time.Nanosecond)).String()})
	if err != nil {
		return nil, err
	}
	node, now := engineNode(), m.now()
	out := make([]folderActivity, 0, len(rows))
	for _, r := range rows {
		a := folderActivity{Folder: r.String(colActivityFolder), Actor: r.String(colActivityActor), User: model.ID(r.String(colActivityUser)), Source: r.String(colActivitySource)}
		a.Started, _ = time.Parse(time.RFC3339Nano, r.String(colActivityStarted))
		if raw := r.String(colActivityPaths); raw != "" {
			if err := json.Unmarshal([]byte(raw), &a.Paths); err != nil {
				a.Paths = nil // unreadable paths are paths not known
			} else if a.Paths == nil {
				a.Paths = []string{}
			}
		}
		if ended, err := time.Parse(time.RFC3339Nano, r.String(colActivityEnded)); err == nil {
			a.Ended = ended
		} else {
			a.open = true
			a.Ended = now
			if r.String(colActivityNode) == node && r.String(colActivityBoot) != engineBoot && engineStarted.Before(now) {
				a.Ended = engineStarted
			}
		}
		if a.Started.IsZero() || a.Ended.Before(since) {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

// worktreeGitOps are the Git pane's actions that change the work tree; the others change
// the index or the branch only, or dispatch a turn of this session (stage, unstage,
// commit, branch creation is a switch too, resolve-with-agent sends a turn).
func worktreeGitOp(op string) bool {
	switch op {
	case "stage", "unstage", "stage-hunk", "unstage-hunk", "commit", "ship", "rewind", "init", "resolve-with-agent":
		return false
	}
	return true
}

// gitActivityWindow bounds a Git action of the Git pane, whose end is not recorded: it
// cannot outlive its timeout and the wait after it.
const gitActivityWindow = worktreeGitTimeout + worktreeGitWaitDelay
