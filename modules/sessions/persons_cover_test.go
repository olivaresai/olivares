// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// coverFixture is a persons folder with the homes the engine keeps there: Ana's own home, her
// own logins and her home on a shared profile; Bruno's; an agent launcher's and a session's.
type coverFixture struct {
	persons, tenant                                 string
	anaHome, anaLogins, anaProfile, bruno, launcher string
	session                                         string
}

func newCoverFixture(t *testing.T) coverFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	persons := filepath.Join(root, "accounts", ".persons")
	tenant := filepath.Join(persons, "tenant-1")
	f := coverFixture{
		persons: persons, tenant: tenant,
		anaHome:    filepath.Join(tenant, "ana", "home"),
		anaLogins:  filepath.Join(tenant, "ana", "own-logins", "claude"),
		anaProfile: filepath.Join(tenant, "ana", "profile-homes", "ppf_1"),
		bruno:      filepath.Join(tenant, "bruno", "profile-homes", "ppf_1"),
		launcher:   filepath.Join(tenant, ".launcher-"+strings.Repeat("0", 64), "profile-homes", "ppf_1"),
		session:    filepath.Join(tenant, ".session-"+strings.Repeat("1", 64), "home"),
	}
	for _, dir := range []string{f.anaHome, f.anaLogins, f.anaProfile, f.bruno, f.launcher, f.session} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// rootsOf is persons folders as roots of people's homes, named in that order.
func rootsOf(paths ...string) []personsRootEntry {
	r := &PersonsRoots{}
	for _, p := range paths {
		_ = r.name(p, personsEntryDepth, nil)
	}
	roots, done := r.start()
	done()
	return roots
}

func coverOf(t *testing.T, persons string, policy confine.Policy, dir string) []confine.DirIsolate {
	t.Helper()
	got, uncovered, err := personsCover(LaunchSpec{Dir: dir}, policy, rootsOf(persons))
	if err != nil || len(uncovered) > 0 {
		t.Fatalf("personsCover: %v, uncovered %+v", err, uncovered)
	}
	return got
}

// Every confined child sees the persons folder as one entry at most: its own. A child given
// nothing there sees none of it (Bruno's home does not exist for it); a child given homes of
// one person keeps that person's entry; a terminal of a session keeps that session's home.
func TestPersonsCoverKeepsOnlyTheChildsOwnEntry(t *testing.T) {
	f := newCoverFixture(t)
	folder := t.TempDir()
	cases := []struct {
		name   string
		policy confine.Policy
		keep   string
	}{
		{"a child given nothing there (the engine's git, a folder's SFTP)", confine.Policy{ReadWrite: []string{folder}}, ""},
		{"Ana's session on a shared profile", confine.Policy{ReadWrite: []string{folder, f.anaProfile, filepath.Join(f.anaProfile, ".config", "opencode")}}, f.anaProfile},
		{"Ana's terminal (her home and her own logins)", confine.Policy{ReadWrite: []string{folder, f.anaHome}, ReadOnly: []string{f.anaLogins}}, filepath.Join(f.tenant, "ana")},
		{"an agent's launch on a shared profile", confine.Policy{ReadWrite: []string{f.launcher}}, f.launcher},
		{"a session's terminal", confine.Policy{ReadWrite: []string{f.session}}, f.session},
	}
	for _, c := range cases {
		got := coverOf(t, f.persons, c.policy, folder)
		want := []confine.DirIsolate{{Root: f.persons, Keep: c.keep}}
		if !slices.Equal(got, want) {
			t.Errorf("%s: cover %+v, want %+v", c.name, got, want)
		}
		for _, foreign := range []string{f.bruno, filepath.Join(f.tenant, "bruno")} {
			for _, iso := range got {
				if iso.Keep != "" && pathsOverlap(iso.Keep, foreign) {
					t.Errorf("%s: keeps %q, which reaches Bruno's %q", c.name, iso.Keep, foreign)
				}
			}
		}
	}
}

// A child whose grants would reach the persons folder above one entry, or two people's
// entries, is refused rather than shown more of it.
func TestPersonsCoverRefusesAGrantAboveOneEntry(t *testing.T) {
	f := newCoverFixture(t)
	for name, policy := range map[string]confine.Policy{
		"the persons folder itself":   {ReadOnly: []string{f.persons}},
		"a tenant's folder":           {ReadOnly: []string{f.tenant}},
		"two people's homes":          {ReadWrite: []string{f.anaProfile, f.bruno}},
		"a launcher's and a person's": {ReadWrite: []string{f.launcher, f.anaHome}},
	} {
		_, _, err := personsCover(LaunchSpec{}, policy, rootsOf(f.persons))
		var re *runErr
		if !errors.As(err, &re) {
			t.Errorf("%s: personsCover = %v, want a refusal", name, err)
		}
	}
}

