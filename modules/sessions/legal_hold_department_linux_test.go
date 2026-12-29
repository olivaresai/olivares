// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// The holds are the organization's. The store of a person placed in a department refuses them,
// and hides the sessions and folders of the other departments, so these tests ask both halves:
// what no hold covers can be released, deleted or rewound by such a person, and what a hold
// covers stays, also when only a row they do not see says so.

// departmentPerson is an editor placed in the finance department of an organization of their
// own, with the folder that department works in.
type departmentPerson struct {
	env     *holdWindowEnv
	tenant  model.TenantID
	finance model.ID
	token   string
	user    string // the id of their account
	folder  string // the reference of the folder
	root    string // the folder
}

func newDepartmentPerson(t *testing.T, env *holdWindowEnv) departmentPerson {
	t.Helper()
	id := model.NewID().String()
	name := id[len(id)-12:] // the random end of the id: one organization and one address per case
	p := departmentPerson{env: env, root: t.TempDir()}
	p.tenant = env.h.createOrg(env.admin, "holds-"+name)
	p.finance = workAPICreateWorkspace(t, env.h, p.tenant, "finance")
	p.token = workAPIRoleTokenIn(t, env.h, env.admin, p.tenant, auth.RoleEditor, name+"@hold-window.test", p.finance)
	who := env.h.do("GET", "/v1/auth/whoami", p.token, tenantHdr(p.tenant))
	p.user, _ = who.body["user_id"].(string)
	if who.code != http.StatusOK || p.user == "" {
		t.Fatalf("whoami = %d %s", who.code, who.raw)
	}
	folder := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin,
		map[string]any{"root_path": p.root, "workspace_id": p.finance.String()}, tenantHdr(p.tenant))
	if folder.code != http.StatusCreated {
		t.Fatalf("register the department's folder = %d %s", folder.code, folder.raw)
	}
	p.folder = folder.body["workspace_ref"].(string)
	return p
}

// do is a request of the person to the sessions module.
func (p departmentPerson) do(method, path string, body any) resp {
	if body == nil {
		return p.env.h.do(method, "/v1/m/sessions"+path, p.token, tenantHdr(p.tenant))
	}
	return p.env.h.doJSON(method, "/v1/m/sessions"+path, p.token, body, tenantHdr(p.tenant))
}

// inRequest runs fn inside a request the person makes and returns its error.
func (p departmentPerson) inRequest(t *testing.T, fn func(context.Context) error) error {
	t.Helper()
	p.env.probe.fn = fn
	if r := p.env.h.do("GET", "/v1/m/holdprobe/run", p.token, tenantHdr(p.tenant)); r.code != http.StatusNoContent {
		t.Fatalf("a request of the person = %d %s", r.code, r.raw)
	}
	return p.env.probe.err
}

