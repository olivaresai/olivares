// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import "errors"

// Mounts names paths of a writable grant that the child must see read-only. A
// Landlock right on a directory applies to everything beneath it, so a grant
// that contains a path cannot also deny it; a mount can. They are applied before
// Landlock, in a user and mount namespace of the child's own.
type Mounts struct {
	// ReadOnly are directories or files bound read-only: the child cannot create,
	// change, remove, rename or replace anything beneath them. The mount sits on
	// the node's own entry in its directory, so it lasts as long as the node: when
	// something outside the child's namespace deletes the node or renames another
	// over it (git replaces .git/config that way), the kernel detaches the mount
	// there and the child reaches the new node, writable.
	ReadOnly []string
	// ReadOnlyFiles are trees whose files must not change while the trees themselves stay as
	// they are: every regular file beneath each one (links not followed, mounts inside it
	// crossed) is bound read-only onto itself, so nothing can write or truncate it, and no
	// directory is. What may be made, removed or renamed in a directory is left to Landlock,
	// which refuses it with EACCES as it does on every ABI: a program that tolerates a refused
	// write there (OpenCode's .gitignore in its HOME/.opencode) meets the same refusal whatever
	// the kernel. This is exactly what Landlock ABI 3's truncation right adds. A tree that holds
	// more than ReadOnlyFilesLimit regular files is bound whole instead, as ReadOnly.
	ReadOnlyFiles []string
	// Pin are directories or files bound onto themselves, still writable, so the
	// child cannot rename or remove the path to put another one in its place.
	Pin []string
	// Hide are directories the child must not reach at all: each is covered, in the
	// child's mount namespace, by an empty read-only filesystem. Landlock does not
	// govern connect() to a socket at a path, so a directory that holds one (a
	// per-user runtime directory) can only be taken away, not denied.
	Hide []string
	// Isolate covers Root with a fresh tmpfs in the child's mount namespace so sibling
	// directories under Root do not exist at all (blocking chdir and stat, which Landlock
	// does not mediate). When Keep is non-empty (a directory strictly inside Root), only
	// Keep is bind-mounted back at its canonical path; otherwise Root is hidden completely.
	Isolate []DirIsolate `json:",omitempty"`
	// Create are nodes to make, when missing, once the host is known to apply
	// the mounts: a name the child could otherwise create itself, for a program
	// that reads it. Each is also listed in ReadOnly. They are not sent to the
	// helper.
	Create []Node `json:"-"`
	// Copies are directories the child sees as a read-only filesystem of its own that holds
	// the files named, written by the child, so they belong to its user. A program that trusts
	// a file only when root or its own user owns it (OpenSSH's Include) refuses root's files
	// in the child's user namespace, where root has no mapping; the copies keep their text.
	// The caller vets what is copied (SSHClientConfigCopies): nothing the child could not read.
	Copies []DirCopy `json:",omitempty"`
	// Refused, when set, says why these mounts cannot keep what they name read-only (a
	// guarded file with another hard link, which a bind does not cover): the caller does
	// not start the child. WrapMounts does not read it.
	Refused error `json:"-"`
	// Over are regular files the child sees in place of others: each Target shows Source,
	// read-only, in the child's mount namespace, applied in order before the other mounts
	// (Pin, ReadOnly, ...). A program the child would run by Target's path runs Source.
	Over []BindOver `json:",omitempty"`
	// Own are regular files the child sees as copies of its own, each at its file's path. A program
	// may set the mode of a file that is read-only for it before it runs it (npm does, for the
	// programs of a package it links): the change works on the copy and stays there. Landlock
	// decides what the child may write at that path, as for any other file.
	Own []OwnCopy `json:",omitempty"`
	// Rest, when set, makes everything the child may not write read-only (KeepRestReadOnly).
	Rest *RestReadOnly `json:",omitempty"`
}

// RestReadOnly makes every mount of the child's namespace read-only except the paths it names, so
// what the child may not write is read-only at every Landlock ABI, by the mounts as well as by
// Landlock. A write there answers EROFS. It is applied before the other mounts.
type RestReadOnly struct {
	// Writable are the paths the child may write, with what is mounted inside them.
	Writable []string `json:",omitempty"`
	// Judged are the ones of Writable the caller judged (Policy.Folder, Policy.JudgedDirs): each is
	// that very directory, or the child is not started.
	Judged []ReadFile `json:",omitempty"`
	// ReadOnly are paths kept read-only inside a writable one.
	ReadOnly []string `json:",omitempty"`
	// Files are trees kept as Mounts.ReadOnlyFiles keeps them, file by file.
	Files []string `json:",omitempty"`
	// OwnTempSource names the tmpfs of the launch's own /tmp and /var/tmp (Policy.OwnTempSource),
	// which stays writable.
	OwnTempSource string `json:",omitempty"`
	// Unanswering are network mounts whose server did not answer when the child was started. They
	// are left as they are: reaching them would wait for the server.
	Unanswering []string `json:",omitempty"`
}