// A HOME an administrator named for a shared profile keeps each launcher's home under its own
// persons folder (ownerHomes). Once the engine knows the profile, that folder is a root of
// people's homes for every child: covered whole for a child launched anywhere else (Bruno's
// terminal, a child given nothing there), keeping its own entry for a child launched in it.
func TestPersonsCoverCoversAnAdministratorsNamedHome(t *testing.T) {
	f := newCoverFixture(t)
	named, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New()
	m.UseAccountsRoot(filepath.Dir(f.persons))
	gitTrust := m.gitTrustRoot()
	m.namePersonsRootOf(ProviderProfile{Ref: "ppf_2", Driver: providerDriverOpenCode, AuthSource: AuthSourceManagedInjection, UserHome: named})
	namedPersons := filepath.Join(named, ".persons")
	if info, err := os.Stat(namedPersons); err != nil || !info.IsDir() {
		t.Fatalf("the named HOME's persons folder was not made when its profile was named: %v", err)
	}
	mine := filepath.Join(namedPersons, "tenant-1", "ana", "profile-homes", "ppf_2")
	other := filepath.Join(namedPersons, "tenant-1", "bruno", "profile-homes", "ppf_2")
	for _, dir := range []string{mine, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	roots, done := m.persons.start()
	defer done()
	sorted := func(isos ...confine.DirIsolate) []confine.DirIsolate {
		slices.SortFunc(isos, func(a, b confine.DirIsolate) int { return strings.Compare(a.Root, b.Root) })
		return isos
	}
	// The named HOME is covered whole (its persons folder with it): a child launched in it keeps
	// its own entry of the persons folder, and nothing else of the HOME.
	for name, c := range map[string]struct {
		policy confine.Policy
		want   []confine.DirIsolate
	}{
		"a child launched in the named HOME": {confine.Policy{ReadWrite: []string{mine, filepath.Join(mine, ".config")}},
			sorted(confine.DirIsolate{Root: f.persons}, confine.DirIsolate{Root: gitTrust}, confine.DirIsolate{Root: named, Keep: mine})},
		"Bruno's terminal under the accounts root": {confine.Policy{ReadWrite: []string{f.bruno}},
			sorted(confine.DirIsolate{Root: f.persons, Keep: f.bruno}, confine.DirIsolate{Root: gitTrust}, confine.DirIsolate{Root: named})},
		"a child given nothing there": {confine.Policy{ReadWrite: []string{t.TempDir()}},
			sorted(confine.DirIsolate{Root: f.persons}, confine.DirIsolate{Root: gitTrust}, confine.DirIsolate{Root: named})},
	} {
		got, uncovered, err := personsCover(LaunchSpec{}, c.policy, roots)
		if err != nil || len(uncovered) > 0 || !slices.Equal(got, c.want) {
			t.Errorf("%s: cover %+v (uncovered %+v, %v), want %+v", name, got, uncovered, err, c.want)
		}
	}
}

// A person's ordinary folder whose path has a component named .persons is a folder like any
// other: the roots of people's homes are what the engine knows, never a name found in a path,
// so a session there starts as on 1.0.1 and nothing of it is covered.
func TestAFolderNamedLikeThePersonsFolderIsAnOrdinaryFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{filepath.Join(root, "work", ".persons", "crm"), filepath.Join(root, "work", ".persons", "a", "b")} {
		if err := os.MkdirAll(project, 0o700); err != nil {
			t.Fatal(err)
		}
		got, uncovered, err := personsCover(LaunchSpec{Dir: project}, confine.Policy{ReadWrite: []string{project}}, nil)
		if err != nil || len(got) > 0 || len(uncovered) > 0 {
			t.Errorf("a session in the folder %s: cover %+v, uncovered %+v, %v; want it to start uncovered", project, got, uncovered, err)
		}
	}
}

