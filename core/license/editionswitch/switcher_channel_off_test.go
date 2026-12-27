// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package editionswitch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// A license that ended leaves its package channel off, with the reason and the command that turns it on again in the
// file's first line; a license somebody took away leaves no channel file. A new license turns the channel on again.
func TestSwitchTurnsTheChannelOffWhenTheLicenseEnded(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)
	off := map[string]string{
		entitledrepo.ManagerAPT: "\nEnabled: no\n", entitledrepo.ManagerDNF: "\nenabled=0\n", entitledrepo.ManagerZypper: "\nenabled=0\n",
	}

	for manager, disabled := range off {
		for _, tc := range []struct {
			name   string
			end    func(t *testing.T, dataDir string)
			later  time.Duration
			reason string // "" when the files are removed
		}{
			{name: "the license service ended it", reason: "The subscription is no longer active", end: func(t *testing.T, dataDir string) {
				if err := activation.Update(dataDir, func(tx *activation.Tx) error {
					if err := tx.RemoveLicense(); err != nil {
						return err
					}
					return tx.WriteState(&activation.RefreshState{State: activation.StateRefused, Reason: "license_inactive", InstanceID: "inst_0123456789abcdef01234567"})
				}); err != nil {
					t.Fatal(err)
				}
			}},
			{name: "its term ended", reason: "license is not currently valid", later: 10 * 365 * 24 * time.Hour, end: func(*testing.T, string) {}},
			{name: "it was taken away", end: func(t *testing.T, dataDir string) {
				if err := os.Remove(filepath.Join(dataDir, activation.LicenseFile)); err != nil {
					t.Fatal(err)
				}
			}},
		} {
			t.Run(manager+", "+tc.name, func(t *testing.T) {
				root := t.TempDir()
				dataDir := filepath.Join(root, "var/lib/olivares")
				if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
					t.Fatal(err)
				}
				store := func(name, content string) {
					t.Helper()
					if err := os.WriteFile(filepath.Join(dataDir, name), []byte(content+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				store(activation.LicenseFile, blob)
				store(activation.ChannelCredentialFile, tok)
				run := func(at time.Time) Result { return switchIn(root, manager, pub, at) }
				paths := entitledrepo.ChannelPaths(manager)
				read := func(path string) (string, bool) {
					t.Helper()
					b, err := os.ReadFile(filepath.Join(root, path))
					if err != nil && !errors.Is(err, fs.ErrNotExist) {
						t.Fatal(err)
					}
					return string(b), err == nil
				}

				if res := run(now.Add(time.Minute)); res.Status.Phase != activation.SwitchPhaseDone {
					t.Fatalf("the channel was not written: %+v", res.Status)
				}
				on, _ := read(paths[0])
				tc.end(t, dataDir)
				res := run(now.Add(tc.later + 2*time.Minute))
				if res.Status.Phase != activation.SwitchPhaseIdle {
					t.Fatalf("status = %+v, want idle", res.Status)
				}
				for _, path := range paths[1:] {
					if _, there := read(path); there {
						t.Errorf("the credential file %s is still there", path)
					}
				}
				got, there := read(paths[0])
				if tc.reason == "" {
					if there {
						t.Fatalf("a license taken away on purpose left %s:\n%s", paths[0], got)
					}
					return
				}
				first, _, _ := strings.Cut(got, "\n")
				if !strings.HasPrefix(first, "# This channel is off: ") || !strings.Contains(first, tc.reason) || !strings.Contains(first, "`sudo olivares activate`") {
					t.Fatalf("first line %q, want the reason %q and the command", first, tc.reason)
				}
				if strings.Contains(on, disabled) || !strings.Contains(got, disabled) {
					t.Fatalf("the channel is not off:\n%s", got)
				}

				store(activation.LicenseFile, blob)
				store(activation.ChannelCredentialFile, tok)
				run(now.Add(3 * time.Minute))
				if again, _ := read(paths[0]); again != on {
					t.Fatalf("a valid license did not turn the channel on again:\n%s", again)
				}
			})
		}
	}
}

// A channel file that can be neither turned off nor removed leaves the channel on. The switch then says which file and
// does not end well, so the engine rings again at its next renewal check; with the obstacle gone, that run ends the
// channel.
func TestSwitchSaysThatItCouldNotEndTheChannel(t *testing.T) {
	for name, state := range map[string]*activation.RefreshState{
		"the license service ended it": {State: activation.StateRefused, Reason: "license_inactive", InstanceID: "inst_0123456789abcdef01234567"},
		"it was taken away":            nil,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "var/lib/olivares")
			if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
				t.Fatal(err)
			}
			if state != nil {
				if err := activation.WriteRefreshState(dataDir, state); err != nil {
					t.Fatal(err)
				}
			}
			// A directory that holds something, in the file's place: root cannot edit or remove it as a file either.
			sources := filepath.Join(root, entitledrepo.APTSources)
			if err := os.MkdirAll(filepath.Join(sources, "held"), 0o755); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

			res := switchIn(root, entitledrepo.ManagerAPT, nil, now)
			if res.Status.Phase != activation.SwitchPhaseFailed || !strings.Contains(res.Status.Message, filepath.Base(sources)) {
				t.Fatalf("status = %+v, want failed naming %s", res.Status, filepath.Base(sources))
			}
			if err := os.RemoveAll(sources); err != nil {
				t.Fatal(err)
			}
			if res := switchIn(root, entitledrepo.ManagerAPT, nil, now.Add(time.Hour)); res.Status.Phase != activation.SwitchPhaseIdle {
				t.Fatalf("status = %+v with the obstacle gone, want idle", res.Status)
			}
		})
	}
}