// BindOver binds the regular file Source onto the regular file Target, read-only.
type BindOver struct {
	Source string
	Target string
}

// OwnCopy is a file of Mounts.Own.
type OwnCopy struct {
	// File is the file as the caller judged it (ReadFileOf): when another one is at its path, the
	// child is not started.
	File ReadFile
	// In is a directory the child may write. The copy is made on a tmpfs that covers In in
	// the child's mount namespace until the copy is bound, with the label it would have in In,
	// so no other writer to In ever sees it. Where the host refuses that tmpfs, the copy has a
	// name in In itself until it is bound, and only a private directory guarantees that no
	// other writer to In reaches it meanwhile.
	In string
}

// DirIsolate is a directory tree whose sibling entries are removed from the child's mount
// namespace, keeping at most Keep (a directory strictly inside Root) visible at its path.
type DirIsolate struct {
	Root string
	Keep string `json:",omitempty"`
}

// DirCopy is a directory of Mounts.Copies and the files the child sees in it.
type DirCopy struct {
	Path  string
	Files []FileCopy
}

// FileCopy is one file of a DirCopy: a plain name in it and its text.
type FileCopy struct {
	Name    string
	Content []byte
}

// Node is a directory, or a file with Content, that WrapMounts makes when it is
// missing.
type Node struct {
	Path    string
	Dir     bool
	Content string
	// In is the directory Path names an entry of, as the caller judged it (ReadFileOf):
	// when set, the node is made in that directory only. It is opened with no link in any
	// of its names and must have that identity; otherwise WrapMounts makes nothing and
	// returns ErrNodeDirectoryChanged, not ErrMountsUnavailable, so the child is not
	// started. Unset, the node is made where Path leads.
	In ReadFile
}

// ErrNodeDirectoryChanged is returned by WrapMounts when a node's directory is not the one
// the caller judged (Node.In).
var ErrNodeDirectoryChanged = errors.New("confine: the directory of a node to make is not the directory that was checked")

// ErrMountsUnavailable is wrapped by WrapMounts when this host cannot give the
// child a mount namespace. The child can still be started without the mounts.
var ErrMountsUnavailable = errors.New("confine: this host does not allow unprivileged user and mount namespaces")

const (
	// mountsArg is followed by the number of the descriptor that holds the layer (putMountsLayer).
	mountsArg      = "--mounts-fd-v1"
	mountsProbeArg = "--mounts-probe-v1"

	// publishedMountsArg is followed by the layer itself, as JSON: the form the published 1.0.0
	// and 1.0.1 engines send. This binary never sends it, and its helper takes it so that an
	// engine of those releases still running while an update replaces the binary on disk
	// (the helper is the file at the engine's path) still starts its children with the mounts
	// it asked for (ConsumeMounts).
	publishedMountsArg = "--mounts-v1"

	// mountsHideProbeArg also covers the probe's directory, as a run covers a user
	// manager's.
	mountsHideProbeArg = "--mounts-probe-hide-v1"

	// mountsRecursiveProbeArg binds the probe's directory read-only with mount_setattr, as a
	// run must for a read-only path with a mount inside it.
	mountsRecursiveProbeArg = "--mounts-probe-recursive-v1"

	// mountsCoverProbeArg covers the directory it names, as a run covers a folder of people's
	// homes (ProbeCover): the directory is a real one, not the probe's own.
	mountsCoverProbeArg = "--mounts-probe-cover-v1"

	// mountsRestProbeArg makes the read-only mounts of a child (RestReadOnly), with the directory it
	// names as what is to be kept read-only; the network mounts named after it are left as they are.
	mountsRestProbeArg = "--mounts-probe-rest-v1"

	// mountRefusedExit is that probe's exit code when it runs in its own user and mount namespace
	// and the kernel answers the mount call itself with EPERM or EACCES. Every other failure exits
	// with another code, or never starts the probe.
	mountRefusedExit = 123
)

// ReadOnlyFilesLimit is the number of regular files a launch binds one by one
// (Mounts.ReadOnlyFiles); a tree with more is bound whole. It keeps a session's mount
// table, and the time its mounts take, bounded for a large read-only folder.
const ReadOnlyFilesLimit = 10000
