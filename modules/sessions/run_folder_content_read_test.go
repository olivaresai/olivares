// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A person whose role lists a folder without reading it (the content read denied, as the
// Business helpdesk preset denies it) reads no file of that folder through a session of
// their own either. Every run route that serves what a folder file holds asks the folder's
// content read, as the folder's own file read does. Before the deny the same person reads
// each of them, and after it they still read the session itself.

// folderContentSecret is what the folder's files hold; no refused answer may carry it.
const folderContentSecret = "clause 7: the price is 41,000"

// folderContentFixture is Elena's two sessions in a registered Git folder: one in the
// folder itself and one in a worktree of its own.
type folderContentFixture struct {
	*streamConfinementFixture
	t                    *testing.T
	tenant               model.TenantID
	hdr                  map[string]string
	elena                string
	elenaID              string
	folderRef            string
	inFolder, inWorktree string
}

func newFolderContentFixture(t *testing.T, configure func(f *streamConfinementFixture)) *folderContentFixture {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	repo := gitRepoFixture(t)
	if err := os.MkdirAll(filepath.Join(repo, "reports"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"contract.txt": folderContentSecret + "\n", "reports/q1.csv": "q1," + folderContentSecret + "\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	worktreeGitOut(t, repo, "add", ".")
	worktreeGitOut(t, repo, "commit", "-qm", "the folder's files")
	branchTip := branchWithCommit(t, repo, "work/elena", map[string]string{"contract.txt": folderContentSecret + "\nsigned\n"})

	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	WithRunner(&fakeRunner{initSID: "folder-content-run"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	if f.m.rt.ProfileAccess == nil {
		f.m.rt.ProfileAccess = unrestrictedProfileAccess{}
	}
	if err := f.m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	if configure != nil {
		configure(f)
	}
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "run-folder-content")
	fx := &folderContentFixture{streamConfinementFixture: f, t: t, tenant: tenant, hdr: tenantHdr(tenant)}
	fx.elena = f.userToken(admin, tenant, "elena@folder.test", auth.RoleEditor)
	who, err := f.authr.Authenticate(t.Context(), fx.elena)
	if err != nil {
		t.Fatal(err)
	}
	fx.elenaID = who.UserID.String()
	created := f.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "contracts"}, fx.hdr)
	if created.code != http.StatusCreated {
		t.Fatalf("folder: %d %s", created.code, created.raw)
	}
	fx.folderRef = created.body["workspace_ref"].(string)
	launch := func(extra map[string]any) string {
		t.Helper()
		body := map[string]any{"provider_profile_ref": ensureRuntimeTestProfileRef(t, f.m, tenant), "workspace_ref": fx.folderRef,
			"transport": "stream-json", "permission_mode": "default", "isolation": "native"}
		for k, v := range extra {
			body[k] = v
		}
		r := f.doJSON("POST", "/v1/m/sessions/runs", admin, body, fx.hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("launch: %d %s", r.code, r.raw)
		}
		ref := r.body["run_ref"].(string)
		t.Cleanup(func() { f.doJSON("POST", "/v1/m/sessions/runs/"+ref+"/stop", admin, nil, fx.hdr) })
		return ref
	}
	fx.inFolder = launch(nil)
	fx.inWorktree = launch(map[string]any{"worktree": true, "worktree_from": branchTip})
	// Elena launched both: they are her sessions.
	launchedBy(t, f.harness, tenant, fx.elena, fx.inFolder, fx.inWorktree)
	// Changes in the folder the session did not make: for the folder's diff and hunks, and a
	// tracked file the session's views list as changed (its text is not HEAD's) though the
	// session never wrote it. A file left as committed is no change and answers 404 to
	// everyone (101c2e880b), so it says nothing about a deny.
	if err := os.WriteFile(filepath.Join(repo, "contract.txt"), []byte(folderContentSecret+"\nappended later\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "reports/q1.csv"), []byte("q1,"+folderContentSecret+"\nq2,pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return fx
}

// folderContentRead is one route that serves what a folder file holds.
type folderContentRead struct{ name, path string }

func (fx *folderContentFixture) route(run, tail, file string) string {
	return fmt.Sprintf("/v1/m/sessions/runs/%s/%s?path=%s", run, tail, url.QueryEscape(file))
}

// deny seeds the forbid the Business role projection writes for a tenant-wide grant of a
// role that denies the folder-content read (the helpdesk preset's deny), for Elena.
func (fx *folderContentFixture) deny() {
	testsupport.SeedCedar(fx.t, fx.st, fx.tenant, fmt.Sprintf(
		`forbid(principal in User::%q, action in [Action::"sessions:workspace-content:read"], resource) unless { principal has organization_owner && principal.organization_owner };`,
		fx.elenaID), fx.gov)
}

// walk asks each read before and under the deny: 200 with the file, then 403 with nothing of it.
func (fx *folderContentFixture) walk(reads []folderContentRead) {
	fx.t.Helper()
	for _, read := range reads {
		if got := fx.do("GET", read.path, fx.elena, fx.hdr); got.code != http.StatusOK || !strings.Contains(got.raw, "41,000") {
			fx.t.Fatalf("fixture: Elena's %s before the deny = %d %.300s; want 200 with the file", read.name, got.code, got.raw)
		}
	}
	fx.deny()
	for _, read := range reads {
		got := fx.do("GET", read.path, fx.elena, fx.hdr)
		if got.code != http.StatusForbidden {
			fx.t.Errorf("Elena's %s under the deny = %d; want 403, as the folder's own file read answers", read.name, got.code)
		}
		if strings.Contains(got.raw, "41,000") {
			fx.t.Errorf("Elena's %s under the deny answered what the file holds: %.300s", read.name, got.raw)
		}
	}
	// She still reads her session and lists what it changed: the deny takes contents only.
	for _, path := range []string{"/v1/m/sessions/runs/" + fx.inFolder, "/v1/m/sessions/runs/" + fx.inFolder + "/changes", "/v1/m/sessions/workspaces/" + fx.folderRef + "/files"} {
		if got := fx.do("GET", path, fx.elena, fx.hdr); got.code != http.StatusOK {
			fx.t.Errorf("Elena's GET %s under the deny = %d %.300s; want 200", path, got.code, got.raw)
		}
	}
}

// The reads that go through the folder's own handle: the changed file (live, at HEAD, one the
// session did not change itself, and its turn sides), and a worktree file read or downloaded.
func TestARunServesNoFolderFileToAPersonDeniedItsContents(t *testing.T) {
	fx := newFolderContentFixture(t, nil)
	fx.walk([]folderContentRead{
		{"live file", fx.route(fx.inFolder, "changes/file", "contract.txt")},
		{"file changed in the folder but not by the session", fx.route(fx.inFolder, "changes/file", "reports/q1.csv")},
		{"file at HEAD", fx.route(fx.inFolder, "changes/file", "contract.txt") + "&rev=HEAD"},
		{"worktree file read", fx.route(fx.inWorktree, "changes/file", "contract.txt")},
		{"worktree file downloaded", fx.route(fx.inWorktree, "outputs/file", "contract.txt")},
	})
	// Turn sides are refused before anything is looked up.
	for _, side := range []string{"start", "end", "current"} {
		path := fx.route(fx.inFolder, "changes/file", "contract.txt") + "&turn=1&side=" + side
		if got := fx.do("GET", path, fx.elena, fx.hdr); got.code != http.StatusForbidden || strings.Contains(got.raw, "41,000") {
			t.Errorf("Elena's turn %s side under the deny = %d %.300s; want 403", side, got.code, got.raw)
		}
	}
}

// The reads that run the session's confined Git: the folder diff of a file, one file's
// hunks and the worktree diff of a file. They need OS confinement on the host.
func TestARunsGitServesNoFolderFileToAPersonDeniedItsContents(t *testing.T) {
	confine.RequireLandlock(t, 0)
	fx := newFolderContentFixture(t, func(f *streamConfinementFixture) {
		WithConfinement([]string{t.TempDir()}, true)(f.m)
	})
	fx.walk([]folderContentRead{
		{"folder diff of a file", fx.route(fx.inFolder, "diff/file", "contract.txt")},
		{"file's Git hunks", fx.route(fx.inFolder, "git", "contract.txt")},
		{"worktree diff of a file", fx.route(fx.inWorktree, "diff/file", "contract.txt")},
	})
}

// runFolderLists are the run routes that name what the session's folder holds now: the files
// changed in it with their sizes and times, what each turn changed, and its Git state, also as
// a ship would take it.
var runFolderLists = []string{"changes", "outputs", "checkpoints", "diff", "git", "git?ship=1"}

// Those lists ask what the folder's own list asks. A person denied only the folder's contents
// keeps them. One who lost the folder, by a policy or with their grant on it, reads none
// through a session they started there, in the folder itself or in a worktree of its own: no
// answer names a file the folder held then, or one made in it since.
func TestAPersonWhoLostAFolderListsNothingOfItThroughASession(t *testing.T) {
	confine.RequireLandlock(t, 0)
	checkpointEveryTurn(t)
	k := newFolderKill(t, license.EditionBusiness)
	WithConfinement([]string{t.TempDir()}, true)(k.f.m)
	WithCheckpointRoot(t.TempDir())(k.f.m)
	if err := k.f.m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, k.root, "init", "-q", "-b", "main")
	worktreeGitOut(t, k.root, "add", ".")
	worktreeGitOut(t, k.root, "commit", "-qm", "base")

	sessions := []struct {
		where    string
		worktree bool
		ref, dir string
	}{{where: "in the folder"}, {where: "in its own worktree", worktree: true}}
	for i := range sessions {
		s := &sessions[i]
		s.ref = k.startWith(k.elena, k.accounting, "default", s.worktree).ref
		rec, err := k.f.m.loadRun(t.Context(), k.tenant, s.ref)
		if err != nil || s.worktree != (rec.String(colRunWorktreeBranch) != "") {
			t.Fatalf("fixture: the session %s has the branch %q (%v)", s.where, rec.String(colRunWorktreeBranch), err)
		}
		s.dir = rec.String(colRunWorkspacePath)
	}
	write := func(name string) {
		t.Helper()
		for _, s := range sessions {
			fixtureWrite(t, s.dir, name, "Elena 41000\n")
		}
	}
	write("salaries.txt")
	// Committed in the worktree: its diff lists what its branch committed.
	worktreeGitOut(t, sessions[1].dir, "add", ".")
	worktreeGitOut(t, sessions[1].dir, "commit", "-qm", "the session's work")
	write("salaries-draft.txt")

	asks := func(when string, want int, lists []string) {
		t.Helper()
		for _, s := range sessions {
			for _, list := range lists {
				got := k.f.do("GET", "/v1/m/sessions/runs/"+s.ref+"/"+list, k.elena, k.hdr)
				if named := strings.Contains(got.raw, "salaries"); got.code != want || named != (want == http.StatusOK) {
					t.Errorf("%s: GET %s of the session %s = %d, a file named: %v; want %d: %.300s", when, list, s.where, got.code, named, want, got.raw)
				}
			}
		}
	}
	k.forbid(k.elenaID, permWsContent)
	asks("she is denied its contents", http.StatusOK, runFolderLists)

	// One file's hunks come with the whole Git state, so they ask for both.
	lost := append(slices.Clone(runFolderLists), "git?path=hello.txt")
	k.forbid(k.elenaID, permWsRead)
	asks("a policy keeps the folder from her", http.StatusForbidden, lost)
	k.forbid(model.NewID().String(), permWsRead) // nobody
	// The two lists that run no Git say it: every Git command here starts this test's binary.
	asks("the policy is gone", http.StatusOK, []string{"changes", "outputs"})
	k.revoke(k.elenaID, k.accounting, auth.RoleEditor)
	write("salaries-of-next-year.txt")
	asks("her grant is revoked", http.StatusForbidden, lost)
}
