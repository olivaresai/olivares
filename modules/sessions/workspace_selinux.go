// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"

	"github.com/olivaresai/olivares/core/hostcmd"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// FolderSELinuxType is the SELinux type of a folder the engine and its sessions work in, under the
// product's policy (packaging/selinux, olivares-selinux). The package labels its own folders
// (/var/lib/olivares/workspaces, a person's own files); a folder elsewhere keeps the type the host's
// policy gives its path (var_t under /srv, default_t under a new top folder), which the engine's domain
// may neither list nor write.
const FolderSELinuxType = "olivares_workspace_t"

// folderSELinuxDeniedCode is the stable REST error code returned when SELinux enforcing policy
// denies the engine access to an unlabeled folder on registration (403) or open (424). Carrying
// its own code distinguishes a host SELinux refusal from an RBAC permission 403 and supplies
// structured fields for localized console rendering.
const folderSELinuxDeniedCode = "folder_selinux_denied"

// folderNotWritableCode is the stable REST error code of a folder whose owner, mode or ACL keep
// the engine's user from writing it, at registration (403): the message names the folder and
// the user, and says to grant write and search access. Its own code lets a client tell it from
// a role refusal (forbidden) and from SELinux (folder_selinux_denied).
const folderNotWritableCode = "folder_not_writable"

// FolderLabelCommand is the one command line that labels folder, and everything in it, for the engine
// and its sessions, persistently: a local file-context rule, which survives a relabel of the host and
// labels what is made in the folder later, then restorecon for what is there now. It is run by root;
// the engine's domain cannot relabel. folder is an absolute path; it is quoted for a POSIX shell, and
// escaped as the regular expression semanage takes.
func FolderLabelCommand(folder string) string {
	return fmt.Sprintf("%s && sudo restorecon -RF %s", FolderLabelRuleCommand(folder), shellQuote(folder))
}

// FolderLabelRuleCommand is FolderLabelCommand's first half, the file-context rule alone, for a folder
// that does not exist yet: whoever makes it then gives it the rule's type with restorecon (a restore
// does so for the folders it writes).
func FolderLabelRuleCommand(folder string) string {
	return fmt.Sprintf("sudo semanage fcontext -a -t %s %s", FolderSELinuxType, shellQuote(hostcmd.FileContextRule(folder)))
}

// folderLinkLabelCommand is FolderLabelCommand for the folder a link leads to, without naming that
// folder: the shell resolves it on the server, escapes regex metacharacters in the resolved path for
// semanage fcontext, and labels it without exposing where the link leads in the refusal.
func folderLinkLabelCommand(link string) string {
	return fmt.Sprintf(`f=$(realpath -e %s) && r=$(printf '%%s\n' "$f" | sed 's/[][\\.^$*+?(){}|]/\\&/g; s/[ \t]/[[:space:]]/g') && sudo semanage fcontext -a -t %s "$r(/.*)?" && sudo restorecon -RF "$f"`,
		shellQuote(link), FolderSELinuxType)
}

// selinuxEnforceFile reports the kernel's SELinux enforcement state ("1" enforcing, "0" permissive).
// A variable so tests can stand for enforcing, permissive or non-SELinux hosts.
var selinuxEnforceFile = "/sys/fs/selinux/enforce"

// selinuxCurrentAttrFile holds the calling thread's SELinux context. A variable so tests can
// stand for a confined engine (olivares_t) or an unconfined process.
var selinuxCurrentAttrFile = "/proc/thread-self/attr/current"

// folderLabel reads the SELinux label of path itself (not what a link names). A variable so a test
// can stand for a labeled folder.
var folderLabel = readFolderLabel

// FolderTakenType is the SELinux type of the folder at path when it belongs to another service or to the system
// (hostcmd.FolderFree), and "" when it does not or the folder has no label to read.
func FolderTakenType(path string) string {
	label, err := folderLabel(path)
	if err != nil {
		return ""
	}
	parts := strings.SplitN(strings.TrimRight(label, "\x00"), ":", 4)
	if len(parts) < 3 || parts[2] == FolderSELinuxType || hostcmd.FolderFree(path, parts[2]) {
		return ""
	}
	return parts[2]
}

