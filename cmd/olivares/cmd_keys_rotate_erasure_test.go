// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// `olivares keys rotate-erasure`, on an estate whose backup is older than an erasure
// (newErasedEstate). The names of the files are spelled here as IT meets them.
const (
	rotateErasureKeyFileName     = "erasure-tombstone.key"
	rotateErasureNextKeyFileName = "erasure-tombstone-next.key"
	rotateErasureLogFileName     = "erasure-tombstones.jsonl"
	rotateErasureNextLogFileName = "erasure-tombstones-next.jsonl"
)

func (e erasedEstate) file(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (e erasedEstate) args() []string {
	return []string{"keys", "rotate-erasure", "--data-dir", e.dir, "--actor", "dpo", "--reason", "the key may have been read"}
}

// opensLog reports whether the key in keyFile opens the log of erasures.
func (e erasedEstate) opensLog(t *testing.T, keyFile []byte) bool {
	t.Helper()
	key, err := decodeAEADKeyFile(rotateErasureKeyFileName, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	all, err := (&erasureTombstoneLog{dir: e.dir}).All()
	if err != nil || len(all) != 1 {
		t.Fatalf("the log holds %d erasures, %v, want the one", len(all), err)
	}
	_, _, err = complianceschema.OpenTombstoneSubject(e.tenant, all[0], key)
	return err == nil
}

// restoresErased restores the backup taken before the erasure: the person must be erased again.
func (e erasedEstate) restoresErased(t *testing.T, mode string) {
	t.Helper()
	out, err := runDR(t, "restore", "--in", e.bundle, "--data-dir", e.dir, "--engine", "sqlite",
		"--passphrase-file", e.passFile, mode, "--operator", "dpo@replay.test", "--reason", "INC-RESTORE")
	if err != nil || !strings.Contains(out, "erasure replay: 1 reapplied, 0 already in the backup") {
		t.Fatalf("restore of the older backup: %v\n%s", err, out)
	}
	readableInStore(t, e.dir, "maria@replay.test")
	if !excludedIn(t, e.dir, e.tenant, e.subject) {
		t.Fatal("the erased person came back with the restore")
	}
}

func erasedEstateForRotation(t *testing.T) erasedEstate {
	t.Helper()
	prevVersion := version
	version = "1.9.0" // the DR manifest refuses an unstamped producer
	t.Cleanup(func() { version = prevVersion })
	return newErasedEstate(t, eraseAsStored)
}

// After the rotation an older backup still erases the person again when it is restored, the old
// key does not open the log any more, and the record holds the request and the end, with who, why
// and no key.
func TestErasureKeyRotationKeepsTheErasures(t *testing.T) {
	for _, mode := range []string{"--force", "--in-place"} {
		t.Run(mode, func(t *testing.T) {
			e := erasedEstateForRotation(t)
			oldKey := e.file(t, rotateErasureKeyFileName)
			out, err := runRotateStore(t, e.args()...)
			if err != nil || !strings.Contains(out, "1 erasure(s) were sealed again") {
				t.Fatalf("rotate-erasure: %v\n%s", err, out)
			}
			newKey := e.file(t, rotateErasureKeyFileName)
			if bytes.Equal(newKey, oldKey) || e.opensLog(t, oldKey) || !e.opensLog(t, newKey) {
				t.Fatal("the log of erasures does not open with a new key only")
			}
			for _, name := range []string{rotateErasureNextKeyFileName, rotateErasureNextLogFileName} {
				if fileExistsAt(filepath.Join(e.dir, name)) {
					t.Errorf("%s was left there", name)
				}
			}
			for _, name := range []string{rotateErasureKeyFileName, rotateErasureLogFileName} {
				if info, err := os.Stat(filepath.Join(e.dir, name)); err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("%s: %v %v, want mode 0600", name, info.Mode(), err)
				}
			}
			eng := mustStartSealerTest(t, e.dir, io.Discard)
			entries := sealerRotations(t, eng, "erasure")
			_ = eng.Close()
			if len(entries) != 1 || entries[0].Actor != "local:cli:keys:dpo" {
				t.Fatalf("the record's entries of the rotation: %+v, want one by the person who ran it", entries)
			}
			meta, _ := json.Marshal(entries[0].Meta)
			if !strings.Contains(string(meta), "the key may have been read") {
				t.Errorf("the entry does not say why: %s", meta)
			}
			for _, key := range [][]byte{oldKey, newKey} {
				for _, form := range rotateKeyForms(t, key) {
					if bytes.Contains([]byte(out), form) || bytes.Contains(meta, form) {
						t.Error("the output or the record holds a key")
					}
				}
			}
			e.restoresErased(t, mode)
		})
	}
}

// TestRotateErasureChildProcess is the process an interruption test ends. Alone it skips.
func TestRotateErasureChildProcess(t *testing.T) {
	stopAt, ready := os.Getenv(rotateStoreChildStopAtEnv), os.Getenv(rotateStoreChildReadyEnv)
	if stopAt == "" || ready == "" {
		t.Skip("the process an interruption test ends")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(rotateStoreChildArgsEnv)), &args); err != nil {
		t.Fatal(err)
	}
	version = "1.9.0"
	rotateErasureStep = func(step string) {
		if step == stopAt {
			if err := os.WriteFile(ready, nil, 0o600); err != nil {
				t.Error(err)
			}
			select {} // the parent ends this process here
		}
	}
	out, err := runRotateStore(t, args...)
	t.Fatalf("the rotation ended before %s: %v\n%s", stopAt, err, out)
}

