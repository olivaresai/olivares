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

// A mask that cannot be proven is said, never assumed. A file of a tool whose mask failed or
// could not be proven may still hold a value a session was handed: it is listed in the data
// directory (unprovenDir, read by UnprovenToolFiles), and a backup names it with its session and
// why, and carries it masked of every value the store holds and every value a run keeps sealed.
// A listed file never makes a backup refuse. The run keeps its values sealed while a file of it
// is listed (tool_files_kept.go), so a later mask proves it and its entry goes: when the session
// that held it ends (finishPendingRuns), or at the next start. An entry also ends when its file
// does, and an entry of a run given up (GiveUpRunMask) stays for good while its file is there.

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
	// GivenUp marks an entry whose run's mask was given up (GiveUpRunMask): no later mask ends
	// it or lists the file under another run; it ends with its file.
	GivenUp bool `json:"given_up,omitempty"`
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
		entry := filepath.Join(dir, unprovenEntryName(u.path))
		if givenUpEntry(entry) {
			// Listed for good already, under the run that was given up.
			continue
		}
		raw, err := json.Marshal(UnprovenToolFile{Path: u.path, Run: run, Reason: firstTextLine(u.reason.Error()), At: now.UTC()})
		if err == nil {
			err = writeFileAtomic(entry, raw)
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

// givenUpEntry reports whether the entry at path lists its file for good (GivenUp).
func givenUpEntry(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var u UnprovenToolFile
	return json.Unmarshal(raw, &u) == nil && u.GivenUp
}

// markGivenUp lists for good the entries of run whose path is one of paths (GivenUp).
func markGivenUp(dataDir, run string, paths []string) error {
	var errs []error
	for _, path := range paths {
		entry := filepath.Join(dataDir, unprovenDir, unprovenEntryName(path))
		raw, err := os.ReadFile(entry)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var u UnprovenToolFile
		if err := json.Unmarshal(raw, &u); err != nil || u.Run != run || u.Path != path || u.GivenUp {
			continue
		}
		u.GivenUp = true
		if raw, err = json.Marshal(u); err == nil {
			err = writeFileAtomic(entry, raw)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// clearUnprovenRun ends the entries an earlier attempt listed for run, once its mask completed.
func clearUnprovenRun(dataDir, run string) error { return clearUnprovenEntries(dataDir, run, nil) }

// clearUnprovenEntries ends the entries listed for run, once its mask completed: every one, or
// with only, those of only's paths and the paths in them; never one listed for good (GivenUp).
func clearUnprovenEntries(dataDir, run string, only []string) error {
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
		if json.Unmarshal(raw, &u) == nil && u.Run == run && !u.GivenUp && (only == nil || slices.ContainsFunc(only, func(p string) bool { return u.Path == p || liesIn(u.Path, p) })) {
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
