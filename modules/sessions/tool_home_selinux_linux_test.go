// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The launch of a session in a registered folder, on a launcher's own home in the persons tree,
// covers that tree in the session's mount namespace and binds back that home alone.
func TestALaunchOnALaunchersOwnHomeSeesNothingElseOfThePersonsTree(t *testing.T) {
	confine.RequireLandlock(t, 0)
	m, tenant, folder, _, _ := terminalSwapNode(t)
	ws, err := m.resolveLaunchWorkspace(context.Background(), tenant, folder.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ws.close)
	accounts, err := filepath.EvalSymlinks(m.accountsRoot)
	if err != nil {
		t.Fatal(err)
	}
	persons := filepath.Join(accounts, ".persons")
	home := filepath.Join(persons, tenant.String(), "luis", "profile-homes", "ppf_1")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	snap := &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: home, ConfigHome: filepath.Join(home, ".claude")}
	spec := m.childSpec(CreateRunParams{Isolation: IsolationNative, ProviderHome: snap}, childDecision{ws: ws})
	spec.PersonsRoots = m.PersonsRoots()
	covers, _, err := personsCover(spec, *spec.Confinement, m.PersonsRoots().snapshot())
	if err != nil {
		t.Fatalf("personsCover: %v", err)
	}
	if want := (confine.DirIsolate{Root: persons, Keep: home}); !slices.Contains(covers, want) {
		t.Fatalf("the launch's isolations %+v do not cover the persons tree keeping %s", covers, home)
	}
}

// kernelAccess stands for the kernel's access interface: it keeps the question it was written and
// answers it with answer.
type kernelAccess struct {
	asked  bytes.Buffer
	answer string
}

func (k *kernelAccess) Write(b []byte) (int, error) { return k.asked.Write(b) }
func (k *kernelAccess) Read(b []byte) (int, error) {
	if k.answer == "" {
		return 0, io.EOF
	}
	n := copy(b, k.answer)
	k.answer = k.answer[n:]
	return n, nil
}
func (k *kernelAccess) Close() error { return nil }

