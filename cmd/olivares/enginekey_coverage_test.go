// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDecodeAEADKeyFile(t *testing.T) {
	validRaw := bytes.Repeat([]byte{0x42}, 32)
	validB64 := base64.StdEncoding.EncodeToString(validRaw)

	cases := []struct {
		name       string
		content    []byte
		wantKey    []byte
		wantErrSub string
	}{
		{
			name:    "valid 32-byte base64 key",
			content: []byte(validB64),
			wantKey: validRaw,
		},
		{
			name:    "valid 32-byte base64 key with surrounding whitespace and newline",
			content: []byte("  " + validB64 + "\n"),
			wantKey: validRaw,
		},
		{
			name:       "invalid base64 content",
			content:    []byte("!!!not-valid-base64!!!"),
			wantErrSub: "not a valid sealer key file",
		},
		{
			name:       "empty file",
			content:    nil,
			wantErrSub: "not a valid sealer key file",
		},
		{
			name:       "16-byte key rejected",
			content:    []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 16))),
			wantErrSub: "not a valid sealer key file",
		},
		{
			name:       "33-byte key rejected",
			content:    []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 33))),
			wantErrSub: "not a valid sealer key file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const path = "/var/lib/olivares/eventing.key"
			got, err := decodeAEADKeyFile(path, tc.content)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(got, tc.wantKey) {
				t.Fatalf("decoded key mismatch: got %x, want %x", got, tc.wantKey)
			}
		})
	}
}

func TestLoadOrCreateAEADKey(t *testing.T) {
	t.Run("mints 32-byte 0600 key on first boot and reloads identically", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "sealer.key")

		first, err := loadOrCreateAEADKey(path)
		if err != nil {
			t.Fatalf("first loadOrCreateAEADKey: %v", err)
		}
		if len(first) != 32 {
			t.Fatalf("key length = %d, want 32", len(first))
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat key file: %v", err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("key file permissions = %04o, want 0600", perm)
		}
		if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
			t.Fatalf("expected VCS exclusion marker .gitignore in data dir: %v", err)
		}

		second, err := loadOrCreateAEADKey(path)
		if err != nil {
			t.Fatalf("second loadOrCreateAEADKey: %v", err)
		}
		if !bytes.Equal(first, second) {
			t.Fatal("reloaded key differs from minted key")
		}
	})

	t.Run("commands that start at once share one key", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "sealer.key")
		keys := make([][]byte, 16)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range keys {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				key, err := loadOrCreateAEADKey(path)
				if err != nil {
					t.Errorf("loadOrCreateAEADKey: %v", err)
				}
				keys[i] = key
			}()
		}
		close(start)
		wg.Wait()
		stored, err := loadOrCreateAEADKey(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, key := range keys {
			if !bytes.Equal(key, stored) {
				t.Errorf("command %d got another key than the file holds", i)
			}
		}
		if staged, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".olivares-key-*")); len(staged) != 0 {
			t.Errorf("staged keys were left: %v", staged)
		}
	})

	rejectCases := []struct {
		name       string
		perm       os.FileMode
		content    string
		wantErrSub string
	}{
		{
			name:       "group-readable 0640 key file refused",
			perm:       0o640,
			content:    base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32)) + "\n",
			wantErrSub: "group/world accessible",
		},
		{
			name:       "world-readable 0644 key file refused",
			perm:       0o644,
			content:    base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32)) + "\n",
			wantErrSub: "group/world accessible",
		},
		{
			name:       "corrupt 0600 key file refused",
			perm:       0o600,
			content:    "corrupt-key-data\n",
			wantErrSub: "not a valid sealer key file",
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sealer.key")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("write key file: %v", err)
			}
			if err := os.Chmod(path, tc.perm); err != nil {
				t.Fatalf("chmod %04o: %v", tc.perm, err)
			}

			_, err := loadOrCreateAEADKey(path)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSub)
			}
		})
	}
}

func TestEventingKeyMaterial(t *testing.T) {
	envKey := bytes.Repeat([]byte{0x7a}, 32)
	envB64 := base64.StdEncoding.EncodeToString(envKey)

	cases := []struct {
		name         string
		envValue     string
		wantKey      []byte
		wantDiskFile bool
		wantErrSub   string
	}{
		{
			name:         "valid env key overrides disk and creates no key file",
			envValue:     "  " + envB64 + " \n",
			wantKey:      envKey,
			wantDiskFile: false,
		},
		{
			name:       "invalid base64 in env rejected",
			envValue:   "not-base64!!!",
			wantErrSub: "32 base64-encoded bytes",
		},
		{
			name:       "wrong-length base64 in env rejected",
			envValue:   base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 16)),
			wantErrSub: "32 base64-encoded bytes",
		},
		{
			name:         "blank env falls back to data directory key file",
			envValue:     "   ",
			wantDiskFile: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			getenv := func(k string) string {
				if k == eventingSecretKeyEnv {
					return tc.envValue
				}
				return ""
			}

			got, err := eventingKeyMaterial(dataDir, getenv)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), eventingSecretKeyEnv) {
					t.Fatalf("error %q does not name %s", err.Error(), eventingSecretKeyEnv)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != 32 {
				t.Fatalf("key length = %d, want 32", len(got))
			}
			if tc.wantKey != nil && !bytes.Equal(got, tc.wantKey) {
				t.Fatalf("key mismatch: got %x, want %x", got, tc.wantKey)
			}

			keyPath := filepath.Join(dataDir, eventingSecretKeyFile)
			_, statErr := os.Stat(keyPath)
			if tc.wantDiskFile && statErr != nil {
				t.Fatalf("expected disk key file at %q: %v", keyPath, statErr)
			}
			if !tc.wantDiskFile && statErr == nil {
				t.Fatalf("expected no disk key file at %q when env key is set", keyPath)
			}
		})
	}
}
