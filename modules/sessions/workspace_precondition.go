// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// PUT .../files/raw replaces the whole file with the body, and a move replaces an
// existing target, so a replace states which version it replaces (RFC 9110 conditional
// requests). The version is the ETag a read returns: a keyed digest of the file's size,
// its mtime and the hash of the bytes a read of it returns. It is opaque on purpose: a
// refused write answers with the current version even for a file whose read the DLP
// posture denies, and a plain hash there would let a writer test guesses at the content.
// The key lives as long as the engine process, so a version read before a restart is
// refused (412) and read again; it is never taken for current.
//
//   - If-None-Match: * creates only, through the exclusive create the wiki uses: 409 when
//     the name exists.
//   - If-Match: <etag> replaces only that version: 412 with the current ETag otherwise.
//     A replace names the version it read; "*" is no version.
//   - A file larger than the folder's read limit was read cut: a replace is refused (409)
//     unless the body is as long as the file, so a cut read never replaces the whole.
//   - With neither header the call behaves as it did before preconditions: a write replaces
//     what is there (a new file is created) and a move replaces its target. Preconditions are
//     enforced only when a header states one. The one refusal that needs no header is a name
//     that holds anything but a regular file, which a write could only hang on.
//   - A move that sends If-Match onto a target is refused unless it names that target's
//     version (412).

// writeCondition is the precondition one raw write carries. A nil condition is an
// internal write (wiki seeding, tests) that checks nothing.
type writeCondition struct {
	ifMatch    string
	createOnly bool // If-None-Match: *
}

func rawWriteCondition(r *http.Request) *writeCondition {
	return &writeCondition{
		ifMatch:    r.Header.Get("If-Match"),
		createOnly: strings.TrimSpace(r.Header.Get("If-None-Match")) == "*",
	}
}

const (
	msgNameExists = "A file with this name already exists. Choose another name, or read the file and send its etag as If-Match to replace it."
	msgChanged    = "The file changed after it was read. Read it again (its current version is in the ETag header) and merge before saving."
	msgGone       = "The file no longer exists. List the folder again before saving."
	msgNotRegular = "The path is not a regular file (a folder, link, pipe, device or socket); only a regular file can be written here."
)

// versionErr is a refused raw write; etag is the file's current version, when it has one.
type versionErr struct {
	status int
	msg    string
	etag   string
}

func (e *versionErr) Error() string { return e.msg }

// rawWriteLedger serializes the check and the write of one path and holds the key that
// makes versions opaque.
//
// Each absolute path has its own lock, so a write that is slow in its DLP pass or its
// audit seal delays only the writes of that same path. The key is the file's absolute
// path and nothing else: two folders registered on one directory, in one tenant or two,
// write one file, and its writes must take turns.
type rawWriteLedger struct {
	mu      sync.Mutex
	paths   map[string]*pathLock
	keyOnce sync.Once
	key     [32]byte
}

// pathLock is the lock of one path. refs counts its holder and its waiters; the entry
// leaves the map with the last of them.
type pathLock struct {
	mu   sync.Mutex
	refs int
}

// lock takes abs's lock and returns its release. The reference is taken under l.mu before
// waiting outside it, so a release never drops an entry a waiter still points at.
func (l *rawWriteLedger) lock(abs string) func() {
	l.mu.Lock()
	if l.paths == nil {
		l.paths = map[string]*pathLock{}
	}
	p := l.paths[abs]
	if p == nil {
		p = &pathLock{}
		l.paths[abs] = p
	}
	p.refs++
	l.mu.Unlock()

	p.mu.Lock()
	return func() {
		// Unlock before dropping the reference: an entry dropped while still locked could be
		// replaced by a fresh one, and its writer would run beside this one.
		p.mu.Unlock()
		l.mu.Lock()
		p.refs--
		if p.refs == 0 {
			delete(l.paths, abs)
		}
		l.mu.Unlock()
	}
}

// version is the opaque version of a file of this size and mtime holding bytes with this
// SHA-256.
func (l *rawWriteLedger) version(size int64, mtime time.Time, contentHash string) string {
	l.keyOnce.Do(func() { _, _ = rand.Read(l.key[:]) })
	mac := hmac.New(sha256.New, l.key[:])
	_, _ = fmt.Fprintf(mac, "%d-%d-%s", size, mtime.UnixNano(), contentHash)
	return `"` + hex.EncodeToString(mac.Sum(nil)[:16]) + `"`
}

// currentVersion is the version a read of name, below the folder's held root, would return
// now; exists is false when there is no entry. A non-regular entry, a link included, exists
// with no version.
func (l *rawWriteLedger) currentVersion(root *os.Root, name string, limit int64) (version string, info fs.FileInfo, exists bool, err error) {
	info, err = root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	if !info.Mode().IsRegular() {
		return "", info, true, nil
	}
	f, err := openRegularWithin(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, false, nil // removed after the Lstat
	}
	if err != nil {
		// Swapped for a pipe, link or folder after the Lstat, or unreadable: it has no
		// version, and the callers refuse an entry that is not a regular file.
		return "", info, true, nil
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, limit)); err != nil {
		return "", nil, false, err
	}
	return l.version(info.Size(), info.ModTime(), hex.EncodeToString(h.Sum(nil))), info, true, nil
}