// The accounts root's persons folder and git-trust folder are made when the root is bound,
// before any child can start, and both are roots of people's homes from then on; an engine
// without an accounts root names none.
func TestBindingTheAccountsRootMakesItsPersonsFolder(t *testing.T) {
	accounts := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(accounts, 0o700); err != nil {
		t.Fatal(err)
	}
	m := New()
	m.UseAccountsRoot(accounts)
	persons := m.personsRoot()
	gitTrust := m.gitTrustRoot()
	for label, dir := range map[string]string{"persons": persons, "git-trust": gitTrust} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm() != accounthome.ParentMode {
			t.Fatalf("the %s folder after binding the accounts root: %v, %v; want a directory %v", label, info, err, accounthome.ParentMode)
		}
	}
	roots, done := m.persons.start()
	done()
	if len(roots) != 2 || roots[0].path != persons || roots[0].depth != personsEntryDepth || roots[1].path != gitTrust || roots[1].depth != personsEntryDepth {
		t.Fatalf("the roots of people's homes = %+v, want %s and %s", roots, persons, gitTrust)
	}
	if got := New().personsRoot(); got != "" {
		t.Fatalf("an engine without an accounts root names the persons folder %q", got)
	}
	if got := New().gitTrustRoot(); got != "" {
		t.Fatalf("an engine without an accounts root names the git-trust folder %q", got)
	}
	if roots, done := New().persons.start(); len(roots) != 0 {
		t.Fatalf("an engine without an accounts root has roots %+v", roots)
	} else {
		done()
	}
}

// A root of people's homes is never dropped in silence: one that cannot be covered is named
// with its cause, for each kind of cause. A root whose directory is not there, or is no
// directory, holds nothing to hide: it is left out, and nothing makes it again for a child.
func TestPersonsCoverNamesEveryRootItCannotCover(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(base, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(base, "gone", ".persons")
	removed := filepath.Join(base, "removed", ".persons")
	refused := filepath.Join(base, "refused", ".persons")
	fine := filepath.Join(base, "fine", ".persons")
	for _, dir := range []string{removed, refused, fine} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	saved := probeCover
	probeCover = func(dir string) error {
		if dir == refused {
			return errors.New("permission denied")
		}
		return nil
	}
	t.Cleanup(func() { probeCover = saved })
	r := &PersonsRoots{}
	_ = r.name(file, personsEntryDepth, nil)
	_ = r.name(loop, personsEntryDepth, nil)
	_ = r.name(gone, personsEntryDepth, func() error { return errors.New("the named home cannot be opened") })
	_ = r.name(removed, personsEntryDepth, func() error { return os.MkdirAll(removed, 0o700) })
	_ = r.name(refused, personsEntryDepth, nil)
	_ = r.name(fine, personsEntryDepth, nil)
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	roots, done := r.start()
	defer done()
	got, uncovered, err := personsCover(LaunchSpec{}, confine.Policy{}, roots)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{loop: "it could not be resolved"}
	covered := []confine.DirIsolate{{Root: fine}}
	if confine.MountsUnavailable() == nil {
		// Only a host with mount namespaces asks its helper about each root.
		want[refused] = "the mount helper was refused on it: permission denied"
	} else {
		covered = []confine.DirIsolate{{Root: refused}, {Root: fine}}
	}
	if len(uncovered) != len(want) {
		t.Fatalf("uncovered = %+v, want %d roots named", uncovered, len(want))
	}
	for _, u := range uncovered {
		if !strings.HasPrefix(u.cause, want[u.root]) {
			t.Errorf("%s: cause %q, want %q", u.root, u.cause, want[u.root])
		}
	}
	if !slices.Equal(got, covered) {
		t.Errorf("cover %+v, want %+v", got, covered)
	}
	if _, err := os.Lstat(removed); err == nil {
		t.Errorf("a child's start made %s again", removed)
	}
	reason := uncoveredReason(uncovered)
	for root := range want {
		if !strings.Contains(reason, "persons folder "+root) {
			t.Errorf("the reason %q does not name the persons folder %s", reason, root)
		}
	}
}

// A root that is named while children run (an administrator names a HOME for a new profile) is not
// covered for the children started before it: on a server of several people no home there is
// used until they have ended. A root that was named before every child is used at once, and a server of
// one person is not held.
func TestAPersonsRootNamedLateIsNotUsedWhileOlderChildrenRun(t *testing.T) {
	base := t.TempDir()
	early, late := filepath.Join(base, "early"), filepath.Join(base, "late")
	r := &PersonsRoots{}
	_ = r.name(early, personsEntryDepth, nil)
	_, older := r.start()
	_ = r.name(late, personsEntryDepth, nil)
	_, newer := r.start()
	defer newer()
	people := func(n int) {
		saved := serverPeople.Load()
		UseServerPeople(func(context.Context, int) (int, bool, error) { return n, n > 1, nil })
		t.Cleanup(func() { serverPeople.Store(saved) })
	}
	people(2)
	ctx := context.Background()
	home := filepath.Join(late, "tenant-1", "ana", "profile-homes", "ppf_1")
	err := r.admit(ctx, home)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, late) || !strings.Contains(re.msg, "1 confined program") {
		t.Fatalf("a home in a root that was named after a running child = %v, want a 409 naming %s and the one program", err, late)
	}
	if err := r.admit(ctx, filepath.Join(early, "tenant-1", "ana", "home")); err != nil {
		t.Fatalf("a home in a root every child has covered: %v", err)
	}
	people(1)
	if err := r.admit(ctx, home); err != nil {
		t.Fatalf("a server of one person: %v", err)
	}
	people(2)
	older()
	older() // ending a count twice is one end
	if err := r.admit(ctx, home); err != nil {
		t.Fatalf("once the older child has ended: %v", err)
	}
}

