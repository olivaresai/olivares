// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// labeledHost makes this process stand for a host with SELinux on, where every folder has the type
// typ and its owner and mode would let the engine's user in (modeAllows) or not. The folder's real
// mode makes the kernel refuse the engine's use, as the policy does on the host.
func labeledHost(t *testing.T, typ string, modeAllows bool) {
	t.Helper()
	dir := t.TempDir()
	enforce := filepath.Join(dir, "enforce")
	if err := os.WriteFile(enforce, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "current")
	if err := os.WriteFile(current, []byte("system_u:system_r:olivares_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldEnforce, oldCurrent, oldLabel, oldMode := selinuxEnforceFile, selinuxCurrentAttrFile, folderLabel, folderModeAllows
	selinuxEnforceFile = enforce
	selinuxCurrentAttrFile = current
	folderLabel = func(string) (string, error) { return "unconfined_u:object_r:" + typ + ":s0", nil }
	folderModeAllows = func(string, bool) bool { return modeAllows }
	t.Cleanup(func() {
		selinuxEnforceFile, selinuxCurrentAttrFile, folderLabel, folderModeAllows = oldEnforce, oldCurrent, oldLabel, oldMode
	})
}

func chmodFor(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// The command that labels a folder takes it, and all it holds, from the service whose type it has: on such a folder the
// refusal says so, recommends another folder and gives no command.
func TestWorkspaceRegistrationDoesNotRelabelAnotherServicesFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user and Unix directory permissions")
	}
	for typ, taken := range map[string]bool{"httpd_sys_content_t": true, "user_home_dir_t": true, "container_file_t": true,
		"olivares_tool_home_t": true, "var_t": false, "default_t": false, "user_home_t": false} {
		t.Run(typ, func(t *testing.T) {
			labeledHost(t, typ, true)
			h := newHarness(t, New())
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "selinux-taken")
			root := t.TempDir()
			chmodFor(t, root, 0o555)
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
				map[string]any{"root_path": root, "mount_mode": mountRW}, tenantHdr(tenant))
			errObj, _ := r.body["error"].(map[string]any)
			if code, _ := errObj["code"].(string); r.code != http.StatusForbidden || code != folderSELinuxDeniedCode {
				t.Fatalf("registration = %d %s, want 403 %s", r.code, r.raw, folderSELinuxDeniedCode)
			}
			if command, given := errObj["command"]; given == taken {
				t.Errorf("error.command = %q, want none: %v", command, taken)
			}
			message := refusalMessage(r)
			if !strings.Contains(message, "its type is "+typ) {
				t.Errorf("refusal %q does not name the type %s", message, typ)
			}
			if strings.Contains(message, "semanage") == taken || strings.Contains(message, "use another folder") != taken {
				t.Errorf("refusal of a %s folder: %q", typ, message)
			}
		})
	}
}

