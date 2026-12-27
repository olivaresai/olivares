// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// What a command of the engine's own is granted beside the paths its caller names. It is
// far less than a session's tool gets (sessionPolicy): the command is the engine's git,
// which needs to be loaded and to run, and nothing else. A directory a person's folder can
// be registered under is not here, so a name that leads to another folder at the moment
// git resolves it leads to nothing the domain grants. Each entry says why it is granted;
// TestTheEngineCommandIsGrantedOnlyWhatHasAReason fails on one that does not.
var (
	// engineProgramDirs hold the program, the commands it runs of its own and the
	// libraries they load. On a merged-/usr system all but /usr are links into it.
	engineProgramDirs = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32"}
	// engineFiles: the loader's cache of where libraries are, and the user database git
	// reads for the name in a reflog line. Files, not /etc.
	engineFiles = []string{"/etc/ld.so.cache", "/etc/passwd"}
	// engineDevice is where the command's unused output goes.
	engineDevice = "/dev/null"
	// engineStore is granted only when the program is installed there (a Nix-built git
	// loads its libraries from sibling store paths).
	engineStore = "/nix/store"
	// engineNetworkRead is what a git that goes to a remote reads besides: how names are looked
	// up, the user ssh runs as where a service of the host answers for it, the host keys the host
	// trusts, and the trusted certificates and crypto policy, with where their links lead (a link
	// named here is granted where it leads). Not /etc, which holds the engine's configuration.
	engineNetworkRead = []string{
		"/etc/resolv.conf", "/etc/hosts", "/etc/host.conf", "/etc/nsswitch.conf", "/etc/gai.conf", "/etc/services", "/etc/group",
		"/run/systemd/userdb", "/var/lib/sss/mc", "/var/lib/sss/pipes", "/etc/ssh/ssh_known_hosts", "/etc/ssh/ssh_known_hosts2",
		"/etc/ssl", "/etc/pki", "/etc/ca-certificates", "/etc/crypto-policies", "/etc/static", "/var/lib/ca-certificates", "/nix/store",
	}
)

// EngineGrants are the paths EngineCommandInFolder grants program beside its caller's:
// readable and executable ones, and the one device.
func EngineGrants(program string) (read []string, device string) {
	read = append(append([]string{}, engineProgramDirs...), engineFiles...)
	for _, dir := range []string{filepath.Dir(program), filepath.Dir(realPath(program))} {
		switch {
		case contains(engineStore, dir):
			dir = engineStore
		case slices.ContainsFunc(engineProgramDirs, func(system string) bool { return contains(system, dir) }):
			continue
		}
		if !slices.Contains(read, dir) {
			read = append(read, dir) // a program installed outside the system directories: its own directory
		}
	}
	return read, engineDevice
}

// EngineCommandInFolder is a command of the engine's own that runs nothing a session wrote:
// the engine's git, with its hooks, filters and transports off and its configuration the
// engine's. It is started in folder, the directory the engine holds, in a Landlock domain
// that grants the policy's paths (folder itself through its handle, never by its name) and
// EngineGrants. The helper starts the program only while the folder's name still leads to
// the directory held; and since the domain follows what the directory is, a name that
// leads elsewhere when the program resolves it again gets the kernel's refusal there.
//
// It gets the read-only mounts of every confined child (coreconfine.KeepRestReadOnly), and neither
// the cover that keeps a session's tool away from the engine user's user manager nor a session's
// limits: a command that executes nothing of the session's has no one in it to ask.
//
// It is for a host that confines (Probe) and a folder that is held; any other call is
// refused, since the caller then has nothing that bounds the command.
func EngineCommandInFolder(ctx context.Context, p Policy, folder *os.File, program string, args ...string) (*exec.Cmd, State, error) {
	state := Probe()
	if state.Mode != ModeLandlock || folder == nil {
		return nil, state, errors.New("confine: an engine command in a held folder needs Landlock and the folder's handle")
	}
	for _, group := range [][]string{p.ReadWrite, p.ReadOnly, p.Protect} {
		for _, path := range group {
			if !filepath.IsAbs(path) {
				return nil, state, fmt.Errorf("confine: %q is not an absolute path", path)
			}
		}
	}
	cmd := exec.CommandContext(ctx, program, args...) // #nosec G204 -- the engine's own program and argv; no shell
	if cmd.Err != nil {
		return nil, state, cmd.Err
	}
	var err error
	if cmd.Path, err = filepath.Abs(cmd.Path); err != nil {
		return nil, state, err
	}
	// This engine's own image is started through its /proc link (SelfImage): what it is granted is
	// the directory of the file, never the process's /proc entry.
	installed := cmd.Path
	if self, serr := SelfImage(); serr == nil && self == cmd.Path {
		if exe, eerr := os.Executable(); eerr == nil {
			installed = exe
		}
	}
	read, device := EngineGrants(installed)
	q := coreconfine.Policy{
		ReadWrite: append([]string{}, p.ReadWrite...),
		ReadOnly:  append(append([]string{}, p.ReadOnly...), read...),
		Protect:   p.Protect,
		Devices:   []coreconfine.Device{{Path: device, Write: true}},
		Folder:    folder,
	}
	wrapped, err := coreconfine.Wrap(cmd, q)
	if err != nil {
		return nil, state, err
	}
	return cmd, state.lacking(wrapped.Reason), nil
}

// EngineCommand confines cmd, a git of the engine's own that reads what a session or a
// remote wrote, in place and before it starts. It reads and writes p's paths (ReadWrite, ReadOnly,
// Protect), EngineGrants of its program and of programs (what it starts in turn from elsewhere),
// and with network what a remote needs; the network itself is as it was. The caller's
// directory, environment and streams are its own to set, before or after; the descriptors it hands on
// (ExtraFiles) it sets before, since the confinement's follow them.
//
// It is for a git with no held folder (EngineCommandInFolder has one, and refuses a host that
// cannot confine). These ran before the engine confined them, some of them on hosts where no
// session starts, and they go on running there: a host without Landlock leaves cmd as it was, and
// one that gives no read-only mounts leaves it to Landlock alone. No person's home is among p's
// paths, so Landlock keeps the command from them all.
func EngineCommand(cmd *exec.Cmd, p Policy, network bool, programs ...string) error {
	if Probe().Mode != ModeLandlock {
		return nil
	}
	if cmd.Err != nil {
		return cmd.Err
	}
	path, err := filepath.Abs(cmd.Path)
	if err != nil {
		return err
	}
	cmd.Path = path
	read := append([]string{}, p.ReadOnly...)
	// Git names the temporary file of every object it writes with random bytes; so does TLS.
	devices := []coreconfine.Device{{Path: engineDevice, Write: true}, {Path: "/dev/urandom"}}
	for _, program := range append([]string{path}, programs...) {
		grants, _ := EngineGrants(program)
		read = append(read, grants...)
	}
	if network {
		read = append(read, engineNetworkRead...)
	}
	slices.Sort(read)
	q := coreconfine.Policy{
		ReadWrite: append([]string{}, p.ReadWrite...),
		ReadOnly:  slices.Compact(read),
		Protect:   p.Protect,
		Devices:   devices,
		// Git reads a held repository through its descriptor (gitpublish FetchHeld).
		HandedFiles: len(cmd.ExtraFiles),
	}
	_, err = coreconfine.Wrap(cmd, q)
	var host *HostLimitError
	if errors.As(err, &host) {
		q.WithoutRestReadOnly = true
		_, err = coreconfine.Wrap(cmd, q)
	}
	return err
}