// folderModeAllows reports whether path's owner, group, mode bits and POSIX ACL let the engine's user
// do what was refused (write and search, or read and search). A variable so a test can stand for it.
var folderModeAllows = modeAllows

// selinuxEnforcing reports whether SELinux is active in enforcing mode ("1"). Permissive mode ("0")
// never denies access and returns false.
func selinuxEnforcing() bool {
	b, err := os.ReadFile(selinuxEnforceFile)
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// selinuxEngineConfined reports whether the engine process runs in olivares_t under the Olivares
// SELinux policy. Reads /proc/thread-self/attr/current on a locked OS thread to avoid cross-thread
// /proc/self getattr checks.
func selinuxEngineConfined() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b, err := os.ReadFile(selinuxCurrentAttrFile)
	if err != nil {
		return false
	}
	fields := strings.SplitN(strings.TrimRight(string(b), "\x00\n"), ":", 4)
	return len(fields) >= 3 && fields[2] == coreconfine.EngineDomain
}

// selinuxPolicyPackages are the files the policy package installs the module olivares from. A variable so tests can
// stand for a host with or without the package.
var selinuxPolicyPackages = coreconfine.SELinuxPolicyPackages

// refuseOutsideEngineDomain refuses a launch where SELinux enforces and the policy package is installed but the engine
// does not run in olivares_t: SELinux refused the module (Fedora 44: systemd started the engine in
// unconfined_service_t), or the engine's program lost its label. The engine's children then enter no Olivares domain,
// so a session would start without SELinux confinement. It returns nil anywhere else.
func refuseOutsideEngineDomain() error {
	if !selinuxEnforcing() || selinuxEngineConfined() {
		return nil
	}
	if selinuxPolicyPackageInstalled() {
		return &runErr{http.StatusBadGateway, "SELinux enforces on this host and the policy package olivares-selinux " +
			"is installed, but the engine runs outside its domain olivares_t, so SELinux would not confine the session: " +
			"the session was not started. An administrator finds the cause with olivares doctor on the engine's host."}
	}
	return nil
}

// selinuxPolicyReleaseFile is where the policy package records its release (coreconfine.SELinuxPolicyReleaseFile). A
// variable so tests can stand for an older, a current or no record.
var selinuxPolicyReleaseFile = coreconfine.SELinuxPolicyReleaseFile

// refuseOlderSELinuxPolicy refuses a launch where SELinux enforces and confines the engine under a policy package older
// than this engine needs (coreconfine.SELinuxPolicyFloor): an update that left the previous policy package (rpm -U
// --nodeps, a tarball over a package install, a repository that pins the policy package) would have SELinux refuse
// what the session needs, partway and under another name. The refusal names the release found, the one needed and
// the command that brings it. It returns nil anywhere else, and where the record cannot be read.
func refuseOlderSELinuxPolicy() error {
	if !selinuxEnforcing() || !selinuxEngineConfined() {
		return nil
	}
	installed := false
	for _, path := range selinuxPolicyPackages {
		if _, err := os.Stat(path); err == nil {
			installed = true
			break
		}
	}
	found, behind := coreconfine.SELinuxPolicyBehind(installed, func() ([]byte, error) { return os.ReadFile(selinuxPolicyReleaseFile) })
	if !behind {
		return nil
	}
	return &runErr{http.StatusBadGateway, "the session was not started: " + coreconfine.SELinuxPolicyBehindAdvice(found) + "; then start the session again."}
}

type selinuxFolderRefusalDetail struct {
	Folder       string
	SELinuxType  string
	RequiredType string
	Command      string // empty for a folder of another service, which no command here relabels
	Action       string
	Message      string
}

