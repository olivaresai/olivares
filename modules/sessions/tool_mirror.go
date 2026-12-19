// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	// EnvToolMirrorDir points at a local directory containing tools-index.v1.json
	// and pinned AI tool archives staged by an Olivares AI Air-Gap Kit.
	EnvToolMirrorDir = "OLIVARES_TOOL_MIRROR_DIR"

	// ToolsIndexFilename is the pinned index file inside the local tool mirror directory.
	ToolsIndexFilename = "tools-index.v1.json"

	// ToolsIndexSchema is the required schema identifier for tools-index.v1.json.
	ToolsIndexSchema = "olivares.airgap.tools-index.v1"

	// DefaultAirgapToolsRelDir is the default mirror directory under dataDir when air-gap mode is active.
	DefaultAirgapToolsRelDir = "airgap/tools"

	envToolMirrorAirgap         = "OLIVARES_AIRGAP"
	maxToolsIndexBytes          = 4 << 20
	maxMirrorExtractedFileBytes = 256 << 20
	maxMirrorExtractedTotal     = 512 << 20
)

var (
	// ErrToolMirrorNotFound is returned when the requested tool/version/platform is not in tools-index.v1.json.
	ErrToolMirrorNotFound = errors.New("tool not found in local mirror index")

	// ErrToolMirrorChecksumMismatch is returned when a local tool archive fails SHA-256 verification.
	ErrToolMirrorChecksumMismatch = errors.New("local tool mirror archive checksum mismatch")

	// ErrToolMirrorAirgapBlocked is returned when air-gap mode blocks online vendor downloads without a valid mirror.
	ErrToolMirrorAirgapBlocked = errors.New("vendor tool download blocked in air-gap mode")

	// ErrToolMirrorUnsafePath is returned when an index or archive entry attempts path traversal or uses unsafe file types.
	ErrToolMirrorUnsafePath = errors.New("unsafe path or entry in local tool mirror")
)

// ToolsIndex is the schema for tools-index.v1.json inside an air-gap tool mirror.
type ToolsIndex struct {
	Schema        string            `json:"schema"`
	SchemaVersion int               `json:"schema_version"`
	GeneratedAt   string            `json:"generated_at,omitempty"`
	Tools         []ToolMirrorEntry `json:"tools"`
}

// ToolMirrorEntry describes one pinned official AI tool archive in tools-index.v1.json.
type ToolMirrorEntry struct {
	ToolID        string `json:"tool_id"`
	Version       string `json:"version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Path          string `json:"path"`
	SHA256        string `json:"sha256"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	BinaryRelPath string `json:"binary_relpath"`
	LicenseSPDX   string `json:"license_spdx,omitempty"`
}

// LocalToolMirror resolves, verifies, and extracts pinned AI tool archives from a local directory.
type LocalToolMirror struct {
	root  string
	index ToolsIndex
}

// ToolMirrorInstallRequest configures local mirror resolution for an AI tool install.
type ToolMirrorInstallRequest struct {
	ToolID     string
	Version    string
	TargetOS   string
	TargetArch string
	DataDir    string
	DestDir    string
	Getenv     func(string) string
}

// ToolMirrorInstallResult reports whether a tool was resolved and installed from the local mirror.
type ToolMirrorInstallResult struct {
	InstalledFromMirror bool
	MirrorDir           string
	Entry               ToolMirrorEntry
	BinaryPath          string
}

func isMirrorTruthyEnv(v string) bool {
	raw := strings.TrimSpace(v)
	if raw == "" {
		return false
	}
	on, err := strconv.ParseBool(raw)
	return err == nil && on
}

// ResolveToolMirrorDir returns the active local tool mirror directory and whether air-gap mode is enabled.
// When OLIVARES_TOOL_MIRROR_DIR is explicitly set, it is always returned.
// When OLIVARES_AIRGAP=1 and OLIVARES_TOOL_MIRROR_DIR is unset, it defaults to <dataDir>/airgap/tools.
func ResolveToolMirrorDir(dataDir string, getenv func(string) string) (dir string, airgap bool) {
	if getenv == nil {
		getenv = os.Getenv
	}
	airgap = isMirrorTruthyEnv(getenv(envToolMirrorAirgap))
	if explicit := strings.TrimSpace(getenv(EnvToolMirrorDir)); explicit != "" {
		return filepath.Clean(explicit), airgap
	}
	if airgap && strings.TrimSpace(dataDir) != "" {
		return filepath.Join(filepath.Clean(dataDir), filepath.FromSlash(DefaultAirgapToolsRelDir)), true
	}
	return "", airgap
}