// etagMatches reports whether the If-Match list names version.
func etagMatches(header, version string) bool {
	if version == "" {
		return false
	}
	for _, tag := range strings.Split(header, ",") {
		if strings.TrimSpace(tag) == version {
			return true
		}
	}
	return false
}

// check refuses a raw write of bodyLen bytes to name, below the held root, that would lose
// data. The caller holds the path's lock until the write is done. A create-only write is
// refused here before it is recorded; its exclusive create refuses a name another writer
// made meanwhile.
func (c *writeCondition) check(ledger *rawWriteLedger, root *os.Root, name string, limit, bodyLen int64) error {
	if !c.createOnly && c.ifMatch == "" {
		// No precondition: the call behaves as before. Only a name that is no regular
		// file is refused, by refuseNonRegular and the write's own open.
		return nil
	}
	version, info, exists, err := ledger.currentVersion(root, name, limit)
	if err != nil {
		return mapFSErr(err)
	}
	if exists && !info.Mode().IsRegular() {
		return &versionErr{http.StatusConflict, msgNotRegular, ""}
	}
	if c.createOnly && exists {
		return &versionErr{http.StatusConflict, msgNameExists, version}
	}
	if !exists {
		if c.ifMatch != "" {
			return &versionErr{http.StatusPreconditionFailed, msgGone, ""}
		}
		return nil
	}
	switch {
	case c.ifMatch != "" && !etagMatches(c.ifMatch, version):
		return &versionErr{http.StatusPreconditionFailed, msgChanged, version}
	case info.Size() > limit && bodyLen != info.Size():
		return &versionErr{http.StatusConflict, "The file is larger than the folder's read limit, so its read was cut; saving it would drop the rest of the file. Raise the folder's read limit, read the whole file and save that.", version}
	}
	return nil
}

// refuseNonRegular refuses a name that holds anything but a regular file, before the
// path lock is taken: writing a pipe would block while holding it. The jail resolved
// the links of an existing path, so a link here is one it could not resolve.
func refuseNonRegular(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return mapFSErr(err)
	case !info.Mode().IsRegular():
		return &versionErr{http.StatusConflict, msgNotRegular, ""}
	}
	return nil
}

// writeRegular replaces the content of the regular file name, below the held root, or
// creates it. The open never blocks on a pipe and never follows a link out of root; the
// descriptor, not the name, is checked to be a regular file before anything is written.
func writeRegular(root *os.Root, name string, content []byte) error {
	file, _, err := openForWrite(root, name)
	if errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.EISDIR) || errors.Is(err, syscall.ELOOP) {
		return &versionErr{http.StatusConflict, msgNotRegular, ""}
	}
	if err != nil {
		return mapFSErr(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return mapFSErr(err)
	}
	if !info.Mode().IsRegular() {
		return &versionErr{http.StatusConflict, msgNotRegular, ""}
	}
	if err := file.Truncate(0); err != nil {
		return mapFSErr(err)
	}
	if _, err := file.Write(content); err != nil {
		return mapFSErr(err)
	}
	return mapFSErr(file.Close())
}

// moveTargetCheck refuses a move whose If-Match does not name its target's version. A move
// with no If-Match replaces its target, as it did before.
func (l *rawWriteLedger) moveTargetCheck(root *os.Root, name, ifMatch string, limit int64) error {
	if ifMatch == "" {
		return nil
	}
	version, _, exists, err := l.currentVersion(root, name, limit)
	switch {
	case err != nil:
		return mapFSErr(err)
	case !exists:
		return &versionErr{http.StatusPreconditionFailed, msgGone, ""}
	case !etagMatches(ifMatch, version):
		return &versionErr{http.StatusPreconditionFailed, msgChanged, version}
	}
	return nil
}

// written is the version the write left at name, below the held root.
func (c *writeCondition) written(ledger *rawWriteLedger, root *os.Root, name, contentHash string) string {
	info, err := root.Stat(name)
	if err != nil {
		return ""
	}
	return ledger.version(info.Size(), info.ModTime(), contentHash)
}

// writeFileErr answers a refused write or move with the file's current version, when it
// has one, in the ETag header and the body.
func writeFileErr(w http.ResponseWriter, r *http.Request, err error) {
	var refused *versionErr
	if !errors.As(err, &refused) {
		writeRunErr(w, r, err)
		return
	}
	body := errorBody(refused.msg)
	if refused.etag != "" {
		w.Header().Set("ETag", refused.etag)
		body["etag"] = refused.etag
	}
	writeJSON(w, refused.status, body)
}
