// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// DefaultMaxEntryBytes bounds any single file extracted from a kit archive.
	DefaultMaxEntryBytes int64 = 4 << 30 // 4 GiB
	// DefaultMaxTotalBytes bounds total extracted bytes across an entire kit archive.
	DefaultMaxTotalBytes int64 = 32 << 30 // 32 GiB
	// DefaultMaxEntries bounds total regular file entries in a kit archive.
	DefaultMaxEntries = 65536
	// maxTarTrailingZeroBytes bounds zero-byte block padding permitted after
	// tar.Reader stops at the end-of-archive marker (Go's tar.Writer writes two
	// 512-byte zero blocks and GNU tar pads up to its blocking factor).
	maxTarTrailingZeroBytes int64 = 1 << 20
)

// ArchiveOptions configures extraction bounds when opening a kit archive.
type ArchiveOptions struct {
	MaxEntryBytes int64
	MaxTotalBytes int64
	MaxEntries    int
}

func (o ArchiveOptions) withDefaults() ArchiveOptions {
	if o.MaxEntryBytes <= 0 {
		o.MaxEntryBytes = DefaultMaxEntryBytes
	}
	if o.MaxTotalBytes <= 0 {
		o.MaxTotalBytes = DefaultMaxTotalBytes
	}
	if o.MaxEntries <= 0 {
		o.MaxEntries = DefaultMaxEntries
	}
	return o
}

// ZstdDecompressor wraps a compressed .zst stream and returns a ReadCloser yielding
// the decompressed tar stream. Registered by cmd/olivares so core/airgap stays free
// of external compression dependencies.
type ZstdDecompressor func(r io.Reader) (io.ReadCloser, error)

var (
	zstdMu         sync.RWMutex
	zstdDecompress ZstdDecompressor
)

// RegisterZstdDecompressor installs the zstd stream decompressor used for .tar.zst kits.
func RegisterZstdDecompressor(fn ZstdDecompressor) {
	zstdMu.Lock()
	defer zstdMu.Unlock()
	zstdDecompress = fn
}

func getZstdDecompressor() ZstdDecompressor {
	zstdMu.RLock()
	defer zstdMu.RUnlock()
	return zstdDecompress
}

// SafeTarName validates a tar member path and returns its cleaned relative POSIX path.
// It rejects backslashes, NUL/control bytes, absolute paths, and parent-directory escapes.
func SafeTarName(name string) (string, error) {
	trimmed := strings.TrimPrefix(name, "./")
	if trimmed == "" || trimmed == "." {
		return "", nil
	}
	return SafeRelPath(trimmed)
}

// OpenKit resolves a kit path (directory, .tar.zst, .tar.gz, or .tar) into a readable
// kit root directory containing airgap-manifest.v1.json. For archive files, it extracts
// safely into a temporary directory and returns a cleanup function that removes it.
// Symlinks, hardlinks, device nodes, traversal paths, and size bombs are refused.
func OpenKit(pathArg string, opts ArchiveOptions) (dir string, cleanup func(), err error) {
	opts = opts.withDefaults()
	fi, err := os.Lstat(pathArg)
	if err != nil {
		return "", nil, fmt.Errorf("airgap: open kit %q: %w", pathArg, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", nil, fmt.Errorf("%w: kit path %q must not be a symlink", ErrUnsafePath, pathArg)
	}
	if fi.IsDir() {
		root, err := resolveKitRoot(pathArg)
		if err != nil {
			return "", nil, err
		}
		return root, nil, nil
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%w: kit path %q is not a regular file or directory", ErrUnsafePath, pathArg)
	}

	f, err := os.Open(pathArg)
	if err != nil {
		return "", nil, fmt.Errorf("airgap: open kit %q: %w", pathArg, err)
	}
	defer func() { _ = f.Close() }()

	tarStream, verifyEOF, closeStream, err := openKitTarStream(f)
	if err != nil {
		return "", nil, fmt.Errorf("airgap: open kit archive %q: %w", pathArg, err)
	}
	defer closeStream()

	tmp, err := os.MkdirTemp("", "olivares-airgap-kit-*")
	if err != nil {
		return "", nil, fmt.Errorf("airgap: create temp dir: %w", err)
	}
	if err := extractTarSafe(tarStream, tmp, opts); err != nil {
		_ = os.RemoveAll(tmp)
		return "", nil, err
	}
	if err := verifyEOF(); err != nil {
		_ = os.RemoveAll(tmp)
		return "", nil, err
	}
	root, err := resolveKitRoot(tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return "", nil, err
	}
	return root, func() { _ = os.RemoveAll(tmp) }, nil
}

// openKitTarStream detects gzip, zstd, or uncompressed tar magic bytes.
// verifyEOF must be called after tar.Reader returns io.EOF so compressed stream
// trailers (such as gzip CRC32/ISIZE) are verified and any non-zero data or
// concatenated members after the end-of-archive marker are rejected.
func openKitTarStream(r io.Reader) (io.Reader, func() error, func(), error) {
	br := bufio.NewReaderSize(r, 64<<10)
	magic, err := br.Peek(4)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, nil, nil, err
	}
	// gzip magic: 1f 8b
	if len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("gzip reader: %w", err)
		}
		verifyEOF := func() error {
			if err := drainTrailingTarZeros(gz); err != nil {
				return fmt.Errorf("airgap: verify gzip stream trailer: %w", err)
			}
			if err := gz.Close(); err != nil {
				return fmt.Errorf("airgap: close gzip stream: %w", err)
			}
			if _, err := br.ReadByte(); err == nil {
				return fmt.Errorf("%w: unexpected trailing data after gzip archive", ErrUnsafePath)
			} else if !errors.Is(err, io.EOF) {
				return fmt.Errorf("airgap: read after gzip archive: %w", err)
			}
			return nil
		}
		return gz, verifyEOF, func() { _ = gz.Close() }, nil
	}
	// zstd magic: 28 b5 2f fd
	if len(magic) >= 4 && magic[0] == 0x28 && magic[1] == 0xb5 && magic[2] == 0x2f && magic[3] == 0xfd {
		dec := getZstdDecompressor()
		if dec == nil {
			return nil, nil, nil, errors.New("zstd archive support is not registered in this build; use .tar.gz or register a zstd decompressor")
		}
		zr, err := dec(br)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("zstd reader: %w", err)
		}
		verifyEOF := func() error {
			if err := drainTrailingTarZeros(zr); err != nil {
				return fmt.Errorf("airgap: verify zstd stream trailer: %w", err)
			}
			if err := zr.Close(); err != nil {
				return fmt.Errorf("airgap: close zstd stream: %w", err)
			}
			return nil
		}
		return zr, verifyEOF, func() { _ = zr.Close() }, nil
	}
	// plain tar ("ustar" at offset 257)
	hdr, _ := br.Peek(265)
	if len(hdr) >= 265 && bytes.HasPrefix(hdr[257:], []byte("ustar")) {
		return br, func() error { return drainTrailingTarZeros(br) }, func() {}, nil
	}
	return nil, nil, nil, errors.New("unsupported kit archive format (expected directory, .tar.zst, .tar.gz, or .tar)")
}