// Community 1.0.0 on AlmaLinux 10.2, enforcing: /srv/larkspur/platform-api, owned by the
// engine's user with mode 0770, was refused with «not writable by the engine user (UID 994)… Grant this user
// write and search access», which was already granted; the cause was its type, var_t. The refusal names the
// cause and the one command that labels the folder.
func TestWorkspaceRegistrationNamesTheSELinuxLabelAndTheCommand(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user and Unix directory permissions")
	}
	for _, tc := range []struct {
		name  string
		mode  os.FileMode
		mount string
		link  bool
	}{
		{"read_write", 0o555, mountRW, false},
		{"default_mount", 0o555, "", false},
		{"read_only", 0o311, mountRO, false},
		{"entered_by_a_link", 0o555, mountRW, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labeledHost(t, "var_t", true)
			h := newHarness(t, New())
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "selinux-label")
			root := t.TempDir()
			chmodFor(t, root, tc.mode)
			folder := root
			if tc.link {
				folder = filepath.Join(t.TempDir(), "entered-folder")
				if err := os.Symlink(root, folder); err != nil {
					t.Fatal(err)
				}
			}
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
				map[string]any{"root_path": folder, "mount_mode": tc.mount}, tenantHdr(tenant))
			if r.code != http.StatusForbidden {
				t.Fatalf("registration = %d %s, want 403", r.code, r.raw)
			}
			errObj, _ := r.body["error"].(map[string]any)
			if gotCode, _ := errObj["code"].(string); gotCode != folderSELinuxDeniedCode {
				t.Fatalf("error.code = %q, want %q (%s)", gotCode, folderSELinuxDeniedCode, r.raw)
			}
			if gotFolder, _ := errObj["folder"].(string); gotFolder != folder {
				t.Errorf("error.folder = %q, want %q", gotFolder, folder)
			}
			if gotType, _ := errObj["selinux_type"].(string); gotType != "var_t" {
				t.Errorf("error.selinux_type = %q, want var_t", gotType)
			}
			if gotReq, _ := errObj["required_type"].(string); gotReq != FolderSELinuxType {
				t.Errorf("error.required_type = %q, want %q", gotReq, FolderSELinuxType)
			}
			if gotAction, _ := errObj["action"].(string); gotAction != "add" {
				t.Errorf("error.action = %q, want add", gotAction)
			}
			if gotCmd, _ := errObj["command"].(string); !strings.Contains(gotCmd, "sudo semanage fcontext -a -t olivares_workspace_t") || !strings.Contains(gotCmd, "sudo restorecon -RF") {
				t.Errorf("error.command = %q, want semanage+restorecon command", gotCmd)
			}
			message := refusalMessage(r)
			for _, part := range []string{"SELinux", folder, "its type is var_t", "olivares_workspace_t",
				"sudo semanage fcontext -a -t olivares_workspace_t", "sudo restorecon -RF", "then add the folder again"} {
				if !strings.Contains(message, part) {
					t.Errorf("refusal %q must contain %q", message, part)
				}
			}
			if strings.Contains(message, "Grant this user") {
				t.Errorf("refusal %q still sends the administrator to the owner and mode", message)
			}
			if tc.link {
				if strings.Contains(message, root) {
					t.Errorf("refusal exposes the symlink target: %q", message)
				}
				if !strings.Contains(message, "realpath -e") {
					t.Errorf("refusal %q must label the folder the link leads to", message)
				}
			}
		})
	}
}

// Without SELinux, with the folder already labeled, or when the owner and mode are the cause, the
// refusal is the one it was.
func TestWorkspaceRegistrationKeepsItsRefusalWhenTheLabelIsNotTheCause(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user and Unix directory permissions")
	}
	for _, tc := range []struct {
		name       string
		typ        string
		modeAllows bool
		enforceVal string // empty = absent
		domain     string
	}{
		{"no_selinux", "var_t", true, "", "olivares_t"},
		{"permissive_selinux", "var_t", true, "0\n", "olivares_t"},
		{"unconfined_engine", "var_t", true, "1\n", "unconfined_service_t"},
		{"already_labeled", FolderSELinuxType, true, "1\n", "olivares_t"},
		{"mode_refuses", "var_t", false, "1\n", "olivares_t"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labeledHost(t, tc.typ, tc.modeAllows)
			if tc.enforceVal == "" {
				selinuxEnforceFile = filepath.Join(t.TempDir(), "absent")
			} else if err := os.WriteFile(selinuxEnforceFile, []byte(tc.enforceVal), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(selinuxCurrentAttrFile, []byte("system_u:system_r:"+tc.domain+":s0\x00"), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newHarness(t, New())
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "selinux-label")
			root := t.TempDir()
			chmodFor(t, root, 0o555)
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
				map[string]any{"root_path": root, "mount_mode": mountRW}, tenantHdr(tenant))
			message := refusalMessage(r)
			if r.code != http.StatusForbidden || !strings.Contains(message, "Grant this user write and search access") ||
				strings.Contains(message, "SELinux") {
				t.Fatalf("registration = %d %q, want 403 with the owner-and-mode refusal", r.code, message)
			}
			// A read-only folder the engine cannot list is refused here only for its label.
			ro := t.TempDir()
			chmodFor(t, ro, 0o311)
			if r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
				map[string]any{"root_path": ro, "mount_mode": mountRO}, tenantHdr(tenant)); r.code != http.StatusCreated {
				t.Fatalf("read-only registration = %d %s, want 201 as before", r.code, r.raw)
			}
		})
	}
}