// LoadLocalToolMirror loads and strictly validates tools-index.v1.json from mirrorDir.
func LoadLocalToolMirror(mirrorDir string) (*LocalToolMirror, error) {
	if strings.TrimSpace(mirrorDir) == "" {
		return nil, fmt.Errorf("%w: empty mirror directory", ErrToolMirrorNotFound)
	}
	absRoot, err := filepath.Abs(mirrorDir)
	if err != nil {
		return nil, fmt.Errorf("resolve tool mirror directory: %w", err)
	}
	indexPath := filepath.Join(absRoot, ToolsIndexFilename)
	data, err := readRegularMirrorFile(indexPath, maxToolsIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", indexPath, err)
	}
	var idx ToolsIndex
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&idx); err != nil {
		return nil, fmt.Errorf("parse %s: %w", indexPath, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("parse %s: unexpected trailing data", indexPath)
	}
	if idx.Schema != ToolsIndexSchema || idx.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported tool mirror index schema %q version %d", idx.Schema, idx.SchemaVersion)
	}
	for i, entry := range idx.Tools {
		if err := validateMirrorEntry(entry); err != nil {
			return nil, fmt.Errorf("tool mirror index entry %d: %w", i, err)
		}
	}
	return &LocalToolMirror{root: absRoot, index: idx}, nil
}

// Root returns the absolute path of the mirror directory.
func (m *LocalToolMirror) Root() string {
	if m == nil {
		return ""
	}
	return m.root
}

// Entries returns a copy of the entries declared in tools-index.v1.json.
func (m *LocalToolMirror) Entries() []ToolMirrorEntry {
	if m == nil {
		return nil
	}
	out := make([]ToolMirrorEntry, len(m.index.Tools))
	copy(out, m.index.Tools)
	return out
}

// Lookup finds a matching pinned tool entry for toolID, optional version, and platform.
func (m *LocalToolMirror) Lookup(toolID, version, targetOS, targetArch string) (ToolMirrorEntry, error) {
	if m == nil {
		return ToolMirrorEntry{}, fmt.Errorf("%w: mirror is not loaded", ErrToolMirrorNotFound)
	}
	wantTool := normalizeMirrorToolID(toolID)
	wantVersion := strings.TrimSpace(version)
	if strings.TrimSpace(targetOS) == "" {
		targetOS = runtime.GOOS
	}
	if strings.TrimSpace(targetArch) == "" {
		targetArch = runtime.GOARCH
	}

	var matched *ToolMirrorEntry
	for i := range m.index.Tools {
		e := m.index.Tools[i]
		if normalizeMirrorToolID(e.ToolID) != wantTool {
			continue
		}
		if e.OS != targetOS || e.Arch != targetArch {
			continue
		}
		if wantVersion != "" && e.Version != wantVersion {
			continue
		}
		if matched == nil || compareMirrorVersions(e.Version, matched.Version) > 0 {
			cand := e
			matched = &cand
		}
	}
	if matched == nil {
		if wantVersion != "" {
			return ToolMirrorEntry{}, fmt.Errorf("%w: %s version %s for %s/%s is not present in %s",
				ErrToolMirrorNotFound, wantTool, wantVersion, targetOS, targetArch, m.root)
		}
		return ToolMirrorEntry{}, fmt.Errorf("%w: %s for %s/%s is not present in %s",
			ErrToolMirrorNotFound, wantTool, targetOS, targetArch, m.root)
	}
	return *matched, nil
}

