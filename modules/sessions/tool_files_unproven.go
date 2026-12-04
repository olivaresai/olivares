// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A mask that cannot be proven refuses rather than ships. A file of a tool whose mask failed or
// could not be proven may still hold a value a session was handed: it is listed in the data
// directory (unprovenDir), and a backup refuses while it is there (UnprovenToolFiles), naming
// it and the step. Nothing can prove it masked later, since the values are gone with the
// session, so an entry ends when its file does: moved out of the data directory or deleted.

// unprovenDir holds the list, one entry per file, under the engine's data directory. A backup
// carries none of it.
const unprovenDir = "mask-unproven"

// UnprovenToolFile is one listed file: where it is, the session that handed the values, why its
// mask is unproven (a table, a column or a check, never a value) and since when.
type UnprovenToolFile struct {
	Path   string    `json:"path"`
	Run    string    `json:"run"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// noteUnprovenMasks lists every unproven file err names, for the session run, under dataDir.
// It returns how many it could not list.
func noteUnprovenMasks(dataDir, run string, err error, now time.Time) (int, error) {
	unproven := unprovenMasks(err)
	if len(unproven) == 0 {
		return 0, nil
	}
	if !filepath.IsAbs(dataDir) {
		return len(unproven), errors.New("no engine data directory to list them in")
	}
	dir := filepath.Join(dataDir, unprovenDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return len(unproven), err
	}
	failed := 0
	var errs []error
	for _, u := range unproven {
		raw, err := json.Marshal(UnprovenToolFile{Path: u.path, Run: run, Reason: firstTextLine(u.reason.Error()), At: now.UTC()})
		if err == nil {
			err = writeFileAtomic(filepath.Join(dir, unprovenEntryName(u.path)), raw)
		}
		if err != nil {
			failed++
			errs = append(errs, err)
		}
	}
	return failed, errors.Join(errs...)
}

// UnprovenToolFiles is every listed file of dataDir that is still there, by path. An entry whose
// file is gone ends.
func UnprovenToolFiles(dataDir string) ([]UnprovenToolFile, error) {
	dir := filepath.Join(dataDir, unprovenDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []UnprovenToolFile
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var u UnprovenToolFile
		if err := json.Unmarshal(raw, &u); err != nil || !filepath.IsAbs(u.Path) {
			return nil, fmt.Errorf("%s: an entry of the unproven masks cannot be read; it was kept", filepath.Join(dir, e.Name()))
		}
		if _, err := os.Lstat(u.Path); errors.Is(err, fs.ErrNotExist) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
			continue
		}
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b UnprovenToolFile) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// clearUnprovenRun ends the entries an earlier attempt listed for run, once its mask completed.
func clearUnprovenRun(dataDir, run string) error {
	if !filepath.IsAbs(dataDir) {
		return nil
	}
	dir := filepath.Join(dataDir, unprovenDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var u UnprovenToolFile
		if json.Unmarshal(raw, &u) == nil && u.Run == run {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// unprovenEntryName names a path's entry, one per path.
func unprovenEntryName(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:16]) + ".json"
}

// writeFileAtomic writes raw to path (0600) through a temporary file beside it.
func writeFileAtomic(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".entry-*")
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return nil
}

// firstTextLine is the first line of s.
func firstTextLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// engineDataDir is the engine's data directory, as the composition names it.
func (m *Module) engineDataDir() string {
	for _, dir := range []string{m.rt.credentialDataDir, m.rt.hookDataDir, m.rt.GitReadDataDir} {
		if filepath.IsAbs(dir) {
			return filepath.Clean(dir)
		}
	}
	return ""
}
