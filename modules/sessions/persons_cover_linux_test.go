// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// ANOTHER PERSON'S HOMES DO NOT EXIST FOR A PERSON'S CHILD.
//
// Ana and Bruno each have a home on a shared profile in the persons folder. Bruno's session,
// Bruno's terminal and a child of his given nothing there (as the engine's git) run confined,
// as the runner starts them. Without the persons cover (the product before it), Landlock denies
// them listing and reading Ana's home, but stat(2) by its path answers, and says it is there;
// with it, Ana's home and her file are not in their view at all, while Bruno keeps his own.
// The roots come from what the engine knows (LaunchSpec.PersonsRoots), never from a child's
// grants: a spec that names none shows the product before the cover.
func TestAPersonsChildCannotFindAnotherPersonsHome(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	tenant := filepath.Join(data, "accounts", ".persons", "tenant-acme")
	ana := filepath.Join(tenant, "ana", "profile-homes", "ppf_1")
	brunoProfile := filepath.Join(tenant, "bruno", "profile-homes", "ppf_1")
	brunoHome := filepath.Join(tenant, "bruno", "home")
	folder := filepath.Join(root, "folders", "eng")
	for _, dir := range []string{filepath.Join(ana, ".config", "opencode"), filepath.Join(brunoProfile, ".config", "opencode"), brunoHome, folder} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	note := filepath.Join(ana, ".config", "opencode", "note.txt")
	if err := os.WriteFile(note, []byte("ana's"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{"/etc/olivares", data}, true), WithCredentialDataDir(data))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	serverOfPeople(t, nil, 2)

	session := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Person: personOf("tenant-acme", "bruno", "user:bruno"),
		Confinement: m.sessionConfinement(folder, &ProviderHomeSnapshot{
			ConfigHome: filepath.Join(brunoProfile, ".config", "opencode"), UserHome: brunoProfile}, PresetAsk)}
	terminal := m.terminalSpec(&resolvedWorkspace{rootReal: folder}, brunoHome)
	terminal.WaitDelay = 2 * time.Second
	given := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: m.sessionConfinement(folder, nil, PresetNone)}

	foreign := []isolationProbe{
		{Name: "Ana's home (stat)", Kind: "stat", Path: ana},
		{Name: "Ana's person folder (stat)", Kind: "stat", Path: filepath.Dir(filepath.Dir(ana))},
		{Name: "Ana's file (stat)", Kind: "stat", Path: note},
		{Name: "Ana's file (read)", Kind: "read", Path: note},
		{Name: "the tenant's persons (list)", Kind: "list", Path: tenant},
	}
	// The product before the cover: the path answers stat, though nothing can be read.
	before := runProbes(t, given, foreign)
	if got := before["Ana's home (stat)"]; got != outcomeReached {
		t.Errorf("a child given nothing there, without the cover: stat of Ana's home = %s; this test no longer shows what the cover closes", got)
	}
	for _, p := range foreign[3:] {
		if got := before[p.Name]; got == outcomeReached {
			t.Errorf("a child given nothing there, without the cover, reached %s", p.Name)
		}
	}

	for who, c := range map[string]struct {
		spec LaunchSpec
		own  string
	}{
		"Bruno's session":                   {session, brunoProfile},
		"Bruno's terminal":                  {terminal, brunoHome},
		"Bruno's child given nothing there": {given, ""},
	} {
		// The runner is handed the engine's roots for every child (Module.launch, Module.confinedCommand).
		spec := c.spec
		spec.PersonsRoots = m.PersonsRoots()
		probes := foreign
		if c.own != "" {
			probes = append(append([]isolationProbe{}, foreign...), isolationProbe{Name: "its own home (list)", Kind: "list", Path: c.own})
		}
		after := runProbes(t, spec, probes)
		for _, p := range foreign[:3] {
			if got := after[p.Name]; got != outcomeAbsent {
				t.Errorf("%s: %s = %s, want %s (not in its view)", who, p.Name, got, outcomeAbsent)
			}
		}
		for _, p := range foreign[3:] {
			if got := after[p.Name]; got == outcomeReached {
				t.Errorf("%s reached %s", who, p.Name)
			}
		}
		if c.own != "" {
			if got := after["its own home (list)"]; got != outcomeReached {
				t.Errorf("%s lost its own home: %s", who, got)
			}
		}
	}
}

