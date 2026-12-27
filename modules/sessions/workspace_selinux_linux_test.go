// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func buildPOSIXACL(entries ...struct {
	tag  uint16
	perm uint16
	id   uint32
}) []byte {
	buf := make([]byte, 4+8*len(entries))
	binary.NativeEndian.PutUint32(buf[:4], posixACLVersion)
	for i, e := range entries {
		off := 4 + 8*i
		binary.NativeEndian.PutUint16(buf[off:off+2], e.tag)
		binary.NativeEndian.PutUint16(buf[off+2:off+4], e.perm)
		binary.NativeEndian.PutUint32(buf[off+4:off+8], e.id)
	}
	return buf
}

func TestSELinuxFolderRefusalRejectsEPERM(t *testing.T) {
	labeledHost(t, "var_t", true)
	eperm := &os.PathError{Op: "mkdir", Path: "/srv/immut", Err: unix.EPERM}
	if msg := selinuxFolderRefusal("/srv/immut", "/srv/immut", eperm, true, "add the folder again"); msg != "" {
		t.Fatalf("EPERM (e.g. chattr +i) must not blame SELinux, got %q", msg)
	}
	eacces := &os.PathError{Op: "mkdir", Path: "/srv/var", Err: unix.EACCES}
	if msg := selinuxFolderRefusal("/srv/var", "/srv/var", eacces, true, "add the folder again"); msg == "" {
		t.Fatalf("EACCES under enforcing olivares_t should name SELinux")
	}
}

// /srv has the free type var_t, and the command that labels it would relabel what every program keeps there: neither the
// folder nor a link to it gets one.
func TestSELinuxFolderRefusalGivesNoCommandForASystemFolder(t *testing.T) {
	labeledHost(t, "var_t", true)
	for name, want := range map[string]string{"/srv": "/srv", "/home/ana/shared": "/srv", "/": "/"} {
		info, ok := selinuxFolderRefusalInfo(name, want, nil, true, "add", "add the folder again")
		if !ok || info.Command != "" || strings.Contains(info.Message, "sudo") || !strings.Contains(info.Message, "a new one inside it") {
			t.Errorf("the refusal of %s, which is %s = %+v, want no command and a folder inside it", name, want, info)
		}
	}
	if info, ok := selinuxFolderRefusalInfo("/srv/team", "/srv/team", nil, true, "add", "add the folder again"); !ok || info.Command != FolderLabelCommand("/srv/team") {
		t.Errorf("the refusal of /srv/team = %+v, want its command", info)
	}
}

func TestPOSIXACLAllowsMatchesKernelPrecedence(t *testing.T) {
	const (
		fileUID = 0
		fileGID = 994
		olivUID = 994
		undefID = 0xffffffff
	)
	inOlivGroup := func(gid uint32) bool { return gid == fileGID }

	// setfacl -m u:olivares:--- on 0770 root:olivares: group allows rwx, named user denies ---.
	denyNamedUser := buildPOSIXACL(
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLUserObj, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLUser, 0o0, olivUID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLGroupObj, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLMask, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLOther, 0o0, undefID},
	)
	if posixACLAllows(denyNamedUser, olivUID, fileUID, fileGID, inOlivGroup, 0o3) {
		t.Errorf("u:olivares:--- must deny write even when group has rwx")
	}
	if posixACLAllows(denyNamedUser, olivUID, fileUID, fileGID, inOlivGroup, 0o5) {
		t.Errorf("u:olivares:--- must deny read even when group has rwx")
	}

	// Named user has rwx, but mask restricts to r-x: read allowed, write denied.
	maskedNamedUser := buildPOSIXACL(
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLUserObj, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLUser, 0o7, olivUID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLGroupObj, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLMask, 0o5, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLOther, 0o0, undefID},
	)
	if !posixACLAllows(maskedNamedUser, olivUID, fileUID, fileGID, inOlivGroup, 0o5) {
		t.Errorf("u:olivares:rwx with mask r-x should allow read+search")
	}
	if posixACLAllows(maskedNamedUser, olivUID, fileUID, fileGID, inOlivGroup, 0o3) {
		t.Errorf("u:olivares:rwx with mask r-x must deny write+search")
	}

	// Owner is not restricted by ACL_MASK.
	if !posixACLAllows(maskedNamedUser, fileUID, fileUID, fileGID, inOlivGroup, 0o3) {
		t.Errorf("owner should ignore ACL_MASK")
	}

	// Group denied by mask::---.
	maskedGroup := buildPOSIXACL(
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLUserObj, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLGroupObj, 0o7, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLMask, 0o0, undefID},
		struct {
			tag, perm uint16
			id        uint32
		}{posixACLOther, 0o7, undefID},
	)
	if posixACLAllows(maskedGroup, olivUID, fileUID, fileGID, inOlivGroup, 0o5) {
		t.Errorf("matching group denied by mask::--- must not fall through to other")
	}

	// Malformed or unknown version returns false conservatively.
	if posixACLAllows([]byte{1, 0, 0, 0}, olivUID, fileUID, fileGID, inOlivGroup, 0o5) {
		t.Errorf("wrong ACL version must return false")
	}
	if posixACLAllows([]byte{2, 0, 0}, olivUID, fileUID, fileGID, inOlivGroup, 0o5) {
		t.Errorf("truncated ACL must return false")
	}
}
