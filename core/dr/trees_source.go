// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// UnknownID is an id SourceAccount could not read from a bundle. No entry has it.
const UnknownID = -1

// SourceAccount is the engine's account where the backup m describes was taken, read from
// work, the opened bundle: the owner and group of the data directory there, as the bundle
// recorded it above a registered folder inside it, and else of the top directories of the
// data directory's own subtrees (dataTrees names them), when those that are not root's
// agree. Root is never taken for the engine's account, so that what root owned in a
// registered folder stays root's. An id the bundle does not say is UnknownID: nothing is
// guessed from this machine's accounts.
func SourceAccount(c *KeyCipher, work string, m *Manifest, dataTrees []string) (TreeAccount, error) {
	var tops []TreeAccount
	var dataDirs []string
	for _, t := range m.Trees {
		if t.Kind != TreeKindData || !slices.Contains(dataTrees, t.Name) {
			continue
		}
		top, err := treeTopOwner(c, work, t)
		if err != nil {
			return TreeAccount{}, fmt.Errorf("read the owner of %s: %w", t.ID, err)
		}
		tops, dataDirs = append(tops, top), append(dataDirs, filepath.Dir(t.Path))
	}
	var dirs []TreeAccount
	for _, t := range m.Trees {
		for _, d := range t.Parents {
			if slices.Contains(dataDirs, d.Path) {
				dirs = append(dirs, TreeAccount{UID: d.UID, GID: d.GID})
			}
		}
	}
	uid := func(a TreeAccount) int { return a.UID }
	gid := func(a TreeAccount) int { return a.GID }
	from := TreeAccount{UID: agreedID(dirs, uid), GID: agreedID(dirs, gid)}
	if from.UID == UnknownID {
		from.UID = agreedID(tops, uid)
	}
	if from.GID == UnknownID {
		from.GID = agreedID(tops, gid)
	}
	return from, nil
}

// agreedID is the one id, other than root's, that of reads from accounts, or UnknownID when
// there is none or there are several.
func agreedID(accounts []TreeAccount, of func(TreeAccount) int) int {
	id := UnknownID
	for _, a := range accounts {
		switch n := of(a); {
		case n == 0 || n == UnknownID || n == id:
		case id != UnknownID:
			return UnknownID
		default:
			id = n
		}
	}
	return id
}

// treeTopOwner is the owner and group of the top directory of t, the first entry of its tar.
func treeTopOwner(c *KeyCipher, work string, t Tree) (TreeAccount, error) {
	in, err := OpenTreeMember(work, t)
	if err != nil {
		return TreeAccount{}, err
	}
	defer func() { _ = in.Close() }()
	pr, pw := io.Pipe()
	opened := make(chan struct{})
	go func() {
		defer close(opened)
		_ = pw.CloseWithError(c.openStream(pw, in))
	}()
	// Closing the pipe stops the opening of what is left of the tree, before in is closed.
	defer func() { _ = pr.Close(); <-opened }()
	hdr, err := tar.NewReader(pr).Next()
	if err != nil {
		return TreeAccount{}, err
	}
	if strings.TrimSuffix(hdr.Name, "/") != "." || hdr.Typeflag != tar.TypeDir {
		return TreeAccount{UID: UnknownID, GID: UnknownID}, nil
	}
	return TreeAccount{UID: hdr.Uid, GID: hdr.Gid}, nil
}

// maxOwnerPaths is how many entries a report names for a person to check.
const maxOwnerPaths = 5

// final is where the entry restored at path lies once the caller has moved the tree (Final).
func (tg TreeTarget) final(path string) string {
	if tg.Final == "" {
		return path
	}
	rel, err := filepath.Rel(tg.Dest, path)
	if err != nil {
		return path
	}
	return filepath.Join(tg.Final, rel)
}

// ownerBefore is the owner and group of what lies where the entry restored at path goes, or nil
// when nothing does or the tree's owners are not counted (countOwner).
func (tg TreeTarget) ownerBefore(path string) *TreeAccount {
	if tg.Source == nil {
		return nil
	}
	info, err := os.Lstat(tg.final(path))
	if err != nil {
		return nil
	}
	uid, gid, ok := treeOwnerOf(info)
	if !ok {
		return nil
	}
	return &TreeAccount{UID: uid, GID: gid}
}