// selinuxFSStandIn makes a selinuxfs with the dir class's numbers (search is permission 1, then
// getattr, open, read, write, add_name and remove_name), labels every directory label, and
// answers every question by open.
func selinuxFSStandIn(t *testing.T, label string, open func(name string) (io.ReadWriteCloser, error)) string {
	t.Helper()
	root := t.TempDir()
	perms := filepath.Join(root, "class", "dir", "perms")
	if err := os.MkdirAll(perms, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "class", "dir", "index"), []byte("7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, perm := range []string{"search", "getattr", "open", "read", "write", "add_name", "remove_name"} {
		if err := os.WriteFile(filepath.Join(perms, perm), []byte{byte('1' + i), '\n'}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldFS, oldOpen, oldLabel := selinuxFS, selinuxAccessOpen, folderLabel
	selinuxFS, selinuxAccessOpen = root, open
	folderLabel = func(string) (string, error) { return label + "\x00", nil }
	t.Cleanup(func() { selinuxFS, selinuxAccessOpen, folderLabel = oldFS, oldOpen, oldLabel })
	return root
}

// The check asks the kernel the question libselinux asks (the tool's context, the directory's,
// the class) and reads its answer: what the policy refuses is a refusal naming the permissions,
// a domain an administrator made permissive refuses nothing, and a question the kernel does not
// take (refused to the engine, or an interface that is not there) is a check that cannot look.
func TestTheStartCheckAsksTheKernelAndReadsItsAnswer(t *testing.T) {
	selinuxStandIn(t, func(string, bool) error { return nil })
	const dirLabel = "system_u:object_r:olivares_person_dir_t:s0"
	var k *kernelAccess
	answer := func(a string) func(string) (io.ReadWriteCloser, error) {
		return func(string) (io.ReadWriteCloser, error) { k = &kernelAccess{answer: a}; return k, nil }
	}
	root := selinuxFSStandIn(t, dirLabel, answer("0 ffffffff 0 ffffffff 1 0\n"))
	dir := t.TempDir()

	err := selinuxDirAccess(toolSELinuxDomain, dir, true)
	if err == nil || errors.Is(err, errSELinuxCannotLook) || !strings.Contains(err.Error(), "olivares_tool_t may not search it (type olivares_person_dir_t)") {
		t.Fatalf("a policy that refuses search: %v", err)
	}
	if want := "system_u:system_r:olivares_tool_t:s0 " + dirLabel + " 7\x00"; k.asked.String() != want {
		t.Fatalf("asked %q, want %q", k.asked.String(), want)
	}
	if err := selinuxDirAccess(toolSELinuxDomain, dir, false); err == nil || !strings.Contains(err.Error(), "may not search, getattr, open, read, write, add_name, remove_name it") {
		t.Fatalf("a policy that refuses the home: %v", err)
	}

	selinuxAccessOpen = answer("7f ffffffff 0 ffffffff 1 0\n")
	if err := selinuxDirAccess(toolSELinuxDomain, dir, false); err != nil {
		t.Fatalf("a policy that allows the home: %v", err)
	}
	selinuxAccessOpen = answer("0 ffffffff 0 ffffffff 1 1\n")
	if err := selinuxDirAccess(toolSELinuxDomain, dir, false); err != nil {
		t.Fatalf("a domain made permissive refuses nothing: %v", err)
	}

	selinuxAccessOpen = func(name string) (io.ReadWriteCloser, error) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}
	}
	if err := selinuxDirAccess(toolSELinuxDomain, dir, true); !errors.Is(err, errSELinuxCannotLook) || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the engine may not ask: %v, want a check that cannot look", err)
	}
	selinuxAccessOpen = func(name string) (io.ReadWriteCloser, error) { return os.OpenFile(name, os.O_RDWR, 0) }
	if err := selinuxDirAccess(toolSELinuxDomain, dir, true); !errors.Is(err, errSELinuxCannotLook) {
		t.Fatalf("no access interface: %v, want a check that cannot look", err)
	}
	if err := os.RemoveAll(filepath.Join(root, "class")); err != nil {
		t.Fatal(err)
	}
	if err := selinuxDirAccess(toolSELinuxDomain, dir, true); !errors.Is(err, errSELinuxCannotLook) {
		t.Fatalf("no class numbers: %v, want a check that cannot look", err)
	}
}

// Through the launch, on the kernel's own answer: a policy that answers that the tool may not
// reach its home is refused with 503 naming the directory; a policy the engine may not ask
// (the 1.0.1 policy package beside a 1.0.2 server) lets the launch go on.
func TestALaunchIsRefusedOnlyOnThePolicysAnswer(t *testing.T) {
	_, home, config := personsTree(t)
	selinuxStandIn(t, func(string, bool) error { return nil })
	toolHomeAccess = selinuxDirAccess
	_, _ = toolHomeCheckLog(t)
	selinuxFSStandIn(t, "system_u:object_r:olivares_person_dir_t:s0", func(string) (io.ReadWriteCloser, error) {
		return &kernelAccess{answer: "0 ffffffff 0 ffffffff 1 0\n"}, nil
	})
	snap := &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: home, ConfigHome: config}
	spec := LaunchSpec{Confinement: &confine.Policy{}}
	err := toolHomeLaunchRefusal(spec, snap)
	var refused *runErr
	if !errors.As(err, &refused) || refused.status != http.StatusServiceUnavailable || !strings.Contains(refused.msg, "restorecon -RF "+config) {
		t.Fatalf("the policy answers no: %v, want 503 naming %s", err, config)
	}
	selinuxAccessOpen = func(name string) (io.ReadWriteCloser, error) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}
	}
	if err := toolHomeLaunchRefusal(spec, snap); err != nil {
		t.Fatalf("the engine may not ask: %v, want the launch to go on", err)
	}
}
