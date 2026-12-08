// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// A helper is one program an install places under the tools root beside the tools, for
// tools that run it: ripgrep for OpenCode's glob and grep, Node.js for the ACP Registry's
// npm agents. It is no tool of its own (the tools list does not report its folder), and
// it is placed only from one pinned release archive per platform, checked against the
// archive's and the program's own sha256.

// helperPin is one release archive of a helper, bound by the archive's and its program's
// sha256 (the publisher's own checksum file states the archive's).
type helperPin struct {
	Version, Platform, URL, SHA256, Member, ProgramSHA256 string
	Size, ProgramSize                                     int64
}

// helper names a helper: its folder under the tools root (hidden, so the tools list
// skips it), the file name its program is placed as, what it is for (said in the
// install's progress), the origins its archive is fetched from (the first one is the
// pinned URL's, the others redirect targets), and its pins by GOARCH.
type helper struct {
	Name, Folder, Program, For string
	Origins                    []string
	Pins                       func() map[string]helperPin
}

// dir is the folder of the helper's pinned release for arch under root; "" when the
// helper is not pinned for arch.
func (h helper) dir(root, arch string) string {
	pin, ok := h.Pins()[arch]
	if !ok || root == "" {
		return ""
	}
	return filepath.Join(root, h.Folder, pin.Version+"-"+pin.Platform)
}

// ensure places the pinned helper for arch under destRoot, unless it is already there:
// the archive is fetched and checked against its pin, only the pinned member is
// extracted, checked against its own pin, and the folder is renamed into place. A
// version folder whose program is not the pinned one, or is missing, is damaged
// (its sha256 no longer the pin's): the verified copy replaces it, and the damaged folder is moved aside and
// removed, so installing the tool again repairs it.
func (h helper) ensure(ctx context.Context, fetch fetcher, destRoot, arch string, progress io.Writer) error {
	pin, ok := h.Pins()[arch]
	if !ok {
		fmt.Fprintf(progress, "no pinned %s for %s: %s need %s on the engine's PATH\n", h.Name, arch, h.For, h.Program)
		return nil
	}
	root, err := openRoot(destRoot, true)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	release, err := lockRoot(root, destRoot)
	if err != nil {
		return err
	}
	defer release()
	rel := filepath.Join(h.Folder, pin.Version+"-"+pin.Platform)
	if sum, _, err := fileSHA256Root(root, filepath.Join(rel, h.Program)); err == nil && sum == pin.ProgramSHA256 {
		fmt.Fprintf(progress, "%s %s for %s: already in place\n", h.Name, pin.Version, h.For)
		return nil
	}
	damaged := false
	if _, err := root.Lstat(rel); err == nil {
		damaged = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return refuse(KindDestinationUnsafe, "inspect %s: %v", filepath.Join(destRoot, rel), err)
	}
	if err := ensureDir(root, h.Folder, releaseDirMode); err != nil {
		return err
	}
	staging := filepath.Join(h.Folder, stagingPrefix+pin.Version+"-"+pin.Platform+"."+randHex(8))
	if err := root.Mkdir(staging, stagingDirMode); err != nil {
		return refuse(KindDestinationNotWritable, "create %s staging: %v", h.Name, err)
	}
	placed := false
	defer func() {
		if !placed {
			_ = root.RemoveAll(staging)
		}
	}()
	fmt.Fprintf(progress, "downloading %s %s for %s from %s\n", h.Name, pin.Version, h.For, pin.URL)
	fetched := filepath.Join(staging, fetchedObjectName)
	f, err := root.OpenFile(fetched, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return refuse(KindDestinationNotWritable, "create %s archive: %v", h.Name, err)
	}
	redirects := RedirectPolicyV2{}
	if len(h.Origins) > 1 {
		redirects = RedirectPolicyV2{MaxHops: 3, AllowedOrigins: h.Origins[1:]}
	}
	_, err = fetch.confine(redirects, h.Origins).exactSizeHash(ctx, pin.URL, pin.SHA256, pin.Size, pin.Size, f)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = refuse(KindDestinationNotWritable, "close %s archive: %v", h.Name, cerr)
	}
	if err != nil {
		return err
	}
	if sum, size, err := fileSHA256Root(root, fetched); err != nil || sum != pin.SHA256 || size != pin.Size {
		return refuse(KindDigestMismatch, "%s archive does not match its pinned sha256", h.Name)
	}
	if err := h.extract(root, fetched, filepath.Join(staging, h.Program), pin); err != nil {
		return err
	}
	if err := root.Remove(fetched); err != nil {
		return refuse(KindDestinationNotWritable, "remove %s archive: %v", h.Name, err)
	}
	if err := root.Chmod(staging, releaseDirMode); err != nil {
		return refuse(KindDestinationNotWritable, "set %s folder mode: %v", h.Name, err)
	}
	aside := ""
	if damaged {
		aside = filepath.Join(h.Folder, damagedPrefix+pin.Version+"-"+pin.Platform+"."+randHex(8))
		if err := root.Rename(rel, aside); err != nil {
			return refuse(KindDestinationNotWritable, "move the damaged %s at %s aside: %v", h.Name, filepath.Join(destRoot, rel), err)
		}
	}
	if err := root.Rename(staging, rel); err != nil {
		if aside != "" {
			_ = root.Rename(aside, rel) // the damaged folder back where it was, reported as damaged again
		}
		return refuse(KindDestinationNotWritable, "place %s at %s: %v", h.Name, filepath.Join(destRoot, rel), err)
	}
	placed = true
	if aside != "" {
		if err := root.RemoveAll(aside); err != nil {
			return refuse(KindDestinationNotWritable, "remove the damaged %s moved to %s: %v", h.Name, filepath.Join(destRoot, aside), err)
		}
		fmt.Fprintf(progress, "replaced a damaged %s at %s\n", h.Name, filepath.Join(destRoot, rel))
	}
	if err := syncDir(root, h.Folder); err != nil {
		return err
	}
	fmt.Fprintf(progress, "placed %s %s at %s\n", h.Name, pin.Version, filepath.Join(destRoot, rel, h.Program))
	return nil
}

// extract writes the archive's pinned member, and nothing else, to dst (mode 0755) and
// checks it against its pin.
func (h helper) extract(root *os.Root, archive, dst string, pin helperPin) error {
	in, err := root.Open(archive)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return refuse(KindManifestInvalid, "%s archive is not gzip: %v", h.Name, err)
	}
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return refuse(KindManifestInvalid, "%s archive has no %s", h.Name, pin.Member)
		}
		if err != nil {
			return refuse(KindManifestInvalid, "read %s archive: %v", h.Name, err)
		}
		if hdr.Name != pin.Member {
			continue
		}
		if hdr.Typeflag != tar.TypeReg || hdr.Size != pin.ProgramSize {
			return refuse(KindManifestInvalid, "%s archive's %s is not the pinned regular file", h.Name, pin.Member)
		}
		out, err := root.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
		if err != nil {
			return refuse(KindDestinationNotWritable, "create %s: %v", h.Name, err)
		}
		sum := sha256.New()
		_, err = io.Copy(io.MultiWriter(out, sum), io.LimitReader(tr, pin.ProgramSize))
		if serr := out.Sync(); err == nil {
			err = serr
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return refuse(KindDestinationNotWritable, "write %s: %v", h.Name, err)
		}
		if hex.EncodeToString(sum.Sum(nil)) != pin.ProgramSHA256 {
			return refuse(KindDigestMismatch, "%s program does not match its pinned sha256", h.Name)
		}
		return root.Chmod(dst, 0o755)
	}
}