// countOwner counts e, given uid and gid, for a tree restored with tg.Source. An entry that was
// there with that owner and group changes hands in nothing, so a second run counts it only when
// another account's number gives it to tg.Account (takesOwner), which still is so.
func (r *TreeRestoreReport) countOwner(tg TreeTarget, e treeEntry, uid, gid int) {
	if tg.takesOwner(e.hdr) {
		r.noteTaken(tg, e.path)
	}
	if tg.Source == nil || e.was != nil && *e.was == (TreeAccount{UID: uid, GID: gid}) {
		return
	}
	if uid != e.hdr.Uid || gid != e.hdr.Gid {
		if r.OwnerMapped++; r.OwnerMappedAt == "" {
			r.OwnerMappedAt = tg.final(e.path)
		}
	}
	if e.hdr.Uid != tg.Source.UID || e.hdr.Gid != tg.Source.GID {
		r.OwnerKept++
	}
}

// takesOwner reports whether hdr's owner or group, another account's where the backup was taken, has
// the number of tg.Account here. Where the bundle does not say the engine's number, none is known to
// be another account's.
func (tg TreeTarget) takesOwner(hdr *tar.Header) bool {
	return tg.takesID(hdr.Uid, func(a TreeAccount) int { return a.UID }) ||
		tg.takesID(hdr.Gid, func(a TreeAccount) int { return a.GID })
}

// takesID is takesOwner for one id, that of reads from an account.
func (tg TreeTarget) takesID(id int, of func(TreeAccount) int) bool {
	if tg.Source == nil {
		return false
	}
	from := of(tg.engine(nil))
	return from != UnknownID && id != from && id == of(*tg.Account)
}

// noteTaken counts the entry tg restored at path in OwnerTaken, once when two trees of the restore
// hold it: a registered folder and one inside it.
func (r *TreeRestoreReport) noteTaken(tg TreeTarget, path string) {
	if tg.taken[path] {
		return
	}
	if tg.taken != nil {
		tg.taken[path] = true
	}
	if r.OwnerTaken++; len(r.OwnerTakenAt) < maxOwnerPaths {
		r.OwnerTakenAt = append(r.OwnerTakenAt, tg.final(path))
	}
}

// A POSIX ACL as Linux stores it in an extended attribute: a version, then entries of a tag,
// a permission and an id (linux/posix_acl_xattr.h), little-endian.
const (
	posixACLVersion = 2
	posixACLHeader  = 4
	posixACLEntry   = 8
	posixACLUser    = 0x02
	posixACLGroup   = 0x08
)

// acl is value, a POSIX ACL of an entry of the tree, with the entries that name the engine's
// account where the backup was taken naming tg.Account, as owner does for the entry's owner.
// An entry that already named tg.Account's number, another account's there, gives way to the
// engine's: an ACL names an account once. Where the engine's had none, it stays, and taken
// reports that it lets tg.Account in. A value of another shape is returned as it is.
func (tg TreeTarget) acl(top *tar.Header, value []byte) (_ []byte, taken bool) {
	if tg.Account == nil || len(value) < posixACLHeader || (len(value)-posixACLHeader)%posixACLEntry != 0 ||
		binary.LittleEndian.Uint32(value) != posixACLVersion {
		return value, false
	}
	from := tg.engine(top)
	ids := map[uint16]func(TreeAccount) int{
		posixACLUser:  func(a TreeAccount) int { return a.UID },
		posixACLGroup: func(a TreeAccount) int { return a.GID },
	}
	named := func(entry []byte) (tag uint16, id int) {
		return binary.LittleEndian.Uint16(entry), int(binary.LittleEndian.Uint32(entry[4:]))
	}
	names := map[uint16]bool{}
	entries := slices.Collect(slices.Chunk(value[posixACLHeader:], posixACLEntry))
	for _, entry := range entries {
		if tag, id := named(entry); ids[tag] != nil && id == ids[tag](from) {
			names[tag] = true
		}
	}
	out := slices.Clone(value[:posixACLHeader])
	for _, entry := range entries {
		tag, id := named(entry)
		switch of := ids[tag]; {
		case of == nil:
		case names[tag] && id == of(from):
			entry = slices.Clone(entry)
			binary.LittleEndian.PutUint32(entry[4:], uint32(of(*tg.Account))) // #nosec G115 -- a uid or gid this system gave
		case names[tag] && id == of(*tg.Account):
			continue
		case binary.LittleEndian.Uint16(entry[2:]) != 0 && tg.takesID(id, of):
			taken = true
		}
		out = append(out, entry...)
	}
	return out, taken
}
