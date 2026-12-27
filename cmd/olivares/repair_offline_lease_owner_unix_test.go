// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// setMode writes a mode into Stat_t.Mode, which is a uint16 on macOS and a uint32 on Linux.
func setMode[T uint16 | uint32](field *T, mode uint32) { *field = T(mode) }

func TestRepairOfflineLeaseFilesWithSimulatedRootAndCommunityNoOp(t *testing.T) {
	const (
		serviceUID = 64042
		serviceGID = 64043
	)

	t.Run("repairs root-owned offline lease files and connect dir while leaving install-manifest untouched", func(t *testing.T) {
		dir := t.TempDir()
		cDir := filepath.Join(dir, connectDirName)
		if err := os.MkdirAll(cDir, 0o700); err != nil {
			t.Fatal(err)
		}

		claims, err := json.Marshal(map[string]any{
			"schema":        offlineLeaseRecordSchema,
			"deployment_id": "dep-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		blob := base64.RawURLEncoding.EncodeToString(claims) + "." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, ed25519.SignatureSize))
		leaseBytes, err := json.Marshal(map[string]any{
			"lease":       blob,
			"anchor_type": "courier_counter",
			"seal":        "seal-value",
		})
		if err != nil {
			t.Fatal(err)
		}
		leasePath := filepath.Join(cDir, connectOfflineLeaseFileName)
		pendingPath := filepath.Join(cDir, connectOfflineLeasePendingFileName)
		counterPath := filepath.Join(cDir, connectOfflineCourierCounterFileName)
		manifestPath := filepath.Join(dir, "install-manifest.json")

		if err := os.WriteFile(leasePath, append(leaseBytes, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pendingPath, []byte(`{"schema":"`+offlineLeaseRequestSchema+`","nonce":"n1"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(counterPath, []byte(`{"counter":3}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifestPath, []byte(`{"schema":"olivares.ai/local-install/v2"}`+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}

		inoOf := func(p string) uint64 {
			var st unix.Stat_t
			if err := unix.Lstat(p, &st); err != nil {
				t.Fatalf("lstat %s: %v", p, err)
			}
			return st.Ino
		}
		dirIno := inoOf(dir)
		cDirIno := inoOf(cDir)
		leaseIno := inoOf(leasePath)
		pendingIno := inoOf(pendingPath)
		counterIno := inoOf(counterPath)
		manifestIno := inoOf(manifestPath)

		repaired := map[uint64][2]int{}
		ops := repairUnixOps{
			euid: func() int { return 0 },
			fstat: func(fd int, st *unix.Stat_t) error {
				if err := unix.Fstat(fd, st); err != nil {
					return err
				}
				if st.Ino == dirIno {
					st.Uid = serviceUID
					st.Gid = serviceGID
				} else {
					st.Uid = 0
					st.Gid = 0
				}
				return nil
			},
			fchown: func(fd, uid, gid int) error {
				var st unix.Stat_t
				if err := unix.Fstat(fd, &st); err != nil {
					return err
				}
				repaired[st.Ino] = [2]int{uid, gid}
				return nil
			},
			fchmod: func(int, uint32) error { return nil },
		}

		var stderr bytes.Buffer
		if err := repairLicenseOwnershipWithOps(dir, &stderr, ops); err != nil {
			t.Fatalf("repairLicenseOwnershipWithOps: %v", err)
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr during clean repair: %q", stderr.String())
		}
		for name, ino := range map[string]uint64{
			"connect/":                        cDirIno,
			"connect/offline-lease.json":      leaseIno,
			"connect/offline-lease-pending":   pendingIno,
			"connect/offline-courier-counter": counterIno,
		} {
			if got, ok := repaired[ino]; !ok || got != [2]int{serviceUID, serviceGID} {
				t.Errorf("%s not repaired to %d:%d (got=%v, ok=%v)", name, serviceUID, serviceGID, got, ok)
			}
		}
		if _, touched := repaired[manifestIno]; touched {
			t.Error("install-manifest.json must never be repaired")
		}
	})

	t.Run("Community server without connect or offline-lease files does nothing and logs nothing", func(t *testing.T) {
		dir := t.TempDir()
		var dirSt unix.Stat_t
		if err := unix.Lstat(dir, &dirSt); err != nil {
			t.Fatal(err)
		}
		chowned := 0
		ops := repairUnixOps{
			euid: func() int { return 0 },
			fstat: func(fd int, st *unix.Stat_t) error {
				if err := unix.Fstat(fd, st); err != nil {
					return err
				}
				if st.Ino == dirSt.Ino {
					st.Uid = serviceUID
					st.Gid = serviceGID
				}
				return nil
			},
			fchown: func(int, int, int) error {
				chowned++
				return nil
			},
			fchmod: func(int, uint32) error { return nil },
		}

		var stderr bytes.Buffer
		if err := repairLicenseOwnershipWithOps(dir, &stderr, ops); err != nil {
			t.Fatalf("repairLicenseOwnershipWithOps(community): %v", err)
		}
		if chowned != 0 {
			t.Fatalf("Community server without offline-lease files performed %d fchown(s), want 0", chowned)
		}
		if stderr.Len() != 0 {
			t.Fatalf("Community server without offline-lease files logged to stderr: %q", stderr.String())
		}
	})

	t.Run("repairs root-owned 0700 connect dir when it holds a recognized service-owned file with no file repaired", func(t *testing.T) {
		dir := t.TempDir()
		cDir := filepath.Join(dir, connectDirName)
		if err := os.MkdirAll(cDir, 0o700); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(cDir, connectStateFileName)
		if err := os.WriteFile(statePath, []byte(`{"schema":"`+connectStateSchema+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var dirSt, cDirSt, stateSt unix.Stat_t
		if err := unix.Lstat(dir, &dirSt); err != nil {
			t.Fatal(err)
		}
		if err := unix.Lstat(cDir, &cDirSt); err != nil {
			t.Fatal(err)
		}
		if err := unix.Lstat(statePath, &stateSt); err != nil {
			t.Fatal(err)
		}
		repaired := map[uint64][2]int{}
		ops := repairUnixOps{
			euid: func() int { return 0 },
			fstat: func(fd int, st *unix.Stat_t) error {
				if err := unix.Fstat(fd, st); err != nil {
					return err
				}
				switch st.Ino {
				case cDirSt.Ino:
					st.Uid = 0
					st.Gid = 0
				default:
					st.Uid = serviceUID
					st.Gid = serviceGID
				}
				return nil
			},
			fchown: func(fd, uid, gid int) error {
				var st unix.Stat_t
				if err := unix.Fstat(fd, &st); err != nil {
					return err
				}
				repaired[st.Ino] = [2]int{uid, gid}
				return nil
			},
			fchmod: func(int, uint32) error { return nil },
		}
		var stderr bytes.Buffer
		if err := repairLicenseOwnershipWithOps(dir, &stderr, ops); err != nil {
			t.Fatalf("repairLicenseOwnershipWithOps: %v", err)
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr: %q", stderr.String())
		}
		if got, ok := repaired[cDirSt.Ino]; !ok || got != [2]int{serviceUID, serviceGID} {
			t.Fatalf("root-owned 0700 connect/ holding recognized service-owned state.json was not repaired (got=%v, ok=%v)", got, ok)
		}
		if _, touched := repaired[stateSt.Ino]; touched {
			t.Fatalf("already service-owned state.json should not be fchowned")
		}
	})

	t.Run("leaves root-owned 0700 connect dir alone when it holds no recognized file or has non-0700 mode", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			dirMode uint32
			files   map[string]string
		}{
			{name: "empty connect dir", dirMode: 0o700, files: nil},
			{name: "unrecognized file only", dirMode: 0o700, files: map[string]string{"stranger.txt": "hello\n"}},
			{name: "invalid offline-lease.json owned by service", dirMode: 0o700, files: map[string]string{connectOfflineLeaseFileName: `{"not":"a lease"}`}},
			{name: "non-0700 connect dir with recognized file", dirMode: 0o500, files: map[string]string{connectStateFileName: `{"schema":"` + connectStateSchema + `"}` + "\n"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				cDir := filepath.Join(dir, connectDirName)
				if err := os.MkdirAll(cDir, 0o700); err != nil {
					t.Fatal(err)
				}
				for name, body := range tc.files {
					if err := os.WriteFile(filepath.Join(cDir, name), []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				var dirSt, cDirSt unix.Stat_t
				if err := unix.Lstat(dir, &dirSt); err != nil {
					t.Fatal(err)
				}
				if err := unix.Lstat(cDir, &cDirSt); err != nil {
					t.Fatal(err)
				}
				chowned := 0
				ops := repairUnixOps{
					euid: func() int { return 0 },
					fstat: func(fd int, st *unix.Stat_t) error {
						if err := unix.Fstat(fd, st); err != nil {
							return err
						}
						if st.Ino == cDirSt.Ino {
							st.Uid = 0
							st.Gid = 0
							setMode(&st.Mode, unix.S_IFDIR|tc.dirMode)
						} else {
							st.Uid = serviceUID
							st.Gid = serviceGID
						}
						return nil
					},
					fchown: func(int, int, int) error {
						chowned++
						return nil
					},
					fchmod: func(int, uint32) error { return nil },
				}
				var stderr bytes.Buffer
				if err := repairLicenseOwnershipWithOps(dir, &stderr, ops); err != nil {
					t.Fatalf("repairLicenseOwnershipWithOps: %v", err)
				}
				if chowned != 0 {
					t.Fatalf("%s performed %d fchown(s), want 0", tc.name, chowned)
				}
				if stderr.Len() != 0 {
					t.Fatalf("%s logged to stderr: %q", tc.name, stderr.String())
				}
			})
		}
	})

	t.Run("skips parsing service-owned files on a healthy server", func(t *testing.T) {
		dir := t.TempDir()
		cDir := filepath.Join(dir, connectDirName)
		if err := os.MkdirAll(cDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cDir, connectStateFileName), []byte(`{"schema":"`+connectStateSchema+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "license-trust.json"), []byte(`{}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		origEntries := make([]repairLicenseEntry, len(repairLicenseEntries))
		copy(origEntries, repairLicenseEntries)
		t.Cleanup(func() { copy(repairLicenseEntries, origEntries) })

		var stateValidated, trustValidated int
		for i := range repairLicenseEntries {
			e := repairLicenseEntries[i]
			origFn := e.validate
			if origFn == nil {
				continue
			}
			switch {
			case e.subdir == connectDirName && e.name == connectStateFileName:
				repairLicenseEntries[i].validate = func(b []byte) bool {
					stateValidated++
					return origFn(b)
				}
			case e.subdir == "" && e.name == licenseTrustFileName:
				repairLicenseEntries[i].validate = func(b []byte) bool {
					trustValidated++
					return origFn(b)
				}
			}
		}

		chowned := 0
		ops := repairUnixOps{
			euid: func() int { return 0 },
			fstat: func(fd int, st *unix.Stat_t) error {
				if err := unix.Fstat(fd, st); err != nil {
					return err
				}
				st.Uid = serviceUID
				st.Gid = serviceGID
				return nil
			},
			fchown: func(int, int, int) error {
				chowned++
				return nil
			},
			fchmod: func(int, uint32) error { return nil },
		}

		var stderr bytes.Buffer
		if err := repairLicenseOwnershipWithOps(dir, &stderr, ops); err != nil {
			t.Fatalf("repairLicenseOwnershipWithOps: %v", err)
		}
		if chowned != 0 {
			t.Fatalf("expected 0 fchowns on healthy server, got %d", chowned)
		}
		if stateValidated != 0 || trustValidated != 0 {
			t.Fatalf("healthy server parsed service-owned files: stateValidated=%d trustValidated=%d, want 0/0", stateValidated, trustValidated)
		}
	})
}