// childStartsRead are the packages that start a child for a person, or start one in the
// engine that serves people: TestEveryLaunchNamesThePersonsFolder reads every child start in
// them. A package this tree does not ship has nothing to read.
var childStartsRead = []string{
	"modules/sessions", "cmd/olivares", "cmd/olivares/internal/toolinstall", "cmd/olivares/internal/agenttoolsapi",
	"connectors/mcp", "connectors/gitpublish", "modules/skills", "modules/sandbox",
	"core/runtime", "core/runtime/documents", "core/runtime/executor", "core/runtime/sandboxrt",
}

// childStarts is every function of those packages that starts a child, and where it stands
// against the wall: inside (its child gets every root of people's homes covered), or outside,
// with why it cannot reach a second person's home.
var childStarts = map[string]string{
	// Inside: the funnel and the runners it hands its spec to.
	"modules/sessions:Module.launch":          "inside: the funnel; it hands the runner the engine's persons roots",
	"modules/sessions:Module.confinedCommand": "inside: the funnel; it hands procRunner.command the engine's persons roots",
	"modules/sessions:procRunner.Launch":      "inside: the runner itself; its spec came through Module.launch",
	"modules/sessions:procRunner.command":     "inside: the runner itself, which computes the cover (a spec with no confinement starts unconfined, as before)",
	"modules/sessions:containerRouter.Launch": "inside: hands its spec, which came through Module.launch, to the container or the native runner",
	"modules/sessions:containerRunner.Launch": "inside a container: the session sees only the binds its launch names, never a persons folder whole",
	"modules/sessions:sessionScope":           "inside: wraps a command procRunner.command already confined, in a systemd scope",
	"cmd/olivares:launchManagedStdio":         "inside: an MCP server's probe through procRunner, with the process's persons roots (UsePersonsRoots)",
	"modules/sessions:officialLocal.Launch":   "outside: the official CLI driver's spec carries no confinement (no namespace to cover); it runs no session of a person on this server",
	"modules/sessions:officialLocal.Resume":   "outside: calls officialLocal.Launch",
	// Inside, through ConfinedToolCommand / coverPeoplesHomes (Landlock + mount cover, counted in PersonsRoots).
	"modules/sessions:folderGit.start":              "inside: the engine's own git in a session folder (Landlock + coverPeoplesHomes, counted in PersonsRoots); hooks, fsmonitor, transports and filters are off",
	"modules/sessions:gitCommand":                   "inside: the engine's own git through coverPeoplesHomes (Landlock + mount cover, counted in PersonsRoots); hooks, fsmonitor, transports and filters are off",
	"modules/sessions:var toolChildCommand":         "inside: builds the confined command of ConfinedToolCommand before coverPeoplesHomes covers people's homes",
	"cmd/olivares:confinedToolCommand":              "inside: tool sign-ins, probes, model servers and version checks through sessions.ConfinedToolCommand (Landlock + coverPeoplesHomes, counted in PersonsRoots)",
	"cmd/olivares/internal/toolinstall:newProbeCmd": "inside: a downloaded tool's version probe, through confinedToolCommand (Landlock + coverPeoplesHomes, counted in PersonsRoots); fixed arguments, no person's input",
	// Outside: the engine's own helpers and administrator tools, which run no code a person wrote and take no person's path.
	"modules/sessions:checkCodexBoundProviderConfig":                   "outside: macOS only, osascript with a fixed script",
	"modules/sessions:ContainerRuntime.queryImage":                     "outside: the container runtime's own CLI with fixed arguments",
	"modules/sessions:containerRunner.remove":                          "outside: the container runtime's own CLI with fixed arguments",
	"modules/sessions:containerGroupOf":                                "outside: the container runtime's own CLI with fixed arguments",
	"modules/sessions:Module.CheckCeilings":                            "outside: a fixed probe of the host's systemd",
	"modules/sessions:hostStopping":                                    "outside: asks the host's systemd whether it is going down, with fixed arguments",
	"modules/sessions:linkProgram":                                     "outside: the system's readlink or ln on plain names in a directory the engine holds open; it follows no path, and the engine judges where a link leads",
	"modules/sessions:installGitGuard":                                 "outside: runs the host's git --exec-path with fixed arguments during guard staging; no repository or person's code runs",
	"modules/sessions:driftGitTo":                                      "outside: git that only reads a session's folder for its approval, with hooks, fsmonitor, transports and system/global config off (approval_workspace_drift_state.go); matches git_census_test.go",
	"modules/sessions:Module.gitTrustInspect":                          "outside: the engine's own git reading a repository's configuration, confined by Landlock to that folder and its linked Git directories",
	"modules/sessions:confineUnheldGit":                                "outside: starts nothing; confines in place a git its caller built (gitCommand covers people's homes)",
	"modules/sessions:retirePersonHomesInDomain":                       "outside: the engine's own helper, paths re-validated through the accounts root's handle",
	"cmd/olivares:startNetworkGit":                                     "outside: the engine's own git for publishing and skill import, confined by Landlock or its SELinux domain where enforced",
	"cmd/olivares:sandboxedRichDocExtractor.Extract":                   "outside: the engine's own parser on a document's bytes over stdin, jailed; it runs no code a person wrote and takes no path",
	"cmd/olivares/internal/toolinstall:GPGVerifier.run":                "outside: gpg on a download's signature, fixed arguments",
	"cmd/olivares/internal/agenttoolsapi:Module.startOllama":           "outside: the model server, one for everyone; no person's code runs in it",
	"cmd/olivares/internal/agenttoolsapi:inspectOllamaContainer":       "outside: the container runtime's own CLI with fixed arguments",
	"cmd/olivares/internal/agenttoolsapi:Module.removeOllamaContainer": "outside: the container runtime's own CLI with fixed arguments",
	"connectors/mcp:newStdioTransport":                                 "outside: an administrator's configured MCP server, introspected only (it lists, never calls a tool), so no person's request reaches it",
	"connectors/gitpublish:Executor.execWith":                          "outside: the engine's own git on a repository it staged, hooks off; no code a person wrote",
	"connectors/gitpublish:Executor.readDiff":                          "outside: the engine's own git on a repository it staged, hooks off; no code a person wrote",
	"modules/skills:boundedGitCommand":                                 "outside: the engine's own git for skill sources an administrator named",
	"modules/sandbox:ContainerMachines.command":                        "outside: the container runtime's own CLI for sandbox machines",
	"modules/sandbox:PodmanService.systemdRun":                         "outside: starts rootless podman's user systemd unit with engine-owned arguments; no person's code runs",
	"core/runtime:Runtime.dispense":                                    "outside: the plugin loader; an administrator-admitted, digest-pinned plugin, jailed",
	"core/runtime/documents:MarkdownWithOCR":                           "outside: the documents converter, confined, on a document's bytes over stdin; it takes no path",
	"core/runtime/executor:execRunner.run":                             "outside: an administrator's infrastructure tool (OpenTofu, git) with an explicit environment",
	"core/runtime/sandboxrt:execRunner.run":                            "outside: an administrator's infrastructure tool, with per-plugin confinement",
	"core/runtime/sandboxrt:guestCommand":                              "outside: the red team's probe, this same binary, confined, offline and with nothing writable; it runs no code a person wrote and takes no path",
	// Not for a person: the command line's administrator commands and the engine's maintenance.
	"cmd/olivares:activateAtStart":                  "not for a person: the server's own startup activation with an administrator's key file",
	"cmd/olivares:defaultDoctorDeps":                "not for a person: olivares doctor's fixed probes",
	"cmd/olivares:isPaidPackageInstalled":           "not for a person: a package query",
	"cmd/olivares:listPGArchive":                    "not for a person: a database tool in a backup",
	"cmd/olivares:pgRestoreListWithoutProvisioned":  "not for a person: a database tool in a restore",
	"cmd/olivares:printPGFolders":                   "not for a person: a database tool in a backup",
	"cmd/olivares:probeCommand":                     "not for a person: olivares upgrade's version probe",
	"cmd/olivares:probeVolumeExec":                  "not for a person: an activation probe",
	"cmd/olivares:probeVolumeExecOS":                "not for a person: an activation noexec probe on an engine-owned probe descriptor",
	"cmd/olivares:reloadEngine":                     "not for a person: systemctl reload-or-restart after an administrator's activation change",
	"cmd/olivares:runActivateCmd":                   "not for a person: an administrator's activation",
	"cmd/olivares:runDRTreeChild":                   "not for a person: the engine's own backup helper",
	"cmd/olivares:runDeactivateCmd":                 "not for a person: an administrator's deactivation",
	"cmd/olivares:runLiveEditionSwitch":             "not for a person: an administrator's edition switch",
	"cmd/olivares:runPgDumpInto":                    "not for a person: a database tool in a backup",
	"cmd/olivares:runPgRestoreInto":                 "not for a person: a database tool in a restore",
	"cmd/olivares:runPgRestoreViaFilteredPsql":      "not for a person: a database tool in a restore",
	"cmd/olivares:runSecurityDrillSubprocess":       "not for a person: olivares security drill",
	"cmd/olivares:runSelfAs":                        "not for a person: the engine's own binary as its service user",
	"cmd/olivares:runSelfUpgrade":                   "not for a person: olivares upgrade",
	"cmd/olivares:supportBundleOptions.collectLogs": "not for a person: an administrator's support bundle",
	"cmd/olivares:switchToLicensedBuild":            "not for a person: an administrator's edition switch",
	"cmd/olivares:var applianceUnitJournal":         "not for a person: olivares activate reads the systemd journal of one of the server's own two license units, fixed arguments; it opens no person's home",
	"cmd/olivares:var folderDefaultSELinuxType":     "not for a person: matchpathcon query of default SELinux file context during restore",
	"cmd/olivares:var isEditionSwitchPathEnabled":   "not for a person: a systemctl query",
	"cmd/olivares:var isEditionSwitchPathFailed":    "not for a person: a systemctl query",
	"cmd/olivares:var labelRestoredFolders":         "not for a person: SELinux labels after a restore",
	"cmd/olivares:var restoreSELinuxLabels":         "not for a person: SELinux labels after a restore",
	"cmd/olivares:var runBinaryOTAUpgrade":          "not for a person: olivares upgrade",
	"cmd/olivares:var runPackageQuery":              "not for a person: a package query",
	"cmd/olivares:var startApplianceUnit":           "not for a person: systemctl start of one of two constant units, after an administrator's activation",
	"cmd/olivares:var startUnit":                    "not for a person: systemctl start of the rollback unit",
}