func drainTrailingTarZeros(r io.Reader) error {
	var buf [4096]byte
	var total int64
	for {
		n, err := r.Read(buf[:])
		if n > 0 {
			for i := 0; i < n; i++ {
				if buf[i] != 0 {
					return fmt.Errorf("%w: unexpected trailing data after tar end marker", ErrUnsafePath)
				}
			}
			total += int64(n)
			if total > maxTarTrailingZeroBytes {
				return fmt.Errorf("%w: trailing padding after tar end marker exceeds %d bytes", ErrUnsafePath, maxTarTrailingZeroBytes)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func extractTarSafe(r io.Reader, dst string, opts ArchiveOptions) error {
	tr := tar.NewReader(r)
	seen := make(map[string]struct{})
	var totalBytes int64
	var entries int

	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("airgap: read tar archive: %w", err)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			clean, err := SafeTarName(strings.TrimSuffix(h.Name, "/"))
			if err != nil {
				return err
			}
			if clean == "" {
				continue
			}
			target := filepath.Join(dst, filepath.FromSlash(clean))
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			clean, err := SafeTarName(h.Name)
			if err != nil {
				return err
			}
			if clean == "" {
				return fmt.Errorf("%w: empty regular file name in archive", ErrUnsafePath)
			}
			if _, dup := seen[clean]; dup {
				return fmt.Errorf("%w: duplicate archive entry %q", ErrUnsafePath, clean)
			}
			seen[clean] = struct{}{}
			entries++
			if entries > opts.MaxEntries {
				return fmt.Errorf("%w: archive exceeds maximum entry count (%d)", ErrUnsafePath, opts.MaxEntries)
			}
			if h.Size < 0 || h.Size > opts.MaxEntryBytes {
				return fmt.Errorf("%w: archive entry %q size %d exceeds limit %d", ErrUnsafePath, clean, h.Size, opts.MaxEntryBytes)
			}
			if totalBytes+h.Size > opts.MaxTotalBytes {
				return fmt.Errorf("%w: archive total size exceeds limit %d", ErrUnsafePath, opts.MaxTotalBytes)
			}
			target := filepath.Join(dst, filepath.FromSlash(clean))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			// Read at most MaxEntryBytes+1 so a lying header cannot bypass the bound.
			n, copyErr := io.Copy(f, io.LimitReader(tr, opts.MaxEntryBytes+1))
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if n > opts.MaxEntryBytes {
				return fmt.Errorf("%w: archive entry %q exceeded limit %d while reading", ErrUnsafePath, clean, opts.MaxEntryBytes)
			}
			totalBytes += n
			if totalBytes > opts.MaxTotalBytes {
				return fmt.Errorf("%w: archive total extracted size exceeded limit %d", ErrUnsafePath, opts.MaxTotalBytes)
			}
		case tar.TypeXHeader, tar.TypeXGlobalHeader:
			// PAX extended metadata headers are handled internally by archive/tar.
			continue
		default:
			// Reject symlinks, hardlinks, FIFOs, character/block devices, and unknown types.
			return fmt.Errorf("%w: disallowed tar entry type %q for %q", ErrUnsafePath, string(h.Typeflag), h.Name)
		}
	}
	return nil
}

// resolveKitRoot finds the directory containing airgap-manifest.v1.json, supporting
// both flat kit directories and archives with a single top-level wrapper directory
// (e.g., olivares-airgap-1.1.0-ent/airgap-manifest.v1.json).
func resolveKitRoot(dir string) (string, error) {
	if _, err := os.Lstat(filepath.Join(dir, ManifestFilename)); err == nil {
		return dir, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("airgap: read kit directory: %w", err)
	}
	if len(entries) == 1 && entries[0].IsDir() {
		sub := filepath.Join(dir, entries[0].Name())
		if fi, err := os.Lstat(sub); err == nil && fi.Mode()&os.ModeSymlink == 0 {
			if _, err := os.Lstat(filepath.Join(sub, ManifestFilename)); err == nil {
				return sub, nil
			}
		}
	}
	return dir, nil
}
