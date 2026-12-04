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
// It gets no mount layer and no session limits: the layer keeps a session's tool away from
// the engine user's user manager, and a command that executes nothing of the session's has
// no one in it to ask.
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
	read, device := EngineGrants(cmd.Path)
	q := coreconfine.Policy{
		ReadWrite: append([]string{}, p.ReadWrite...),
		ReadOnly:  append(append([]string{}, p.ReadOnly...), read...),
		Protect:   p.Protect,
		Devices:   []coreconfine.Device{{Path: device, Write: true}},
		Folder:    folder,
	}
	if _, err = coreconfine.Wrap(cmd, q); err != nil {
		return nil, state, err
	}
	return cmd, state, nil
}