// With no license in effect the switch only ends the channel, and that is not a failure: on olivares-business and on the
// Community package, for a license whose term ended as for one taken away. On Community the error stays for whoever asked
// for a switch by hand. The status says whether a channel file is left. A license.key that is there and cannot be read is
// a failure: nothing is known of its license.
func TestSwitchWithNoLicenseInEffectDoesNotFail(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", now)
	const (
		off  = "No license is in effect on this server: its licensed package channel is off, and the channel's file says why."
		none = "No license is in effect on this server: it has no licensed package channel."
	)
	ended := func(t *testing.T, path string) {
		if err := os.WriteFile(path, []byte(blob+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		license func(t *testing.T, path string)
		channel bool // the host has the channel
		phase   string
		says    string
	}{
		{"its term ended", ended, true, activation.SwitchPhaseIdle, off},
		{"its term ended, no channel here", ended, false, activation.SwitchPhaseIdle, none},
		{"it was taken away", func(*testing.T, string) {}, true, activation.SwitchPhaseIdle, none},
		{"it cannot be read", func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, true, activation.SwitchPhaseFailed, "license.key cannot be read: "},
	} {
		for _, paid := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, olivares-business installed %t", tc.name, paid), func(t *testing.T) {
				root := t.TempDir()
				dataDir := filepath.Join(root, "var/lib/olivares")
				if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
					t.Fatal(err)
				}
				tc.license(t, filepath.Join(dataDir, activation.LicenseFile))
				if tc.channel {
					if err := writeChannel(root, entitledrepo.ManagerAPT, "https://licenses.olivares.ai", tok, false); err != nil {
						t.Fatal(err)
					}
				}
				res, err := switchOn(paid, root, entitledrepo.ManagerAPT, pub, now.Add(10*365*24*time.Hour))
				if wantErr := !paid || tc.phase == activation.SwitchPhaseFailed; (err != nil) != wantErr {
					t.Fatalf("err = %v, want an error: %t", err, wantErr)
				}
				says := tc.says
				if paid && tc.phase == activation.SwitchPhaseIdle {
					says += " The olivares-business package stays installed."
				}
				if res.Status.Phase != tc.phase || (res.Status.ErrorCode == "") != (tc.phase == activation.SwitchPhaseIdle) || !strings.HasPrefix(res.Status.Message, says) {
					t.Fatalf("status = %+v\nwant %s: %s", res.Status, tc.phase, says)
				}
			})
		}
	}
}

// switchIn runs the switch as root at a given time on the server below root, which has olivares-business installed and
// verifies licenses with pub.
func switchIn(root, manager string, pub ed25519.PublicKey, at time.Time) Result {
	res, _ := switchOn(true, root, manager, pub, at)
	return res
}

// switchOn is switchIn with olivares-business (paid) or the Community package installed, and with the switch's error.
func switchOn(paid bool, root, manager string, pub ed25519.PublicKey, at time.Time) (Result, error) {
	return Run(context.Background(), Config{
		DataDir: filepath.Join(root, "var/lib/olivares"), RootFS: root, LockPath: filepath.Join(root, "switch.lock"),
		EtcTrustPath: filepath.Join(root, "trust.json"), ServiceEnvPath: filepath.Join(root, "service.env"),
		EUID: func() int { return 0 }, Now: func() time.Time { return at },
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		DetectManager:   func() string { return manager },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return paid, nil },
	})
}