// VerifyArchive checks that entry.Path stays inside the mirror root, is a regular file,
// and matches entry.SHA256 (and entry.SizeBytes when declared).
func (m *LocalToolMirror) VerifyArchive(entry ToolMirrorEntry) (string, error) {
	if err := validateMirrorEntry(entry); err != nil {
		return "", err
	}
	archivePath, err := resolveMirrorSafePath(m.root, entry.Path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(archivePath)
	if err != nil {
		return "", fmt.Errorf("stat tool mirror archive %s: %w", archivePath, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: archive %s is not a regular file", ErrToolMirrorUnsafePath, archivePath)
	}
	if entry.SizeBytes > 0 && info.Size() != entry.SizeBytes {
		return "", fmt.Errorf("%w: %s size is %d bytes, want %d", ErrToolMirrorChecksumMismatch, entry.Path, info.Size(), entry.SizeBytes)
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return "", fmt.Errorf("open tool mirror archive %s: %w", archivePath, err)
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash tool mirror archive %s: %w", archivePath, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != entry.SHA256 {
		return "", fmt.Errorf("%w: %s has sha256 %s, want %s", ErrToolMirrorChecksumMismatch, entry.Path, got, entry.SHA256)
	}
	return archivePath, nil
}

// InstallFromMirror verifies the archive's SHA-256 and atomically extracts it into destDir,
// returning the absolute path to the verified binary declared by entry.BinaryRelPath.
func (m *LocalToolMirror) InstallFromMirror(entry ToolMirrorEntry, destDir string) (string, error) {
	if strings.TrimSpace(destDir) == "" {
		return "", errors.New("tool mirror destination directory is required")
	}
	archivePath, err := m.VerifyArchive(entry)
	if err != nil {
		return "", err
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return "", fmt.Errorf("resolve destination directory: %w", err)
	}
	parentDir := filepath.Dir(absDest)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return "", fmt.Errorf("create destination parent directory: %w", err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".tool-mirror-stage-*")
	if err != nil {
		return "", fmt.Errorf("create staging directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := extractVerifiedTarGz(archivePath, stageDir); err != nil {
		return "", err
	}

	stagedBinary := filepath.Join(stageDir, filepath.FromSlash(entry.BinaryRelPath))
	binInfo, err := os.Lstat(stagedBinary)
	if err != nil {
		return "", fmt.Errorf("expected binary %q missing from archive %s: %w", entry.BinaryRelPath, entry.Path, err)
	}
	if !binInfo.Mode().IsRegular() {
		return "", fmt.Errorf("%w: expected binary %q is not a regular file", ErrToolMirrorUnsafePath, entry.BinaryRelPath)
	}
	if binInfo.Mode().Perm()&0o111 == 0 {
		if err := os.Chmod(stagedBinary, binInfo.Mode().Perm()|0o755); err != nil {
			return "", fmt.Errorf("set executable mode on %s: %w", entry.BinaryRelPath, err)
		}
	}

	if err := os.RemoveAll(absDest); err != nil {
		return "", fmt.Errorf("prepare destination directory %s: %w", absDest, err)
	}
	if err := os.Rename(stageDir, absDest); err != nil {
		return "", fmt.Errorf("promote staged tool directory to %s: %w", absDest, err)
	}
	cleanup = false

	return filepath.Join(absDest, filepath.FromSlash(entry.BinaryRelPath)), nil
}

// ResolveOrInstallFromMirror resolves a tool installation from the local mirror when
// OLIVARES_TOOL_MIRROR_DIR or OLIVARES_AIRGAP=1 is active, guaranteeing zero vendor CDN egress.
// When neither is active, it returns InstalledFromMirror=false with nil error so online installs proceed.
func ResolveOrInstallFromMirror(req ToolMirrorInstallRequest) (ToolMirrorInstallResult, error) {
	mirrorDir, airgap := ResolveToolMirrorDir(req.DataDir, req.Getenv)
	if mirrorDir == "" {
		if airgap {
			return ToolMirrorInstallResult{}, fmt.Errorf("%w: set %s or stage an air-gap kit under %s",
				ErrToolMirrorAirgapBlocked, EnvToolMirrorDir, DefaultAirgapToolsRelDir)
		}
		return ToolMirrorInstallResult{InstalledFromMirror: false}, nil
	}

	mirror, err := LoadLocalToolMirror(mirrorDir)
	if err != nil {
		if airgap {
			return ToolMirrorInstallResult{}, fmt.Errorf("%w: %w", ErrToolMirrorAirgapBlocked, err)
		}
		return ToolMirrorInstallResult{}, err
	}

	entry, err := mirror.Lookup(req.ToolID, req.Version, req.TargetOS, req.TargetArch)
	if err != nil {
		if airgap {
			return ToolMirrorInstallResult{}, fmt.Errorf("%w: %w", ErrToolMirrorAirgapBlocked, err)
		}
		return ToolMirrorInstallResult{}, err
	}

	binPath, err := mirror.InstallFromMirror(entry, req.DestDir)
	if err != nil {
		return ToolMirrorInstallResult{}, err
	}
	return ToolMirrorInstallResult{
		InstalledFromMirror: true,
		MirrorDir:           mirror.Root(),
		Entry:               entry,
		BinaryPath:          binPath,
	}, nil
}

func normalizeMirrorToolID(raw string) string {
	id := strings.ToLower(strings.TrimSpace(raw))
	if id == "gemini" {
		return "gemini-cli"
	}
	return id
}

func validateMirrorEntry(e ToolMirrorEntry) error {
	if strings.TrimSpace(e.ToolID) == "" || strings.TrimSpace(e.Version) == "" {
		return errors.New("tool_id and version are required")
	}
	if strings.TrimSpace(e.OS) == "" || strings.TrimSpace(e.Arch) == "" {
		return errors.New("os and arch are required")
	}
	if !isMirrorLowerSHA256(e.SHA256) {
		return fmt.Errorf("invalid sha256 %q for %s", e.SHA256, e.ToolID)
	}
	if err := validateSafeMirrorRelPath(e.Path); err != nil {
		return fmt.Errorf("path: %w", err)
	}
	if err := validateSafeMirrorRelPath(e.BinaryRelPath); err != nil {
		return fmt.Errorf("binary_relpath: %w", err)
	}
	return nil
}

func validateSafeMirrorRelPath(rel string) error {
	if strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, '\x00') || strings.ContainsRune(rel, '\\') {
		return fmt.Errorf("%w: invalid relative path %q", ErrToolMirrorUnsafePath, rel)
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: absolute path not allowed: %q", ErrToolMirrorUnsafePath, rel)
	}
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: path traversal in %q", ErrToolMirrorUnsafePath, rel)
	}
	return nil
}

func resolveMirrorSafePath(root, rel string) (string, error) {
	if err := validateSafeMirrorRelPath(rel); err != nil {
		return "", err
	}
	joined := filepath.Join(root, filepath.FromSlash(rel))
	relCheck, err := filepath.Rel(root, joined)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q escapes mirror root", ErrToolMirrorUnsafePath, rel)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve mirror root: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", err
	}
	relResolved, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil || relResolved == ".." || strings.HasPrefix(relResolved, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: symlink escapes mirror root for %q", ErrToolMirrorUnsafePath, rel)
	}
	return joined, nil
}

func readRegularMirrorFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrToolMirrorUnsafePath, path)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	return data, nil
}

func extractVerifiedTarGz(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive %s: %w", archivePath, err)
	}
	defer func() { _ = f.Close() }()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream %s: %w", archivePath, err)
	}
	defer func() { _ = gzr.Close() }()

	tr := tar.NewReader(gzr)
	var totalWritten int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry from %s: %w", archivePath, err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || name == "." {
			continue
		}
		if err := validateSafeMirrorRelPath(name); err != nil {
			return fmt.Errorf("tar entry %q: %w", hdr.Name, err)
		}
		target := filepath.Join(destDir, filepath.FromSlash(name))
		rel, err := filepath.Rel(destDir, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%w: tar entry %q escapes destination", ErrToolMirrorUnsafePath, hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", name, err)
			}
		case tar.TypeReg:
			if hdr.Size < 0 || hdr.Size > maxMirrorExtractedFileBytes {
				return fmt.Errorf("%w: tar entry %q size %d exceeds limit", ErrToolMirrorUnsafePath, hdr.Name, hdr.Size)
			}
			totalWritten += hdr.Size
			if totalWritten > maxMirrorExtractedTotal {
				return fmt.Errorf("%w: archive extracted size exceeds limit", ErrToolMirrorUnsafePath)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("mkdir parent for %s: %w", name, err)
			}
			mode := fs.FileMode(hdr.Mode) & 0o755
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return fmt.Errorf("create %s: %w", name, err)
			}
			n, copyErr := io.Copy(out, io.LimitReader(tr, maxMirrorExtractedFileBytes+1))
			closeErr := out.Close()
			if copyErr != nil {
				return fmt.Errorf("extract %s: %w", name, copyErr)
			}
			if closeErr != nil {
				return fmt.Errorf("close %s: %w", name, closeErr)
			}
			if n != hdr.Size {
				return fmt.Errorf("extract %s: short write (%d of %d bytes)", name, n, hdr.Size)
			}
		default:
			return fmt.Errorf("%w: unsupported tar entry type %d for %q", ErrToolMirrorUnsafePath, hdr.Typeflag, hdr.Name)
		}
	}
	return nil
}

func isMirrorLowerSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// compareMirrorVersions compares semantic versions numerically (major.minor.patch,
// optional leading 'v', prerelease sorts before final release) so "1.10.0" > "1.9.0".
// Falls back to lexicographic comparison only if either version is non-semver.
func compareMirrorVersions(a, b string) int {
	pa, preA, okA := parseMirrorSemver(a)
	pb, preB, okB := parseMirrorSemver(b)
	if !okA || !okB {
		return strings.Compare(a, b)
	}
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	switch {
	case preA == "" && preB == "":
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	default:
		return strings.Compare(preA, preB)
	}
}

func parseMirrorSemver(raw string) (core [3]int, prerelease string, ok bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	s, _, _ = strings.Cut(s, "+")
	s, prerelease, _ = strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return core, "", false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return core, "", false
		}
		core[i] = n
	}
	return core, prerelease, true
}