// The engine starts a child for a person only through Module.launch (a runner) or
// Module.confinedCommand (a child it starts itself), which hand the runner every root of
// people's homes. This reads the source of every package that starts a child: each child start
// is in childStarts, inside the wall or outside it with why; a new one fails here until it is
// placed.
func TestEveryLaunchNamesThePersonsFolder(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var offenders []string
	for _, dir := range childStartsRead {
		files, err := filepath.Glob(filepath.Join(root, dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			check := func(key string, body ast.Node) {
				ast.Inspect(body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || !startsAChild(dir, call) {
						return true
					}
					if childStarts[dir+":"+key] == "" {
						offenders = append(offenders, fset.Position(call.Pos()).String()+" in "+dir+":"+key)
					}
					return true
				})
			}
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Body != nil {
						check(funcKey(d), d.Body)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if vs, ok := spec.(*ast.ValueSpec); ok && len(vs.Names) > 0 {
							for _, v := range vs.Values {
								check("var "+vs.Names[0].Name, v)
							}
						}
					}
				}
			}
		}
	}
	if len(offenders) > 0 {
		t.Fatalf("these start a child that childStarts does not place; go through Module.launch or Module.confinedCommand, or name it outside the wall with why it cannot reach a second person's home:\n%s",
			strings.Join(offenders, "\n"))
	}
}

