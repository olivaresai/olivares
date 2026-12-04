// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"

	"github.com/olivaresai/olivares/core/license/aptrefresh"
	"github.com/olivaresai/olivares/core/license/dnfrefresh"
)

var id128 = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ReadAPTHandoff is ReadDNFHandoff for the handoff of apt-refresh.
func ReadAPTHandoff(dir, cycle, invocation string, uid int) (aptrefresh.Document, error) {
	var doc aptrefresh.Document
	data, err := readHandoff(dir, cycle, invocation, uid, aptrefresh.MaxHandoffBytes, &doc)
	if err != nil {
		return aptrefresh.Document{}, err
	}
	return doc, checkHandoff(doc.Marshal, data, doc.Cycle, doc.Invocation, cycle, invocation)
}

// ReadDNFHandoff returns the handoff of cycle that the product published into dir, which must be a directory of uid
// with mode 0700 that is not a symbolic link. The file must be a regular, private file of uid, within the product's
// size bound, and byte for byte the canonical form of a document that passes the product's own schema; and it must
// name this cycle and invocation, so a handoff made by hand, or left by another run, is refused. Any outcome that is
// valid is returned, issued or not, so the caller can name it.
func ReadDNFHandoff(dir, cycle, invocation string, uid int) (dnfrefresh.Document, error) {
	var doc dnfrefresh.Document
	data, err := readHandoff(dir, cycle, invocation, uid, dnfrefresh.MaxHandoffBytes, &doc)
	if err != nil {
		return dnfrefresh.Document{}, err
	}
	return doc, checkHandoff(doc.Marshal, data, doc.Cycle, doc.Invocation, cycle, invocation)
}

// checkHandoff holds a decoded handoff to the bytes it was read from and to this cycle and invocation. The product's
// own writer produced exactly Marshal's bytes: equality is the whole validation, and it refuses trailing bytes,
// reordered or extra fields and anything the schema's checks refuse.
func checkHandoff(marshal func() ([]byte, error), data []byte, gotCycle string, gotInvocation *string, cycle, invocation string) error {
	canonical, err := marshal()
	if err != nil || !bytes.Equal(canonical, data) {
		return errors.New("entitledrepo: the handoff is not the canonical form of a valid document")
	}
	if gotCycle != cycle || gotInvocation == nil || *gotInvocation != invocation {
		return errors.New("entitledrepo: the handoff belongs to another cycle or invocation")
	}
	return nil
}

// readHandoff reads <dir>/<cycle>.json under the custody rules of ReadDNFHandoff and decodes it into doc.
func readHandoff(dir, cycle, invocation string, uid, limit int, doc any) ([]byte, error) {
	if !id128.MatchString(cycle) || !id128.MatchString(invocation) {
		return nil, errors.New("entitledrepo: the cycle and the invocation must be 32 lowercase hexadecimal characters")
	}
	if info, err := os.Lstat(dir); err != nil {
		return nil, fmt.Errorf("entitledrepo: inspect the handoff directory: %w", err)
	} else if info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("entitledrepo: the handoff directory %s is a symbolic link", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: open the handoff directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	dirInfo, err := root.Stat(".")
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: inspect the handoff directory: %w", err)
	}
	if !ownedBy(dirInfo, uid) || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0o700 {
		return nil, fmt.Errorf("entitledrepo: %s must be a directory of uid %d with mode 0700", dir, uid)
	}
	name := cycle + ".json"
	linkInfo, err := root.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: the handoff of cycle %s is not there: %w", cycle, err)
	}
	// The product user owns the directory and can leave a named pipe or a link here. The name is refused early when
	// it is not a regular file; the user can still swap one in after this, so the open does not block and what it
	// opened is what is checked.
	if !linkInfo.Mode().IsRegular() {
		return nil, errors.New("entitledrepo: the handoff is not the regular file the directory names")
	}
	f, err := openHandoff(root, name)
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: open the handoff: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: inspect the handoff: %w", err)
	}
	switch {
	// What was opened decides: a swap after the inspection hands over nothing but a regular, private file of uid.
	case !info.Mode().IsRegular():
		return nil, errors.New("entitledrepo: the handoff is not the regular file the directory names")
	case !ownedBy(info, uid) || info.Mode().Perm()&0o077 != 0:
		return nil, fmt.Errorf("entitledrepo: the handoff must be private to uid %d", uid)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: read the handoff: %w", err)
	}
	if len(data) > limit {
		return nil, errors.New("entitledrepo: the handoff is larger than the product writes")
	}
	if err := json.Unmarshal(data, doc); err != nil {
		return nil, errors.New("entitledrepo: the handoff is not a document of the product's schema")
	}
	return data, nil
}

// ownedBy reports whether the kernel names uid as the owner of info.
func ownedBy(info fs.FileInfo, uid int) bool {
	owner, ok := ownerUID(info)
	return ok && owner == uid
}
