// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

import (
	"path/filepath"
	"regexp"
	"slices"
)

// freeFolderTypes are the SELinux types a folder has when no service has it: what the host's policy gives a new folder
// by its place (/srv, /opt, /mnt, /tmp, a new top folder, a person's own files) and what a network or FUSE mount shows.
// The home directory of a person is not one of them: sshd and the login read files in it by their own types.
const freeFolderTypes = "(cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t"

var freeFolderType = regexp.MustCompile("^" + freeFolderTypes + "$")

// systemFolders hold the folders of every program of the host. Some of them have a free type (/srv and /var: var_t,
// /usr and /opt: usr_t), and a command that labels one of them gives its type to everything in it.
var systemFolders = []string{
	"/", "/boot", "/etc", "/home", "/media", "/mnt", "/opt", "/root", "/run", "/srv", "/tmp", "/usr", "/usr/local",
	"/usr/local/share", "/usr/share", "/var", "/var/cache", "/var/lib", "/var/log", "/var/opt", "/var/tmp",
}

// SystemFolder reports whether path is itself one of the folders that hold the folders of every program. A folder inside
// one of them is not.
func SystemFolder(path string) bool { return slices.Contains(systemFolders, filepath.Clean(path)) }

// FolderFree reports whether the folder at path, of the SELinux type seType, can take another type. A folder of any other
// type belongs to a service or to the system (httpd_sys_content_t: the web server's): labeling it, and with restorecon
// -RF everything in it, takes it from that service, so no command that does it is printed. Nor is one for a SystemFolder.
func FolderFree(path, seType string) bool {
	return !SystemFolder(path) && freeFolderType.MatchString(seType)
}
