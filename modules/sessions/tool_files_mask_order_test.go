// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// maskHome is a tool's HOME after a session: Claude Code's transcript and .claude.json, and a
// cache of files, each holding the handed value, changed since the launch; and an old cache file.
type maskHome struct {
	home, transcript, state, old string
	cache                        []string
	since                        time.Time
}

func newMaskHome(t *testing.T, cached int) maskHome {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := maskHome{home: home, since: time.Now().Add(-time.Minute),
		transcript: filepath.Join(home, ".claude", "projects", "p", "s.jsonl"), state: filepath.Join(home, ".claude.json"),
		old: filepath.Join(home, ".cache", "old", "kept.bin")}
	for i := range cached {
		h.cache = append(h.cache, filepath.Join(home, ".cache", "tool", string(rune('a'+i))+".log"))
	}
	for _, path := range append(append([]string{h.transcript, h.state}, h.cache...), h.old) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("token="+maskFixture+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := h.since.Add(-time.Hour)
	if err := os.Chtimes(h.old, long, long); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h maskHome) files(t *testing.T) toolFiles {
	t.Helper()
	tf := toolFilesOf(providerDriverClaude, LaunchSpec{Dir: filepath.Join(h.home, "..", "work"), Env: []EnvVar{{Name: envUserHome, Value: h.home}}}, h.since)
	if len(tf.roots) == 0 || len(tf.xdg) == 0 {
		t.Fatalf("toolFilesOf = %+v, want the tool's own folder and its XDG homes", tf)
	}
	return tf
}

func fileHoldsFixture(t *testing.T, path string) bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(raw, []byte(maskFixture))
}

// A MASK THAT RUNS OUT OF TIME IN THE CACHE LEAVES THE TOOL'S OWN TRANSCRIPT MASKED, AND LISTS WHAT
// IT DID NOT FINISH.
//
// The tool's own folder and files are masked first and its XDG homes after, so a cache that takes
// the mask's time cannot leave the transcript with the value. The deadline passes inside the
// cache: every XDG home it did not finish is unproven, listed for the backup to refuse, as the
// log says.
func TestAMaskThatRunsOutOfTimeInTheCacheListsWhatItDidNotFinish(t *testing.T) {
	h := newMaskHome(t, 3)
	tf := h.files(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	saved := maskedOne
	t.Cleanup(func() { maskedOne = saved })
	maskedOne = func(path string) {
		if strings.Contains(path, string(filepath.Separator)+".cache"+string(filepath.Separator)) {
			cancel() // the deadline passes once the cache's first file is looked at
		}
	}
	_, err := maskToolFiles(ctx, tf, newSecretRedactor([]SecretEnvRef{{Env: "TOKEN", Secret: "env/token"}}, []EnvVar{{Name: "TOKEN", Value: maskFixture}}).maskNeedles())
	if err == nil {
		t.Fatal("a mask that did not finish answered no error")
	}
	for _, path := range []string{h.transcript, h.state} {
		if fileHoldsFixture(t, path) {
			t.Errorf("%s still holds the value: the tool's own files were not masked first", path)
		}
	}
	var listed []string
	for _, u := range unprovenMasks(err) {
		listed = append(listed, u.path)
	}
	for _, dir := range tf.xdg {
		if !slices.Contains(listed, dir) {
			t.Errorf("the XDG home %s the mask did not finish is not listed unproven (listed %v)", dir, listed)
		}
	}
	data := t.TempDir()
	if failed, lerr := noteUnprovenMasks(data, "run_1", err, time.Now()); failed != 0 || lerr != nil {
		t.Fatalf("listing the unproven: %d, %v", failed, lerr)
	}
	files, lerr := UnprovenToolFiles(data)
	if lerr != nil {
		t.Fatal(lerr)
	}
	if !slices.ContainsFunc(files, func(f UnprovenToolFile) bool { return f.Path == filepath.Join(h.home, ".cache") }) {
		t.Errorf("the backup's list %+v does not name the cache the mask did not finish", files)
	}
}

// A mask whose deadline has passed before it starts masks nothing and lists every folder and file
// it was to mask; the order of the tool's own state before its XDG homes holds whatever the names.
func TestAMaskPastItsDeadlineListsEverything(t *testing.T) {
	h := newMaskHome(t, 1)
	tf := h.files(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := maskToolFiles(ctx, tf, [][]byte{[]byte(maskFixture)})
	var listed []string
	for _, u := range unprovenMasks(err) {
		listed = append(listed, u.path)
	}
	if want := append(append(slices.Clone(tf.roots), tf.files...), tf.xdg...); !slices.Equal(listed, want) {
		t.Errorf("listed %v, want every folder and file in the mask's order %v", listed, want)
	}
	if !fileHoldsFixture(t, h.transcript) {
		t.Error("a mask past its deadline changed a file")
	}
}

// A file unchanged since the launch is not opened: a large cache costs the mask a stat a file.
func TestTheMaskDoesNotOpenAnUnchangedFile(t *testing.T) {
	h := newMaskHome(t, 1)
	tf := h.files(t)
	saved := openedToolFile
	t.Cleanup(func() { openedToolFile = saved })
	var opened []string
	openedToolFile = func(name string) { opened = append(opened, name) }
	if _, err := maskToolFiles(context.Background(), tf, [][]byte{[]byte(maskFixture)}); err != nil {
		t.Fatal(err)
	}
	for _, name := range opened {
		if strings.HasSuffix(name, "kept.bin") {
			t.Errorf("the mask opened %s, unchanged since the launch", name)
		}
	}
	if !fileHoldsFixture(t, h.old) {
		t.Error("a file unchanged since the launch was changed")
	}
	if fileHoldsFixture(t, h.cache[0]) {
		t.Error("a cache file changed in the session still holds the value")
	}
}