// session stores a stopped session of the person, filed in department and changed by columns, and
// returns its reference and the canonical session it ran as, which a hold names.
func (p departmentPerson) session(t *testing.T, department model.ID, columns model.Record) (run, claim string) {
	t.Helper()
	rec := model.Record{
		colRunRef: model.NewID().String(), colRunClaimSID: "osn_" + model.NewID().String(),
		colState: stateStopped, colTransport: string(TransportStreamJSON), colPermissionMode: "default",
		colIsolation: string(IsolationNative), colLastEventSeq: int64(0),
		colRunAuthzWorkspaceID: department.String(), colRunLauncherUserID: p.user,
	}
	maps.Copy(rec, columns)
	ctx := context.Background()
	if err := p.env.h.st.Mutate(ctx, p.tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = runs.Create(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return rec.String(colRunRef), rec.String(colRunClaimSID)
}

// keptTerminal restores, as a restart of the server does, a terminal the person had opened from
// session in the department's folder. It returns its id and the file that keeps its output.
func (p departmentPerson) keptTerminal(t *testing.T, session string) (id, file string) {
	t.Helper()
	m := p.env.h.m
	id = strings.ReplaceAll(model.NewID().String(), "-", "")
	if err := writeTerminalHistory(m.terminals.root, p.tenant, id, terminalHistoryHeader{
		FolderRef: p.folder, Session: session, Actor: "user:" + p.user, Kind: model.ActorUser, Started: time.Now(),
	}, []byte("total 4\n")); err != nil {
		t.Fatal(err)
	}
	m.restoreTerminals()
	file, err := runDirUnder(m.terminals.root, p.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	return id, file
}

func (p departmentPerson) place(t *testing.T, hold holdtest.Hold) {
	t.Helper()
	if err := holdtest.Place(context.Background(), p.env.h.st, p.tenant, hold); err != nil {
		t.Fatal(err)
	}
}

func isThere(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// stoppedForHold reports whether an answer keeps what is held out of the person's reach: a refusal
// for the hold, or access to the folder that only reads.
func stoppedForHold(r resp) bool {
	return refusedForHold(r) || r.code == http.StatusCreated && r.body["read_only"] == true
}

// departmentAct is one way the person destroys what a hold can keep, in a session of theirs that
// is in state. set lays out what the act destroys; act is the request, and kept says whether all
// of it is still there. done answers the act when nothing is held, and holds name what keeps it.
type departmentAct struct {
	name  string
	state string
	done  int
	holds []string
	set   func(t *testing.T, p departmentPerson, run string) (act func() resp, kept func() bool)
}

const (
	heldSession      = "their session"
	heldPerson       = "the person"
	heldFolder       = "the department's folder"
	heldOrganization = "the organization"
)

func departmentActs() []departmentAct {
	all := []string{heldSession, heldPerson, heldFolder, heldOrganization}
	inState := func(p departmentPerson, run, state string) bool {
		rec, err := p.env.h.m.loadRun(context.Background(), p.tenant, run)
		return err == nil && rec.String(colState) == state
	}
	return []departmentAct{
		{"releases a session", stateStopped, http.StatusOK, all, func(t *testing.T, p departmentPerson, run string) (func() resp, func() bool) {
			dir, err := p.env.h.m.checkpointRunDir(p.tenant, run)
			if err != nil {
				t.Fatal(err)
			}
			checkpoint := filepath.Join(dir, "turns.json")
			writeFile(t, checkpoint, "[]")
			return func() resp { return p.do("POST", "/runs/"+run+"/cleanup", nil) },
				func() bool { return isThere(checkpoint) && inState(p, run, stateStopped) }
		}},
		// A folder's hold keeps its files, not the record of a session already released.
		{"deletes a released session", stateCleaned, http.StatusOK, []string{heldSession, heldPerson, heldOrganization}, func(t *testing.T, p departmentPerson, run string) (func() resp, func() bool) {
			return func() resp { return p.do("DELETE", "/runs/"+run, nil) },
				func() bool { return inState(p, run, stateCleaned) }
		}},
		{"deletes a stopped session", stateStopped, http.StatusOK, all, func(t *testing.T, p departmentPerson, run string) (func() resp, func() bool) {
			return func() resp { return p.do("DELETE", "/runs/"+run, nil) },
				func() bool { return inState(p, run, stateStopped) }
		}},
		{"rewinds a session", stateStopped, http.StatusOK, all, func(t *testing.T, p departmentPerson, run string) (func() resp, func() bool) {
			ctx, m := context.Background(), p.env.h.m
			page := filepath.Join(p.root, "page.txt")
			writeFile(t, page, "before the turn")
			dir, err := m.checkpointRunDir(p.tenant, run)
			if err != nil {
				t.Fatal(err)
			}
			folder, err := m.resolveWorkspace(ctx, p.tenant, p.folder)
			if err != nil {
				t.Fatal(err)
			}
			defer folder.close()
			repo, err := ensureCheckpointRepo(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			start, err := checkpointSnapshot(ctx, repo, folder, true)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeCheckpointTurns(dir, []checkpointTurn{{
				Seq: 1, Prompt: "change the page", At: time.Now().UTC().Format(time.RFC3339), Start: start,
			}}); err != nil {
				t.Fatal(err)
			}
			writeFile(t, page, "after the turn")
			return func() resp {
					return p.do("POST", "/runs/"+run+"/checkpoints/1/rewind", map[string]string{"to": "start"})
				}, func() bool {
					b, err := os.ReadFile(page)
					return err == nil && string(b) == "after the turn"
				}
		}},
		{"attaches an image to a session whose store is full", stateStopped, http.StatusCreated, all, func(t *testing.T, p departmentPerson, run string) (func() resp, func() bool) {
			dir, err := p.env.h.m.attachmentRunDir(p.tenant, run)
			if err != nil {
				t.Fatal(err)
			}
			oldest := filepath.Join(dir, "att_oldest.png")
			writeFile(t, oldest, "")
			// Sparse: it fills the store and takes no space on the disk.
			if err := os.Truncate(oldest, toolRequestMaxBytes); err != nil {
				t.Fatal(err)
			}
			return func() resp {
				return p.do("POST", "/runs/"+run+"/attachments", map[string]string{"media_type": "image/png", "data": tinyPNG})
			}, func() bool { return isThere(oldest) }
		}},
		// What a credential would let them overwrite is kept when none that writes is issued.
		{"opens the folder for SFTP", stateStopped, http.StatusCreated, []string{heldPerson, heldFolder, heldOrganization}, func(t *testing.T, p departmentPerson, _ string) (func() resp, func() bool) {
			return func() resp { return p.do("POST", "/workspaces/"+p.folder+"/sftp", nil) }, func() bool {
				svc := p.env.h.m.sftp.Load()
				svc.mu.Lock()
				defer svc.mu.Unlock()
				for _, cred := range svc.creds {
					if cred.mc.Tenant == p.tenant && !cred.readOnly {
						return false
					}
				}
				return true
			}
		}},
		{"closes a terminal kept over a restart", stateStopped, http.StatusOK, all, func(t *testing.T, p departmentPerson, run string) (func() resp, func() bool) {
			id, file := p.keptTerminal(t, run)
			return func() resp { return p.do("DELETE", "/workspaces/"+p.folder+"/terminals/"+id, nil) },
				func() bool { return isThere(file) }
		}},
	}
}

// A person placed in a department does each of these with what is theirs, as anyone else does,
// and every hold that covers it stops them. The checks read the holds with the person's own
// store, which refuses them, so with nothing held each act answered 503 legal_hold_unavailable.
func TestAPersonOfADepartmentEndsWhatNoHoldCovers(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		WithCheckpointRoot(t.TempDir())(env.h.m)
		WithAttachmentRoot(t.TempDir())(env.h.m)
		WithTerminalHistoryRoot(t.TempDir())(env.h.m)
		sftpWithoutItsProgram(t, env.h.m)
		for _, c := range departmentActs() {
			t.Run(c.name, func(t *testing.T) {
				for _, held := range append([]string{""}, c.holds...) {
					t.Run("held: "+held, func(t *testing.T) {
						p := newDepartmentPerson(t, env)
						run, claim := p.session(t, p.finance, model.Record{
							colState: c.state, colWorkspaceRef: p.folder, colRunWorkspacePath: p.root,
						})
						act, kept := c.set(t, p, run)
						if !kept() {
							t.Fatal("what the act destroys was not laid out")
						}
						if held == "" {
							if r := act(); r.code != c.done || kept() {
								t.Errorf("nothing is held: a person of a department %s = %d %s, material kept=%v; want %d and the material gone",
									c.name, r.code, r.raw, kept(), c.done)
							}
							return
						}
						p.place(t, map[string]holdtest.Hold{
							heldSession:      holdtest.Subject(holdSubjectSession, claim),
							heldPerson:       holdtest.Subject(holdSubjectUser, p.user),
							heldFolder:       holdtest.Subject(holdSubjectFolder, p.folder),
							heldOrganization: {Scope: complianceschema.HoldScopeTenant},
						}[held])
						if r := act(); !stoppedForHold(r) || !kept() {
							t.Errorf("under a hold on %s a person of a department %s = %d %s, material kept=%v; want 423 legal_hold, or access that only reads, and the material kept",
								held, c.name, r.code, r.raw, kept())
						}
					})
				}
			})
		}
	})
}

// Only the row of a session of another department says which hold covers the material here: the
// person does not see that session, and its hold counts all the same. What starts from the
// session itself is answered as for a session that is not there, held or not.
func TestAHoldOnASessionTheirDepartmentHidesStillCounts(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		m := env.h.m
		WithTerminalHistoryRoot(t.TempDir())(m)
		for name, held := range map[string]bool{"nothing is held": false, "the hidden session is held": true} {
			t.Run(name, func(t *testing.T) {
				p := newDepartmentPerson(t, env)
				account := profileRefPrefix + model.NewID().String()
				legal := workAPICreateWorkspace(t, env.h, p.tenant, "legal")
				run, claim := p.session(t, legal, model.Record{colRunProfileID: account})
				if held {
					p.place(t, holdtest.Subject(holdSubjectSession, claim))
				}

				id, file := p.keptTerminal(t, run)
				r := p.do("DELETE", "/workspaces/"+p.folder+"/terminals/"+id, nil)
				if held && !refusedForHold(r) || !held && r.code != http.StatusOK || isThere(file) != held {
					t.Errorf("closing the kept terminal of that session = %d %s, output kept=%v", r.code, r.raw, isThere(file))
				}

				const what, refusal = "the material", "the material is held"
				for guard, check := range map[string]func(context.Context) error{
					"guardRunOrSessionHold": func(ctx context.Context) error {
						return m.guardRunOrSessionHold(ctx, p.tenant, run, what, refusal)
					},
					"guardProviderAccountHold": func(ctx context.Context) error {
						return m.guardProviderAccountHold(ctx, p.tenant, account, what, refusal)
					},
					"guardPersonHomesHold by the session": func(ctx context.Context) error {
						return m.guardPersonHomesHold(ctx, p.tenant, model.ID(p.user), []string{run}, nil)
					},
					"guardPersonHomesHold by the account": func(ctx context.Context) error {
						return m.guardPersonHomesHold(ctx, p.tenant, model.ID(p.user), nil,
							[]ownAccountEnd{{account: ProviderAccount{ProviderProfile: ProviderProfile{Ref: account}}}})
					},
					"guardTerminalHistoryHold": func(ctx context.Context) error {
						return m.guardTerminalHistoryHold(ctx, p.tenant, p.folder, run, "user:"+p.user)
					},
				} {
					if err := p.inRequest(t, check); held && !isLegalHoldErr(err) || !held && err != nil {
						t.Errorf("%s in a request of the person = %v; want a refusal exactly when the session is held", guard, err)
					}
				}

				for guard, check := range map[string]func(context.Context) error{
					"guardRunRecordHold": func(ctx context.Context) error {
						return m.guardRunRecordHold(ctx, p.tenant, run)
					},
					"guardRunDestructionHold": func(ctx context.Context) error {
						return m.guardRunDestructionHold(ctx, p.tenant, run, what, refusal)
					},
				} {
					var refused *runErr
					if err := p.inRequest(t, check); !errors.As(err, &refused) || refused.status != http.StatusNotFound {
						t.Errorf("%s in a request of the person = %v; want the 404 of a session that is not there", guard, err)
					}
				}
			})
		}
	})
}

// A release removes the directory the server made for the session, and keeps it when somebody
// registered a folder inside it. The folder of another department counts too: the person who
// releases the session does not see it, and its files are not theirs to remove.
func TestAPersonOfADepartmentReleasesAroundAnotherDepartmentsFolder(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		sessions := t.TempDir()
		WithSessionWorkspaceRoot(sessions)(env.h.m)
		for name, registered := range map[string]bool{"nothing is registered in it": false, "another department's folder is in it": true} {
			t.Run(name, func(t *testing.T) {
				p := newDepartmentPerson(t, env)
				run := model.NewID().String()
				dir := filepath.Join(sessions, run)
				p.session(t, p.finance, model.Record{colRunRef: run, colRunWorkspacePath: dir, colRunWorkspaceDirOwned: true})
				contract := filepath.Join(dir, "project", "contract.txt")
				writeFile(t, contract, "the work of the legal department")
				var folder string
				if registered {
					folder = mkWorkspace(t, env.h.m, p.tenant, CreateWorkspaceParams{
						RootPath: filepath.Dir(contract), Department: workAPICreateWorkspace(t, env.h, p.tenant, "legal"),
					}).WorkspaceRef
				}

				r := p.do("POST", "/runs/"+run+"/cleanup", nil)
				if r.code != http.StatusOK || isThere(contract) != registered {
					t.Errorf("the release = %d %s, the file in the session's directory kept=%v; want 200 and kept=%v",
						r.code, r.raw, isThere(contract), registered)
				}
				events := listRunEvents(t, env.h.st, p.tenant, run)
				if len(events) == 0 || !strings.Contains(events[len(events)-1].Detail, folder) {
					t.Errorf("the ledger does not name the folder that kept the directory (%q): %+v", folder, events)
				}
			})
		}
	})
}