// A run that is cut anywhere loses no erasure: the next start keeps the key that opens the log and
// the older backup erases the person again. A restore right after the cut, with no start between,
// does the same.
func TestInterruptedErasureKeyRotationLosesNoErasure(t *testing.T) {
	for _, tc := range []struct {
		at               string
		sealed, switched bool
		startFirst       bool
		mode             string
	}{
		{at: "next-key-written", startFirst: true, mode: "--force"},
		{at: "next-log-written", mode: "--in-place"},
		{at: "log-switched", sealed: true, startFirst: true, mode: "--force"},
		{at: "log-switched", sealed: true, mode: "--in-place"},
		{at: "log-switched", sealed: true, mode: "--force"},
		{at: "key-written", sealed: true, switched: true, startFirst: true, mode: "--force"},
		{at: "key-written", sealed: true, switched: true, mode: "--in-place"},
		{at: "key-switched", sealed: true, switched: true, mode: "--force"},
	} {
		name := tc.at + " then a restore"
		if tc.startFirst {
			name = tc.at + " then a start"
		}
		t.Run(name+" "+tc.mode, func(t *testing.T) {
			e := erasedEstateForRotation(t)
			oldKey := e.file(t, rotateErasureKeyFileName)
			stopChildTestAt(t, "TestRotateErasureChildProcess", tc.at, e.args()...)
			want := oldKey
			switch {
			case tc.switched:
				want = e.file(t, rotateErasureKeyFileName)
			case tc.sealed:
				want = e.file(t, rotateErasureNextKeyFileName)
			}
			if !e.opensLog(t, want) {
				t.Fatal("the log does not open with the key this step leaves it under")
			}
			if tc.startFirst {
				if err := mustStartSealerTest(t, e.dir, io.Discard).Close(); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(e.file(t, rotateErasureKeyFileName), want) {
					t.Fatal("the start did not keep the key that opens the log")
				}
			}
			e.restoresErased(t, tc.mode)
			if !bytes.Equal(e.file(t, rotateErasureKeyFileName), want) || !e.opensLog(t, want) {
				t.Error("the key in effect does not open the log")
			}
			for _, name := range []string{rotateErasureNextKeyFileName, rotateErasureNextLogFileName} {
				if fileExistsAt(filepath.Join(e.dir, name)) {
					t.Errorf("%s was left there", name)
				}
			}
		})
	}
}

// A log and a key that do not belong together, and a server with no log, are refused with nothing
// changed.
func TestErasureKeyRotationRefusesWhatItCannotOpen(t *testing.T) {
	e := erasedEstateForRotation(t)
	other := bytes.Repeat([]byte{9}, 32)
	keyPath := filepath.Join(e.dir, rotateErasureKeyFileName)
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if out, err := runRotateStore(t, e.args()...); exitcode.From(err) != exitcode.NotFound {
		t.Fatalf("rotate-erasure with no key = %v\n%s", err, out)
	}
	if err := createAEADKeyFile(keyPath, other); err != nil {
		t.Fatal(err)
	}
	log, key := e.file(t, rotateErasureLogFileName), e.file(t, rotateErasureKeyFileName)
	if out, err := runRotateStore(t, e.args()...); exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("rotate-erasure with another log's key = %v\n%s", err, out)
	}
	if !bytes.Equal(e.file(t, rotateErasureLogFileName), log) || !bytes.Equal(e.file(t, rotateErasureKeyFileName), key) ||
		fileExistsAt(filepath.Join(e.dir, rotateErasureNextKeyFileName)) {
		t.Error("the refused rotation changed the files")
	}
}

// Every other start and every other read of the key: with no next key there is nothing to settle.
func TestNoInterruptedErasureKeyRotationSettlesNothing(t *testing.T) {
	dir := t.TempDir()
	log := &erasureTombstoneLog{dir: dir}
	key, err := log.Key()
	if err != nil {
		t.Fatal(err)
	}
	// A log that cannot be read: a settle that read it would fail.
	if err := os.WriteFile(filepath.Join(dir, rotateErasureLogFileName), []byte("not a line of the log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if settled, err := log.settle(); settled != "" || err != nil {
		t.Errorf("settle with no next key = %q, %v", settled, err)
	}
	if again, err := log.Key(); err != nil || !bytes.Equal(again, key) {
		t.Errorf("the key with no next key: changed, or %v", err)
	}
	if err := createAEADKeyFile(filepath.Join(dir, rotateErasureNextKeyFileName), bytes.Repeat([]byte{8}, 32)); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []bootConfig{{DataDir: dir, ReadOnly: true}, {DataDir: dir, DRVerify: true}} {
		(&bootState{cfg: cfg, log: discardLogger()}).settleErasureKeyRotation()
		if !fileExistsAt(filepath.Join(dir, rotateErasureNextKeyFileName)) {
			t.Error("a start that only reads settled a rotation")
		}
	}
}