func selinuxFolderRefusalInfo(name, realPath string, cause error, write bool, action, then string) (selinuxFolderRefusalDetail, bool) {
	// A nil cause is the look before any attempt (selinuxFolderLabelRefusal): the label alone decides.
	if cause != nil && !isSELinuxDenialErrno(cause) {
		return selinuxFolderRefusalDetail{}, false
	}
	if !selinuxEnforcing() || !selinuxEngineConfined() {
		return selinuxFolderRefusalDetail{}, false
	}
	label, err := folderLabel(realPath)
	if err != nil {
		return selinuxFolderRefusalDetail{}, false
	}
	parts := strings.SplitN(strings.TrimRight(label, "\x00"), ":", 4)
	if len(parts) < 3 || parts[2] == FolderSELinuxType {
		return selinuxFolderRefusalDetail{}, false
	}
	if !folderModeAllows(realPath, write) {
		return selinuxFolderRefusalDetail{}, false
	}
	command := FolderLabelCommand(realPath)
	if name != realPath {
		command = folderLinkLabelCommand(name)
	}
	msg := fmt.Sprintf("SELinux keeps the engine out of the folder %s: its type is %s, and the engine and its sessions "+
		"may use a folder only of type %s. Label it once, as root on this server: %s; then %s.",
		name, parts[2], FolderSELinuxType, command, then)
	switch {
	case hostcmd.SystemFolder(realPath):
		// The command would label everything in it: the folders of every other program.
		command = ""
		msg = fmt.Sprintf("SELinux keeps the engine out of the folder %s: its type is %s, and the engine and its sessions "+
			"may use a folder only of type %s. Do not change its label, because the folder holds the files of other programs: "+
			"use another folder, for example a new one inside it.", name, parts[2], FolderSELinuxType)
	case !hostcmd.FolderFree(realPath, parts[2]):
		// The command would take the folder from the service that has it, a web server's site for example.
		command = ""
		msg = fmt.Sprintf("SELinux keeps the engine out of the folder %s: its type is %s, which belongs to another service "+
			"or to the system, and the engine and its sessions may use a folder only of type %s. Do not change its label, "+
			"which would take the folder from that service: use another folder.", name, parts[2], FolderSELinuxType)
	}
	return selinuxFolderRefusalDetail{
		Folder:       name,
		SELinuxType:  parts[2],
		RequiredType: FolderSELinuxType,
		Command:      command,
		Action:       action,
		Message:      msg,
	}, true
}

// selinuxFolderRefusal says why the engine could not use a folder when the cause is its SELinux label
// and not its owner, mode, POSIX ACL or immutability: SELinux is enforcing, the engine runs in
// olivares_t, cause is EACCES, the folder's type is not FolderSELinuxType, and DAC (including any
// POSIX ACL) would let the engine's user in. It returns "" in every other case.
func selinuxFolderRefusal(name, realPath string, cause error, write bool, then string) string {
	info, ok := selinuxFolderRefusalInfo(name, realPath, cause, write, "", then)
	if !ok {
		return ""
	}
	return info.Message
}

// selinuxFolderRefusalErr returns a structured folder_selinux_denied error carrying machine-readable
// fields (folder, selinux_type, required_type, command, action) alongside the human-readable message
// when SELinux enforcing policy is the cause of cause, or nil otherwise.
func selinuxFolderRefusalErr(status int, name, realPath string, cause error, write bool, action, then string) error {
	info, ok := selinuxFolderRefusalInfo(name, realPath, cause, write, action, then)
	if !ok {
		return nil
	}
	return errors.Join(&detailedRunErr{
		codedRunErr: &codedRunErr{&runErr{status, info.Message}, folderSELinuxDeniedCode},
		fields: map[string]string{
			"folder":        info.Folder,
			"selinux_type":  info.SELinuxType,
			"required_type": info.RequiredType,
			"command":       info.Command,
			"action":        info.Action,
		},
	}, cause)
}

// selinuxFolderLabelRefusal is selinuxFolderRefusalErr asked before the engine tries the folder: where SELinux
// enforces, the engine runs in olivares_t and the folder's type is not FolderSELinuxType, the refusal is the same,
// and the write or list that the policy would refuse (one AVC on every attempt) is not made.
func selinuxFolderLabelRefusal(status int, name, realPath string, write bool, action, then string) error {
	return selinuxFolderRefusalErr(status, name, realPath, nil, write, action, then)
}

// listRoot reads one name of the folder at path, as the engine's first use of a folder does.
func listRoot(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