// personsWall is a server of two people with an accounts root and a HOME an administrator
// named for a shared profile, as the engine binds them: Bruno's homes under the accounts root.
type personsWall struct {
	m                              *Module
	root, data, tenant, folder     string
	brunoHome, brunoProfile, named string
}

func newPersonsWall(t *testing.T) personsWall {
	t.Helper()
	requireIsolationHost(t)
	requireSessionMounts(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := personsWall{root: root, data: filepath.Join(root, "data"), folder: filepath.Join(root, "folders", "eng"), named: filepath.Join(root, "named-home")}
	w.tenant = filepath.Join(w.data, "accounts", ".persons", "tenant-acme")
	w.brunoHome = filepath.Join(w.tenant, "bruno", "home")
	w.brunoProfile = filepath.Join(w.tenant, "bruno", "profile-homes", "ppf_1")
	for _, dir := range []string{filepath.Join(w.data, "accounts"), w.folder, w.named} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.m = New(WithConfinement([]string{"/etc/olivares", w.data}, true), WithCredentialDataDir(w.data))
	w.m.UseAccountsRoot(filepath.Join(w.data, "accounts"))
	serverOfPeople(t, nil, 2)
	return w
}

// makeBruno makes Bruno's homes under the accounts root.
func (w personsWall) makeBruno(t *testing.T) {
	t.Helper()
	for _, dir := range []string{w.brunoHome, filepath.Join(w.brunoProfile, ".config", "opencode")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// brunosSession is Bruno's session on a shared profile whose home is under the accounts root.
func (w personsWall) brunosSession() LaunchSpec {
	return LaunchSpec{Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Person: personOf("tenant-acme", "bruno", "user:bruno"), PersonsRoots: w.m.PersonsRoots(),
		Confinement: w.m.sessionConfinement(w.folder, &ProviderHomeSnapshot{
			ConfigHome: filepath.Join(w.brunoProfile, ".config", "opencode"), UserHome: w.brunoProfile}, PresetAsk)}
}

// A HOME an administrator named for a shared profile keeps each launcher's home under
// <HOME>/.persons. Once the engine knows the profile, that folder is covered for every
// confined child, whatever it was launched for: Bruno's terminal, Bruno's session on another
// profile and a child given nothing there do not find Ana's home in it, while they find Bruno's
// own and nothing of another entry under the accounts root.
func TestANamedHomesPersonsFolderIsCoveredForEveryChild(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	w.m.namePersonsRootOf(ProviderProfile{Ref: "ppf_2", Driver: providerDriverOpenCode, AuthSource: AuthSourceManagedInjection, UserHome: w.named})
	anaNamed := filepath.Join(w.named, ".persons", "tenant-acme", "ana", "profile-homes", "ppf_2")
	if err := os.MkdirAll(filepath.Join(anaNamed, ".config", "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	terminal := w.m.terminalSpec(&resolvedWorkspace{rootReal: w.folder}, w.brunoHome)
	terminal.WaitDelay = 2 * time.Second
	given := LaunchSpec{Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: w.m.sessionConfinement(w.folder, nil, PresetNone)}
	probes := []isolationProbe{
		{Name: "Ana's home in the named HOME (stat)", Kind: "stat", Path: anaNamed},
		{Name: "Ana's person folder in the named HOME (stat)", Kind: "stat", Path: filepath.Dir(filepath.Dir(anaNamed))},
		{Name: "Bruno's home under the accounts root, another entry (stat)", Kind: "stat", Path: w.brunoProfile},
	}
	for who, spec := range map[string]LaunchSpec{
		"Bruno's terminal":                        terminal,
		"Bruno's session on another profile":      w.brunosSession(),
		"Bruno's child given nothing there":       given,
		"Bruno's child, with the process's roots": given,
	} {
		spec.PersonsRoots = w.m.PersonsRoots() // as Module.launch and Module.confinedCommand hand them
		if strings.HasSuffix(who, "process's roots") {
			spec.PersonsRoots = nil
			prev := processPersonsRoots.Load()
			UsePersonsRoots(w.m.PersonsRoots()) // as boot.go names them
			t.Cleanup(func() { processPersonsRoots.Store(prev) })
		}
		got := runProbes(t, spec, probes)
		for _, p := range probes[:2] {
			if got[p.Name] != outcomeAbsent {
				t.Errorf("%s: %s = %s, want %s (the named HOME's persons folder is not covered for this child)", who, p.Name, got[p.Name], outcomeAbsent)
			}
		}
		t.Logf("%s: %v", who, got)
	}
}

// confinedShell starts script in a confined shell as the runner starts a child and returns its
// process; lines come on Output.
func confinedShell(t *testing.T, ctx context.Context, spec LaunchSpec, script string, env ...EnvVar) Process {
	t.Helper()
	spec.Program, spec.Args = "/bin/sh", []string{"-c", script}
	spec.Env = append(spec.Env, env...)
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("the confined shell: %v", err)
	}
	return proc
}

// shellOutput is everything proc printed, once it has ended.
func shellOutput(proc Process, onLine func(string)) string {
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
		if onLine != nil {
			onLine(string(f.Data))
		}
	}
	_, _ = proc.Wait()
	return out.String()
}

// The persons folder exists from the moment the accounts root is bound, before any child: a
// child started before anybody's first home is made (a long session on a profile whose home is
// elsewhere) has it covered, and does not find Ana's home made while it runs. A child started
// afterwards does not either.
func TestAChildStartedBeforeTheFirstHomeDoesNotFindIt(t *testing.T) {
	w := newPersonsWall(t)
	ana := filepath.Join(w.tenant, "ana", "profile-homes", "ppf_1")
	given := LaunchSpec{Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: w.m.sessionConfinement(w.folder, nil, PresetNone), PersonsRoots: w.m.PersonsRoots()}
	const script = `echo started; n=0; while [ ! -e go ] && [ $n -lt 300 ]; do sleep 0.1; n=$((n+1)); done
if [ -e "$ANA" ]; then echo ana=reached; else echo ana=absent; fi`
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	run := func(release func()) string {
		proc := confinedShell(t, ctx, given, script, EnvVar{Name: "ANA", Value: ana})
		return shellOutput(proc, func(line string) {
			if strings.Contains(line, "started") {
				release()
			}
		})
	}
	early := run(func() {
		// Ana's first session on a shared profile: the engine makes her home now.
		if err := os.MkdirAll(filepath.Join(ana, ".config", "opencode"), 0o700); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(filepath.Join(w.folder, "go"), nil, 0o600); err != nil {
			t.Error(err)
		}
	})
	late := run(func() {})
	t.Logf("started before Ana's home existed:\n%s\nstarted after:\n%s", early, late)
	if !strings.Contains(late, "ana=absent") {
		t.Errorf("a child started after Ana's home exists: %q, want ana=absent", late)
	}
	if !strings.Contains(early, "ana=absent") {
		t.Errorf("a child started before Ana's home existed finds it once made: %q, want ana=absent", early)
	}
}

// What a confined child inherits must not lead around the cover: a descriptor or a working
// directory opened in the engine's mount namespace still sees the engine's mounts, where the
// persons folder is not covered. The child holds its folder (ConfinementFolder), as a session
// does, climbs from every descriptor it has, from its working directory and from its init's,
// and asks for Ana's home.
func TestNoInheritedDescriptorLeadsAroundTheCover(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	ana := filepath.Join(w.tenant, "ana", "profile-homes", "ppf_1")
	if err := os.MkdirAll(ana, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := confine.OpenDirectory(w.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	session := w.brunosSession()
	session.ConfinementFolder = held
	const script = `UP=../../../../../../../../../../../../../../../../../../../..
for fd in /proc/self/fd/* /proc/1/fd/*; do
  echo "fd $fd -> $(readlink "$fd" 2>/dev/null)"
  if [ -e "$fd/$UP$ANA" ]; then echo "leak=$fd"; fi
done
for from in . /proc/self/cwd /proc/1/cwd /proc/self/root /proc/1/root /proc/$PPID/cwd /proc/$PPID/root; do
  if [ -e "$from/$UP$ANA" ]; then echo "leak=$from"; fi
done
if [ -e "$ANA" ]; then echo ana=reached; else echo ana=absent; fi
if [ -d "$OWN" ]; then echo own=reached; else echo own=absent; fi
echo done`
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out := shellOutput(confinedShell(t, ctx, session, script, EnvVar{Name: "ANA", Value: ana}, EnvVar{Name: "OWN", Value: w.brunoProfile}), nil)
	t.Logf("the child's descriptors and probes:\n%s", out)
	if !strings.Contains(out, "done") {
		t.Fatalf("the probe did not finish:\n%s", out)
	}
	if strings.Contains(out, "leak=") || !strings.Contains(out, "ana=absent") {
		t.Errorf("a path around the cover reaches Ana's home:\n%s", out)
	}
	if !strings.Contains(out, "own=reached") {
		t.Errorf("the child lost its own home:\n%s", out)
	}
}

// A child of the child that makes a user and mount namespace of its own holds every
// capability there. It must not be able to lift the cover (umount), nor bind the accounts
// directory elsewhere without it.
func TestANestedNamespaceCannotLiftTheCover(t *testing.T) {
	w := newPersonsWall(t)
	w.makeBruno(t)
	ana := filepath.Join(w.tenant, "ana", "profile-homes", "ppf_1")
	if err := os.MkdirAll(ana, 0o700); err != nil {
		t.Fatal(err)
	}
	const script = `command -v unshare >/dev/null || { echo no-unshare; echo done; exit 0; }
unshare -Urm sh -c '
  echo "nested: uid=$(id -u)"
  umount "$PERSONS" 2>&1 | sed "s/^/umount: /"
  umount -l "$PERSONS" 2>&1 | sed "s/^/umount -l: /"
  mkdir -p x && mount --bind "$ACCOUNTS" x 2>&1 | sed "s/^/bind: /"
  mount --rbind "$ACCOUNTS" x 2>&1 | sed "s/^/rbind: /"
  if [ -e "$ANA" ]; then echo nested-ana=reached; else echo nested-ana=absent; fi
  if [ -e "x/.persons/tenant-acme/ana" ]; then echo nested-bind=reached; else echo nested-bind=absent; fi
' 2>&1
echo "unshare rc=$?"
if [ -e "$ANA" ]; then echo ana=reached; else echo ana=absent; fi
echo done`
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out := shellOutput(confinedShell(t, ctx, w.brunosSession(), script, EnvVar{Name: "ANA", Value: ana},
		EnvVar{Name: "PERSONS", Value: filepath.Dir(w.tenant)}, EnvVar{Name: "ACCOUNTS", Value: filepath.Join(w.data, "accounts")}), nil)
	t.Logf("the nested namespace's attempts:\n%s", out)
	if !strings.Contains(out, "done") {
		t.Fatalf("the probe did not finish:\n%s", out)
	}
	if strings.Contains(out, "no-unshare") {
		t.Skip("this host has no unshare(1); the nested namespace was not tried")
	}
	if strings.Contains(out, "=reached") {
		t.Errorf("a nested namespace reaches Ana's home:\n%s", out)
	}
}

// A child counted by the runner is counted until it ends: a root that is named while it runs is one it
// does not have covered (PersonsRoots.admit), and once it has ended the root is used.
func TestTheRunnerCountsAChildUntilItEnds(t *testing.T) {
	w := newPersonsWall(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	given := LaunchSpec{Dir: w.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: w.m.sessionConfinement(w.folder, nil, PresetNone), PersonsRoots: w.m.PersonsRoots()}
	proc := confinedShell(t, ctx, given, `echo started; while [ ! -e go ]; do sleep 0.1; done; echo done`)
	home := filepath.Join(w.named, ".persons", "tenant-acme", "ana", "profile-homes", "ppf_2")
	out := shellOutput(proc, func(line string) {
		if !strings.Contains(line, "started") {
			return
		}
		w.m.namePersonsRootOf(ProviderProfile{Ref: "ppf_2", Driver: providerDriverOpenCode, AuthSource: AuthSourceManagedInjection, UserHome: w.named})
		if err := w.m.persons.admit(ctx, home); err == nil {
			t.Error("a HOME named while a child started before it runs: a home there was admitted")
		}
		if err := os.WriteFile(filepath.Join(w.folder, "go"), nil, 0o600); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(out, "done") {
		t.Fatalf("the child did not end: %q", out)
	}
	if err := w.m.persons.admit(ctx, home); err != nil {
		t.Fatalf("once the child has ended: %v", err)
	}
}

// ANOTHER PERSON'S OWN-KEY PROFILE HOME DOES NOT EXIST FOR A PERSON'S CHILD.
//
// Ana and Bruno each have a provider profile on their own key, so each has a HOME in the own-key
// profile homes folder (<data>/profile-homes/<profile>), beside each other. Bruno's session on his
// profile, his terminal and a child of his given nothing there run confined, as the runner starts
// them. Without the cover of that folder (the product before it), Landlock denies them listing and
// reading Ana's home, but stat(2) by its path answers; with it, Ana's home and her file are not in
// their view at all, while Bruno's session keeps its own home.
func TestAPersonsChildCannotFindAnotherPersonsOwnKeyHome(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	homes := filepath.Join(data, "profile-homes")
	ana := filepath.Join(homes, newProfileRef())
	brunoID := newProfileRef()
	bruno := filepath.Join(homes, brunoID)
	brunoTerminal := filepath.Join(data, "accounts", ".persons", "tenant-acme", "bruno", "home")
	folder := filepath.Join(root, "folders", "eng")
	for _, dir := range []string{filepath.Join(ana, ".claude"), filepath.Join(bruno, ".claude"), brunoTerminal, folder} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	credentials := filepath.Join(ana, ".claude", ".credentials.json")
	if err := os.WriteFile(credentials, []byte("ana's"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{"/etc/olivares", data}, true), WithCredentialDataDir(data))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	m.UseProfileHomesRoot(homes)
	serverOfPeople(t, nil, 2)

	session := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Person: personOf("tenant-acme", "bruno", "user:bruno"),
		Confinement: m.sessionConfinement(folder, &ProviderHomeSnapshot{
			ProfileID: brunoID, ConfigHome: filepath.Join(bruno, ".claude"), UserHome: bruno}, PresetAsk)}
	terminal := m.terminalSpec(&resolvedWorkspace{rootReal: folder}, brunoTerminal)
	terminal.WaitDelay = 2 * time.Second
	given := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true,
		Confinement: m.sessionConfinement(folder, nil, PresetNone)}

	foreign := []isolationProbe{
		{Name: "Ana's own-key home (stat)", Kind: "stat", Path: ana},
		{Name: "Ana's credentials (stat)", Kind: "stat", Path: credentials},
		{Name: "Ana's credentials (read)", Kind: "read", Path: credentials},
		{Name: "the own-key profile homes (list)", Kind: "list", Path: homes},
	}
	// The product before the cover: Bruno's own session finds Ana's home by stat, though it
	// reads nothing there.
	before := runProbes(t, session, foreign)
	if got := before["Ana's own-key home (stat)"]; got != outcomeReached {
		t.Errorf("Bruno's session, without the cover: stat of Ana's own-key home = %s; this test no longer shows what the cover closes", got)
	}
	for _, p := range foreign[2:] {
		if got := before[p.Name]; got == outcomeReached {
			t.Errorf("Bruno's session, without the cover, reached %s", p.Name)
		}
	}

	for who, c := range map[string]struct {
		spec LaunchSpec
		own  string
	}{
		"Bruno's session":                   {session, bruno},
		"Bruno's terminal":                  {terminal, brunoTerminal},
		"Bruno's child given nothing there": {given, ""},
	} {
		// The runner names the folders for every child (Module.launch, Module.confinedCommand).
		spec := c.spec
		spec.PersonsRoots = m.PersonsRoots()
		probes := foreign
		if c.own != "" {
			probes = append(append([]isolationProbe{}, foreign...), isolationProbe{Name: "its own home (list)", Kind: "list", Path: c.own})
		}
		after := runProbes(t, spec, probes)
		for _, p := range foreign[:2] {
			if got := after[p.Name]; got != outcomeAbsent {
				t.Errorf("%s: %s = %s, want %s (not in its view)", who, p.Name, got, outcomeAbsent)
			}
		}
		for _, p := range foreign[2:] {
			if got := after[p.Name]; got == outcomeReached {
				t.Errorf("%s reached %s", who, p.Name)
			}
		}
		if c.own != "" {
			if got := after["its own home (list)"]; got != outcomeReached {
				t.Errorf("%s lost its own home: %s", who, got)
			}
		}
	}
}