// startsAChild reports a call that starts a child: exec.Command, a confine command
// constructor, a runner's Launch(ctx, spec), or in the sessions package procRunner.command.
func startsAChild(dir string, call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	name := sel.Sel.Name
	if pkg, ok := sel.X.(*ast.Ident); ok {
		switch pkg.Name {
		case "exec":
			return name == "Command" || name == "CommandContext"
		case "confine":
			return strings.HasPrefix(name, "Command") || strings.HasPrefix(name, "EngineCommand")
		}
	}
	if len(call.Args) != 2 {
		return false
	}
	return name == "Launch" || (dir == "modules/sessions" && name == "command")
}

func funcKey(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if idx, ok := t.(*ast.IndexExpr); ok {
		t = idx.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// A child the composition root starts itself (an MCP server's probe) names no roots in its spec:
// the process's (UsePersonsRoots) are covered for it all the same, and named twice (the spec's
// and the process's) a root is covered once.
func TestPersonsCoverCoversTheProcessPersonsFolder(t *testing.T) {
	f := newCoverFixture(t)
	prev := processPersonsRoots.Load()
	t.Cleanup(func() { processPersonsRoots.Store(prev) })
	r := &PersonsRoots{}
	_ = r.name(f.persons, personsEntryDepth, nil)
	UsePersonsRoots(r)
	for name, spec := range map[string]LaunchSpec{
		"a spec naming none": {Dir: t.TempDir()},
		"a spec naming them": {PersonsRoots: r},
	} {
		var roots []personsRootEntry
		for _, each := range personsRootsOf(spec) {
			named, done := each.start()
			roots = append(roots, named...)
			done()
		}
		got, uncovered, err := personsCover(spec, confine.Policy{}, roots)
		if err != nil || len(uncovered) > 0 {
			t.Fatal(err, uncovered)
		}
		if want := []confine.DirIsolate{{Root: f.persons}}; !slices.Equal(got, want) {
			t.Fatalf("%s: cover %+v, want %+v", name, got, want)
		}
	}
}

// profileHomesFixture is the own-key profile homes folder (<data>/profile-homes) with Ana's and
// Bruno's homes, each on a profile with their own key, and a retired home.
type profileHomesFixture struct {
	root, ana, bruno, retired string
}

func newProfileHomesFixture(t *testing.T) profileHomesFixture {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(data, "profile-homes")
	f := profileHomesFixture{
		root:    root,
		ana:     filepath.Join(root, "ppf_ana"),
		bruno:   filepath.Join(root, "ppf_bruno"),
		retired: filepath.Join(root, retiredProfileHomesDir, "ppf_old"),
	}
	for _, dir := range []string{filepath.Join(f.ana, ".claude"), filepath.Join(f.bruno, ".claude"), f.retired} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// The own-key profile homes folder is covered in every confined child like the persons folder:
// a child given nothing there sees none of it, a session on Ana's own-key profile keeps her home
// alone, and Bruno's home and the retired ones do not exist for either.
func TestProfileHomesCoverKeepsOnlyTheChildsOwnHome(t *testing.T) {
	f := newProfileHomesFixture(t)
	folder := t.TempDir()
	cases := []struct {
		name   string
		policy confine.Policy
		keep   string
	}{
		{"a child given nothing there (a terminal, the engine's git, a probe)", confine.Policy{ReadWrite: []string{folder}}, ""},
		{"Ana's session on her own key", confine.Policy{ReadWrite: []string{folder, f.ana, filepath.Join(f.ana, ".claude")}}, f.ana},
		{"Ana's tool login (its configuration folder only)", confine.Policy{ReadWrite: []string{filepath.Join(f.ana, ".claude")}}, filepath.Join(f.ana, ".claude")},
	}
	for _, c := range cases {
		got, err := homesCover(LaunchSpec{Dir: folder}, c.policy, f.root)
		if err != nil {
			t.Fatalf("%s: personsCover: %v", c.name, err)
		}
		want := []confine.DirIsolate{{Root: f.root, Keep: c.keep}}
		if !slices.Equal(got, want) {
			t.Errorf("%s: cover %+v, want %+v", c.name, got, want)
		}
		for _, iso := range got {
			for _, foreign := range []string{f.bruno, f.retired} {
				if iso.Keep != "" && pathsOverlap(iso.Keep, foreign) {
					t.Errorf("%s: keeps %q, which reaches %q", c.name, iso.Keep, foreign)
				}
			}
		}
	}
}

// A child whose grants would reach the own-key profile homes folder itself, or two profiles'
// homes, is refused rather than shown more of it.
func TestProfileHomesCoverRefusesAGrantAboveOneHome(t *testing.T) {
	f := newProfileHomesFixture(t)
	for name, policy := range map[string]confine.Policy{
		"the folder itself":      {ReadOnly: []string{f.root}},
		"two profiles' homes":    {ReadWrite: []string{f.ana, f.bruno}},
		"a home and the retired": {ReadWrite: []string{f.ana, f.retired}},
	} {
		_, err := homesCover(LaunchSpec{}, policy, f.root)
		var re *runErr
		if !errors.As(err, &re) || !strings.Contains(re.Error(), "than one home in it") {
			t.Errorf("%s: personsCover = %v, want the refusal of more than one home", name, err)
		}
	}
}

// A child the composition root starts outside the runner names no registry in its spec: the
// own-key profile homes folder of the process's registry (UsePersonsRoots) is covered for it all
// the same, once however often it is named.
func TestProfileHomesCoverCoversTheProcessFolder(t *testing.T) {
	f := newProfileHomesFixture(t)
	r := &PersonsRoots{}
	_ = r.name(f.root, homeEntryDepth, nil)
	prev := processPersonsRoots.Load()
	t.Cleanup(func() { processPersonsRoots.Store(prev) })
	UsePersonsRoots(r)
	got, err := homesCover(LaunchSpec{Dir: t.TempDir()}, confine.Policy{ReadWrite: []string{f.bruno}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []confine.DirIsolate{{Root: f.root, Keep: f.bruno}}; !slices.Equal(got, want) {
		t.Fatalf("cover %+v, want %+v", got, want)
	}
	got, err = homesCover(LaunchSpec{PersonsRoots: r}, confine.Policy{}, f.root)
	if err != nil || len(got) != 1 || got[0].Keep != "" {
		t.Fatalf("cover %+v, %v; want the folder once, nothing kept", got, err)
	}
}

// The engine names its homes folders as roots of people's homes as they are bound, and makes them
// before any child (MakeHomesFolders): a child the engine starts has each covered.
func TestTheEngineNamesTheOwnKeyProfileHomesFolder(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := DataDirHomesFolders(data)
	m := New()
	m.UseProfileHomesRoot(folders[0])
	m.UseToolLoginsRoot(folders[1])
	for _, root := range folders[:2] {
		if _, err := os.Stat(root); err == nil {
			t.Fatalf("binding %s made it: an offline reader (olivares doctor) binds it too and changes nothing", root)
		}
	}
	m.MakeHomesFolders() // as boot does once they are bound, and the module's start again
	var got LaunchSpec
	_, _ = m.launch(context.Background(), specRecorder{&got}, LaunchSpec{Program: "true"})
	if got.PersonsRoots != m.PersonsRoots() {
		t.Fatal("Module.launch did not hand the engine's roots of people's homes")
	}
	for _, root := range folders[:2] {
		if !slices.Contains(m.PersonsRoots().paths(), root) {
			t.Errorf("the engine did not name %s", root)
		}
		if info, err := os.Stat(root); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("%s was not made 0700: %v %v", root, info, err)
		}
	}
}

// homesCover is the cover the runner gives a child of spec, with folders named as homes folders
// (each entry one directory down) besides the roots spec and the process name.
func homesCover(spec LaunchSpec, policy confine.Policy, folders ...string) ([]confine.DirIsolate, error) {
	var roots []personsRootEntry
	if len(folders) > 0 {
		r := &PersonsRoots{}
		for _, f := range folders {
			_ = r.name(f, homeEntryDepth, nil)
		}
		named, done := r.start()
		defer done()
		roots = append(roots, named...)
	}
	for _, r := range personsRootsOf(spec) {
		named, done := r.start()
		defer done()
		roots = append(roots, named...)
	}
	got, _, err := personsCover(spec, policy, roots)
	return got, err
}

// specRecorder is a runner that keeps the spec it is handed and starts nothing.
type specRecorder struct{ spec *LaunchSpec }

func (r specRecorder) Launch(_ context.Context, spec LaunchSpec) (Process, error) {
	*r.spec = spec
	return nil, errors.New("not started")
}

// The other homes folders of the data directory are covered the same way: a tenant's own logins
// of the tools (<data>/tool-logins/<tenant>/<driver>) keep that tenant's folder alone, and a
// session's private HOME (<data>/session-skill-homes/<session>/home) keeps that session's alone.
func TestHomesFoldersCoverKeepOneHomeEach(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := DataDirHomesFolders(data)
	logins, skills := folders[1], folders[2]
	acme := filepath.Join(logins, "tenant-acme", "claude", ".claude")
	other := filepath.Join(logins, "tenant-other", "claude", ".claude")
	mine := filepath.Join(skills, "ses_1", "home")
	theirs := filepath.Join(skills, "ses_2", "home")
	for _, dir := range append([]string{acme, other, mine, theirs}, folders...) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	got, err := homesCover(LaunchSpec{},
		confine.Policy{ReadWrite: []string{acme, filepath.Dir(acme), mine}}, folders...)
	if err != nil {
		t.Fatal(err)
	}
	want := []confine.DirIsolate{
		{Root: folders[0]},
		{Root: skills, Keep: mine},
		{Root: logins, Keep: filepath.Dir(acme)},
	}
	slices.SortFunc(want, func(a, b confine.DirIsolate) int { return strings.Compare(a.Root, b.Root) })
	if !slices.Equal(got, want) {
		t.Fatalf("cover %+v, want %+v", got, want)
	}
	// Two tenants' logins, or two sessions' HOMEs, are more than one home.
	for name, policy := range map[string]confine.Policy{
		"two tenants' logins": {ReadWrite: []string{acme, other}},
		"two sessions' HOMEs": {ReadWrite: []string{mine, theirs}},
	} {
		if _, err := homesCover(LaunchSpec{}, policy, folders...); err == nil {
			t.Errorf("%s: no refusal", name)
		}
	}
}
