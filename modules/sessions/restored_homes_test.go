// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// restoredAt makes f's server one whose data directory a restore put back at restored: the
// subtrees are there under the same names, the module's roots name them, and the restore's
// record (Dependencies.RestoredHomes) names what moved; it returns how often the start said done.
func restoredAt(t *testing.T, f *sharedHTTPFixture, restored string, trees []RestoredTree) *int {
	t.Helper()
	if err := os.Rename(f.data, restored); err != nil {
		t.Fatal(err)
	}
	f.m.UseProfileHomesRoot(filepath.Join(restored, "profile-homes"))
	f.m.UseAccountsRoot(filepath.Join(restored, "accounts"))
	f.m.rt.confineProtect = []string{restored}
	f.m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{f.tenant}, nil }
	done := new(int)
	f.m.rt.RestoredHomes = func() ([]RestoredTree, func(), error) { return trees, func() { *done++ }, nil }
	return done
}

// A restore puts the data directory back at another path. Before the stored homes move, a
// session on the organization's shared profile is refused as on an unproven home; once the
// first start moved them, it resumes in its launcher's own home under the new data directory. A
// session whose stored home names another person's home still names that person's (moved) home
// and is refused, a home outside the restored subtrees is left as it is and refused, a profile
// of another execution environment is not touched, one audit record says what moved, the
// restore's record goes, and moving again changes nothing.
func TestRestoredDataDirectoryKeepsItsSessionsResumable(t *testing.T) {
	f := newSharedHTTPFixture(t)
	ctx := context.Background()
	pedroRun, pedroSpec := f.start(t, f.pedro)
	f.stop(t, f.pedro, pedroRun)
	ivanRun, _ := f.start(t, f.ivan)
	f.stop(t, f.ivan, ivanRun)
	strayRun, _ := f.start(t, f.ivan)
	f.stop(t, f.ivan, strayRun)
	pedro := storedHomes(t, f.m, f.tenant, pedroRun)
	setRunColumns(t, f.m, f.tenant, ivanRun, model.Record{colRunProfileConfigHome: pedro.ConfigHome, colRunProfileUserHome: pedro.UserHome})
	elsewhere := t.TempDir()
	setRunColumns(t, f.m, f.tenant, strayRun, model.Record{
		colRunProfileConfigHome: filepath.Join(elsewhere, ".claude"), colRunProfileUserHome: elsewhere,
	})
	// A profile of another node, whose homes happen to lie under the same path on its machine.
	otherNode := filepath.Join(f.data, "profile-homes", "another-node")
	if err := f.m.Data.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colPPRef: "ppf_" + model.NewID().String(), colPPDriver: providerDriverClaude, colPPEnvRef: "another-node",
			colPPConfigHome: filepath.Join(otherNode, ".claude"), colPPUserHome: otherNode, colPPDisplayName: "",
			colPPState: ProfileActive, colPPHomeSlot: activeHomeSlot("another-node", providerDriverClaude, filepath.Join(otherNode, ".claude")),
			colPPAccountName: "another-node-login", colPPHomeMode: AccountHomeManaged, colPPHomeGeneration: int64(0),
			colPPIsolationLevel: AccountIsolationDedicated, colPPAuthSource: AuthSourceAccountHome,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	restored := filepath.Join(filepath.Dir(f.data), "restored-data")
	trees := []RestoredTree{
		{From: filepath.Join(f.data, "accounts"), To: filepath.Join(restored, "accounts")},
		{From: filepath.Join(f.data, "profile-homes"), To: filepath.Join(restored, "profile-homes")},
	}
	done := restoredAt(t, f, restored, trees)
	refusedAsUnproven(t, f.h, f.fr, f.hdr, f.pedro, pedroRun, "a session before the start moved its homes")

	f.m.relocateRestoredHomes(ctx) // the first serving start

	if *done != 1 {
		t.Fatalf("the start said done %d times, want once", *done)
	}
	records := acctAuditsOf(t, f.m, f.tenant, auditRestoredHomesRelocated)
	if len(records) != 1 || records[0].meta["profiles"] != float64(1) || records[0].meta["runs"] != float64(2) {
		t.Fatalf("the move's audit records = %+v, want one naming this node's profile and its two sessions in the data directory", records)
	}
	prof, err := f.m.GetProfile(ctx, f.tenant, f.profile.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if !within(filepath.Join(restored, "profile-homes"), prof.UserHome) || !f.m.productProfileHome(prof) {
		t.Fatalf("the shared profile's home is %q, want the product's own under %q", prof.UserHome, restored)
	}
	profiles, _, err := f.m.ListProfiles(ctx, f.tenant, "", model.Query{Filters: []model.Filter{eq(colPPEnvRef, "another-node")}})
	if err != nil || len(profiles) != 1 || profiles[0].UserHome != otherNode {
		t.Fatalf("another node's profile = %+v (%v), want it left on %q", profiles, err, otherNode)
	}

	if r := f.h.doJSON("POST", "/v1/m/sessions/runs/"+pedroRun+"/resume", f.pedro, nil, f.hdr); r.code != http.StatusOK {
		t.Fatalf("resume on the restored server = %d %s, want 200", r.code, r.raw)
	}
	before, resumed := envMap(pedroSpec.Env), envMap(f.fr.lastSpec().Env)
	for _, name := range []string{envUserHome, envClaudeConfigDir} {
		rel, err := filepath.Rel(f.data, before[name])
		if err != nil || strings.HasPrefix(rel, "..") || resumed[name] != filepath.Join(restored, rel) {
			t.Fatalf("the resume runs with %s=%q, want %q moved into %q", name, resumed[name], before[name], restored)
		}
	}
	refusedAsUnproven(t, f.h, f.fr, f.hdr, f.ivan, ivanRun, "a session naming another person's home")
	if got := storedHomes(t, f.m, f.tenant, strayRun); got.UserHome != elsewhere {
		t.Fatalf("a home outside the data directory became %q", got.UserHome)
	}
	refusedAsUnproven(t, f.h, f.fr, f.hdr, f.ivan, strayRun, "a session stored outside the data directory")

	env, err := f.m.localEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if profiles, runs, err := f.m.relocateHomes(ctx, []model.TenantID{f.tenant}, env, trees); err != nil || profiles+runs != 0 {
		t.Fatalf("moving again changed %d profile(s) and %d run(s) (%v), want nothing", profiles, runs, err)
	}
	if n := len(acctAuditsOf(t, f.m, f.tenant, auditRestoredHomesRelocated)); n != 1 {
		t.Fatalf("moving again wrote %d records, want none more", n-1)
	}
}

// A restored subtree named by a relative path is refused before anything is written, and the
// restore's record stays for the next start.
func TestRestoredHomesRefuseARelativeSubtreeAndKeepTheRecord(t *testing.T) {
	f := newSharedHTTPFixture(t)
	restored := filepath.Join(filepath.Dir(f.data), "restored-data")
	done := restoredAt(t, f, restored, []RestoredTree{{From: "accounts", To: filepath.Join(restored, "accounts")}})
	f.m.relocateRestoredHomes(context.Background())
	if *done != 0 {
		t.Fatal("a refused move said done: the restore's record would be lost")
	}
	if n := len(acctAuditsOf(t, f.m, f.tenant, auditRestoredHomesRelocated)); n != 0 {
		t.Fatalf("a refused move wrote %d records", n)
	}
}