// After a restore on a host whose policy does not label the folder's path, the folder's files were
// there and every person got 424 «workspace root is not a directory on this node». The answer names the
// label and the command.
func TestWorkspaceUseNamesTheSELinuxLabelAndTheCommand(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user and Unix directory permissions")
	}
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "selinux-use")
	root := filepath.Join(t.TempDir(), "srv", "folder")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated || ref == "" {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	chmodFor(t, root, 0o311)
	list := func() resp {
		return h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files?path=", admin, tenantHdr(tenant))
	}
	// The folder's own path carries this test's name, and SELinux with it.
	if r := list(); r.code != http.StatusFailedDependency || strings.Contains(strings.ReplaceAll(r.raw, root, ""), "SELinux") ||
		!strings.Contains(refusalMessage(r), "no permission to open the folder "+root) {
		t.Fatalf("list without SELinux = %d %s, want 424 that names the permission", r.code, r.raw)
	}
	// A folder above it the engine may not pass through: the same cause, the same answer.
	above := filepath.Dir(root)
	chmodFor(t, above, 0o600)
	if r := list(); r.code != http.StatusFailedDependency || !strings.Contains(refusalMessage(r), "no permission to open the folder "+root) {
		t.Fatalf("list below a folder that keeps the engine out = %d %s, want 424 that names the permission", r.code, r.raw)
	}
	chmodFor(t, above, 0o700)
	// A folder that became a file is told as before.
	if err := os.Rename(root, root+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := list(); r.code != http.StatusFailedDependency || !strings.Contains(refusalMessage(r), "not a directory") {
		t.Fatalf("list of a file = %d %s, want 424 that says it is not a directory", r.code, r.raw)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root+".moved", root); err != nil {
		t.Fatal(err)
	}
	labeledHost(t, "var_t", true)
	r := list()
	message := refusalMessage(r)
	if r.code != http.StatusFailedDependency {
		t.Fatalf("list = %d %s, want 424", r.code, r.raw)
	}
	errObj, _ := r.body["error"].(map[string]any)
	if gotCode, _ := errObj["code"].(string); gotCode != folderSELinuxDeniedCode {
		t.Fatalf("error.code = %q, want %q (%s)", gotCode, folderSELinuxDeniedCode, r.raw)
	}
	if gotAction, _ := errObj["action"].(string); gotAction != "open" {
		t.Errorf("error.action = %q, want open", gotAction)
	}
	if gotCmd, _ := errObj["command"].(string); gotCmd != FolderLabelCommand(root) {
		t.Errorf("error.command = %q, want %q", gotCmd, FolderLabelCommand(root))
	}
	for _, part := range []string{"SELinux", root, "its type is var_t", FolderLabelCommand(root), "then open it again"} {
		if !strings.Contains(message, part) {
			t.Errorf("refusal %q must contain %q", message, part)
		}
	}
	// A label above the folder keeps the engine from looking at it at all: the same answer where the
	// engine can read the folder's label, and one that names the labels where it cannot.
	chmodFor(t, above, 0o600)
	if r := list(); r.code != http.StatusFailedDependency || !strings.Contains(refusalMessage(r), FolderLabelCommand(root)) {
		t.Errorf("list below a folder whose label keeps the engine out = %d %s, want 424 with the command", r.code, r.raw)
	}
	folderLabel = func(string) (string, error) { return "", os.ErrPermission }
	if r := list(); r.code != http.StatusFailedDependency || !strings.Contains(refusalMessage(r), "their SELinux labels") {
		t.Errorf("list of a folder whose label the engine cannot read = %d %s, want 424 that names the labels", r.code, r.raw)
	}
}

// The command runs as written in a POSIX shell: each path, however it is spelled, reaches semanage and
// restorecon as one argument, and the file-context rule matches that path and what is under it alone.
func TestFolderLabelCommandQuotesThePathForTheShellAndSemanage(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	for _, folder := range []string{"/srv/larkspur/platform-api", "/srv/it's a folder", "/srv/lab\ttab", "/data/a.b+c$(x)"} {
		t.Run(folder, func(t *testing.T) {
			line := strings.ReplaceAll(FolderLabelCommand(folder), "sudo ", `printf '%s\n' `)
			out, err := exec.Command(sh, "-c", line).Output()
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			args := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			want := []string{"semanage", "fcontext", "-a", "-t", FolderSELinuxType, "", "restorecon", "-RF", folder}
			if len(args) != len(want) {
				t.Fatalf("arguments %q, want %d", args, len(want))
			}
			for i, w := range want {
				if i != 5 && args[i] != w {
					t.Errorf("argument %d = %q, want %q", i, args[i], w)
				}
			}
			if strings.ContainsAny(args[5], " \t") {
				t.Errorf("rule %q holds a space or a tab, which semanage refuses or cuts", args[5])
			}
			re, err := regexpFullMatch(args[5])
			if err != nil {
				t.Fatal(err)
			}
			for path, match := range map[string]bool{folder: true, folder + "/sub/file": true, folder + "x": false,
				filepath.Dir(folder) + "/other": false} {
				if re(path) != match {
					t.Errorf("rule %q on %q = %v, want %v", args[5], path, !match, match)
				}
			}
		})
	}
}

func TestFolderLinkLabelCommandEscapesRegexMetacharacters(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	if _, err := exec.LookPath("realpath"); err != nil {
		t.Skip("no realpath")
	}
	base := t.TempDir()
	target := filepath.Join(base, "a.b+c(1)[2] d\te")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "team-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	line := strings.ReplaceAll(folderLinkLabelCommand(link), "sudo ", `printf '%s\n' `)
	out, err := exec.Command(sh, "-c", line).Output()
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	args := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(args) != 9 {
		t.Fatalf("arguments %q, want 9", args)
	}
	re, err := regexpFullMatch(args[5])
	if err != nil {
		t.Fatal(err)
	}
	realTarget, _ := filepath.EvalSymlinks(target)
	if !re(realTarget) || !re(realTarget+"/sub/file") || re(filepath.Dir(realTarget)+"/aXb+c(1)[2] d\te") || strings.ContainsAny(args[5], " \t") {
		t.Errorf("link rule %q did not escape metacharacters for %q", args[5], realTarget)
	}
}

// regexpFullMatch matches a path as semanage's file-context rules do: the whole path, as a POSIX
// extended regular expression (Go's syntax agrees on what QuoteMeta writes and on (/.*)?).
func regexpFullMatch(expr string) (func(string) bool, error) {
	re, err := regexp.Compile("^(?:" + expr + ")$")
	if err != nil {
		return nil, err
	}
	return re.MatchString, nil
}

// selinuxEngineHost makes this process stand for the engine's host: SELinux's enforce file holds enforce ("" for a host
// without SELinux), the policy package's module is installed or not, and the engine runs as context.
func selinuxEngineHost(t *testing.T, enforce string, installed bool, context string) {
	t.Helper()
	dir := t.TempDir()
	enforcePath := filepath.Join(dir, "enforce")
	if enforce != "" {
		if err := os.WriteFile(enforcePath, []byte(enforce+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	current := filepath.Join(dir, "current")
	if err := os.WriteFile(current, []byte(context+"\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(dir, "olivares.cil.bz2")
	if installed {
		if err := os.WriteFile(module, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The policy package of this engine's release records it; selinuxPolicyRelease stands for an older one.
	release := filepath.Join(dir, "release")
	if installed {
		if err := os.WriteFile(release, []byte(coreconfine.SELinuxPolicyFloor+".el10\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldEnforce, oldCurrent, oldPackages, oldRelease := selinuxEnforceFile, selinuxCurrentAttrFile, selinuxPolicyPackages, selinuxPolicyReleaseFile
	selinuxEnforceFile, selinuxCurrentAttrFile, selinuxPolicyReleaseFile = enforcePath, current, release
	selinuxPolicyPackages = []string{filepath.Join(dir, "olivares.pp.bz2"), module}
	t.Cleanup(func() {
		selinuxEnforceFile, selinuxCurrentAttrFile, selinuxPolicyPackages, selinuxPolicyReleaseFile = oldEnforce, oldCurrent, oldPackages, oldRelease
	})
}

// selinuxPolicyRelease makes the host's policy package record release, or record none when release is "".
func selinuxPolicyRelease(t *testing.T, release string) {
	t.Helper()
	if release == "" {
		if err := os.Remove(selinuxPolicyReleaseFile); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(selinuxPolicyReleaseFile, []byte(release+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An update can leave the previous policy package under this engine (rpm -U --nodeps, a tarball over a package
// install, a repository that pins the policy package): SELinux then refused each session partway and under another
// name (measured on AlmaLinux 10.2: 502 «pasta: fork/exec /usr/bin/pasta: permission denied» under 1.0.0-52). No
// session starts there, and the refusal names the release found, the one this engine needs and the command.
func TestNoSessionStartsUnderAnOlderSELinuxPolicyPackage(t *testing.T) {
	for _, c := range []struct{ found, says string }{
		{"1.0.0-52.el10", "olivares-selinux 1.0.0-52.el10 and this engine needs olivares-selinux " + coreconfine.SELinuxPolicyFloor},
		{"", "an olivares-selinux older than 1.0.0-57, which records no release,"},
	} {
		t.Run("found "+c.found, func(t *testing.T) {
			selinuxEngineHost(t, "1", true, "system_u:system_r:olivares_t:s0")
			selinuxPolicyRelease(t, c.found)
			dir := t.TempDir()
			refused := func(what string, err error) {
				t.Helper()
				var re *runErr
				if !errors.As(err, &re) || re.status != http.StatusBadGateway {
					t.Fatalf("%s: want a 502 refusal, got %T %v", what, err, err)
				}
				for _, want := range []string{"the session was not started", c.says, "sudo dnf upgrade olivares-selinux"} {
					if !strings.Contains(re.msg, want) {
						t.Fatalf("%s: the refusal does not say %q: %s", what, want, re.msg)
					}
				}
			}
			cmd, _, _, release, err := (&procRunner{}).command(t.Context(), &LaunchSpec{Program: "/bin/true", Dir: dir})
			if cmd != nil || release != nil {
				t.Fatal("a refused native launch returned a command")
			}
			refused("native", err)
			p, err := NewContainerRunner(ContainerRuntime{Path: filepath.Join(dir, "podman"), Image: "image"}).Launch(t.Context(),
				LaunchSpec{Program: "tool", Dir: dir, Isolation: IsolationContainer})
			if p != nil {
				t.Fatal("a refused container launch returned a process")
			}
			refused("container", err)
		})
	}
}

func TestASessionStartsUnderTheSELinuxPolicyPackageOfItsReleaseOrANewerOne(t *testing.T) {
	for _, found := range []string{coreconfine.SELinuxPolicyFloor, coreconfine.SELinuxPolicyFloor + ".el10", "1.0.0-70.el10", "1.0.1-1"} {
		t.Run(found, func(t *testing.T) {
			selinuxEngineHost(t, "1", true, "system_u:system_r:olivares_t:s0")
			selinuxPolicyRelease(t, found)
			cmd, _, _, release, err := (&procRunner{}).command(t.Context(), &LaunchSpec{Program: "/bin/true", Dir: t.TempDir()})
			if err != nil || cmd == nil {
				t.Fatalf("command: %v", err)
			}
			release()
		})
	}
}

// On Fedora 44 SELinux refused the module olivares and systemd started the engine in unconfined_service_t: without its
// domain the engine's children enter no Olivares domain either, and sessions started unconfined. Where SELinux enforces
// and the policy package is installed, no session, terminal, file transfer or session git starts until the engine runs
// in olivares_t.
func TestNoSessionStartsWhileTheEngineRunsOutsideItsSELinuxDomain(t *testing.T) {
	selinuxEngineHost(t, "1", true, "system_u:system_r:unconfined_service_t:s0")
	dir := t.TempDir()
	refused := func(what string, err error) {
		t.Helper()
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway {
			t.Fatalf("%s: want a 502 refusal, got %T %v", what, err, err)
		}
		for _, want := range []string{"olivares_t", "the session was not started", "olivares doctor"} {
			if !strings.Contains(re.msg, want) {
				t.Fatalf("%s: the refusal does not say %q: %s", what, want, re.msg)
			}
		}
	}
	cmd, _, _, release, err := (&procRunner{}).command(t.Context(), &LaunchSpec{Program: "/bin/true", Dir: dir})
	if cmd != nil || release != nil {
		t.Fatal("a refused native launch returned a command")
	}
	refused("native", err)
	p, err := NewContainerRunner(ContainerRuntime{Path: filepath.Join(dir, "podman"), Image: "image"}).Launch(t.Context(),
		LaunchSpec{Program: "tool", Dir: dir, Isolation: IsolationContainer})
	if p != nil {
		t.Fatal("a refused container launch returned a process")
	}
	refused("container", err)
}

func TestASessionStartsWhereSELinuxDoesNotNeedTheEngineDomain(t *testing.T) {
	unconfined := "system_u:system_r:unconfined_service_t:s0"
	for _, c := range []struct {
		why, enforce string
		installed    bool
		context      string
	}{
		{"the engine runs in olivares_t", "1", true, "system_u:system_r:olivares_t:s0"},
		{"SELinux is permissive", "0", true, unconfined},
		{"the policy package is not installed", "1", false, unconfined},
		{"the host has no SELinux", "", true, unconfined},
	} {
		t.Run(c.why, func(t *testing.T) {
			selinuxEngineHost(t, c.enforce, c.installed, c.context)
			cmd, _, _, release, err := (&procRunner{}).command(t.Context(), &LaunchSpec{Program: "/bin/true", Dir: t.TempDir()})
			if err != nil || cmd == nil {
				t.Fatalf("command: %v", err)
			}
			release()
		})
	}
}

// A folder of a type the engine may not use is refused from its label before the engine tries it: the
// write probe, which the policy would refuse and log as a denial on every attempt, is not made. Here the
// folder's mode would let the probe through, so only the label can refuse it.
func TestWorkspaceRegistrationRefusesFromTheLabelBeforeTryingTheFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user and Unix directory permissions")
	}
	for _, mount := range []string{mountRW, mountRO} {
		t.Run("mount_"+mount, func(t *testing.T) {
			labeledHost(t, "var_t", true)
			h := newHarness(t, New())
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "selinux-preflight-"+mount)
			root := t.TempDir()
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
				map[string]any{"root_path": root, "mount_mode": mount}, tenantHdr(tenant))
			if r.code != http.StatusForbidden {
				t.Fatalf("registration = %d %s, want 403 from the label", r.code, r.raw)
			}
			errObj, _ := r.body["error"].(map[string]any)
			if gotCode, _ := errObj["code"].(string); gotCode != folderSELinuxDeniedCode {
				t.Fatalf("error.code = %q, want %q (%s)", gotCode, folderSELinuxDeniedCode, r.raw)
			}
			if left, _ := filepath.Glob(filepath.Join(root, ".olivares-write-check-*")); len(left) != 0 {
				t.Fatalf("the write probe ran: %v", left)
			}
		})
	}
	t.Run("workspace_type_still_registers", func(t *testing.T) {
		labeledHost(t, FolderSELinuxType, true)
		h := newHarness(t, New())
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "selinux-preflight-ok")
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin,
			map[string]any{"root_path": t.TempDir()}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("registration of a folder of the workspaces' type = %d %s, want 201", r.code, r.raw)
		}
	})
}
