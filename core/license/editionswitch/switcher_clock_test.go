// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package editionswitch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// A license that starts after this server's clock (the license service signs at its own clock) is
// neither missing nor expired: the switch waits for a start up to activation.ClockSkew away and then
// syncs the channel, and for one further away it keeps the entitled channel and says how far the
// clock is behind. A valid license whose channel credential is past its end, missing or for another
// server keeps the channel too: the engine asks for a fresh credential. An expired license
// ends the channel: its file stays, turned off.
func TestSwitchKeepsTheChannelForALicenseThatStartsAfterThisClock(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) // the service's clock
	for _, c := range []struct {
		name      string
		local     time.Time
		phase     string
		code      string
		slept     time.Duration
		channel   bool
		inMessage string
		noCred    bool   // no channel credential on disk
		offline   bool   // no key activation on this server either: the license came as a file
		otherSet  string // the credential is for another package set
		lockDir   bool   // the activation's lock cannot be taken (not a regular file)
	}{
		{"2 seconds behind: waits, then syncs", issued.Add(-2 * time.Second), activation.SwitchPhaseDone, "", 2 * time.Second, true, "", false, false, "", false},
		{"4 minutes behind: waits, then syncs", issued.Add(-4 * time.Minute), activation.SwitchPhaseDone, "", 4 * time.Minute, true, "", false, false, "", false},
		{"6 minutes behind: keeps the channel and names the clock", issued.Add(-6 * time.Minute), activation.SwitchPhaseFailed, activation.SwitchErrLicenseNotYetValid, 0, true, "about 6 minutes behind", false, false, "", false},
		{"ahead within the lease: syncs", issued.Add(6 * time.Minute), activation.SwitchPhaseDone, "", 0, true, "", false, false, "", false},
		{"after the lease: turns the channel off", issued.Add(80 * time.Hour), activation.SwitchPhaseIdle, "", 0, false, "package channel is off", false, false, "", false},
		{name: "a day ahead, credential past its end: keeps the channel", local: issued.Add(30 * time.Hour),
			phase: activation.SwitchPhaseFailed, code: activation.SwitchErrChannelCredentialInvalid, channel: true, inMessage: "package channel is kept"},
		{name: "credential missing: keeps the channel", local: issued.Add(time.Hour), noCred: true,
			phase: activation.SwitchPhaseFailed, code: activation.SwitchErrChannelCredentialInvalid, channel: true, inMessage: "package channel is kept"},
		{name: "a license from its file, with no credential: no switch, so none failed", local: issued.Add(time.Hour), noCred: true, offline: true,
			phase: activation.SwitchPhaseIdle, channel: true, inMessage: "has no package channel credential"},
		{name: "credential for another set: keeps the channel", local: issued.Add(time.Hour), otherSet: "eng",
			phase: activation.SwitchPhaseFailed, code: activation.SwitchErrChannelCredentialInvalid, channel: true, inMessage: "package channel is kept"},
		{name: "the activation's lock cannot be taken: keeps the channel", local: issued.Add(time.Hour), lockDir: true,
			phase: activation.SwitchPhaseFailed, code: activation.SwitchErrActivationLocked, channel: true, inMessage: "package channel is kept"},
	} {
		t.Run(c.name, func(t *testing.T) {
			blob, tok := makeValidPair(t, priv, pub, license.EditionBusiness, "biz", issued)
			if c.otherSet != "" {
				_, tok = makeValidPair(t, priv, pub, license.EditionBusiness, c.otherSet, issued)
			}
			root := t.TempDir()
			dataDir := filepath.Join(root, "var/lib/olivares")
			_ = os.MkdirAll(filepath.Join(dataDir, "public"), 0o755)
			_ = os.WriteFile(filepath.Join(dataDir, "license.key"), []byte(blob+"\n"), 0o600)
			if !c.noCred {
				_ = os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(tok+"\n"), 0o600)
			}
			if !c.offline {
				_ = os.WriteFile(filepath.Join(dataDir, activation.RefreshStateFile), []byte("{}\n"), 0o600)
			}
			if c.lockDir {
				_ = os.Mkdir(filepath.Join(dataDir, activation.ActivationLockFile), 0o755)
			}
			for _, p := range entitledrepo.ChannelPaths(entitledrepo.ManagerDNF) {
				f := filepath.Join(root, strings.TrimPrefix(p, "/"))
				_ = os.MkdirAll(filepath.Dir(f), 0o755)
				_ = os.WriteFile(f, []byte("[olivares-entitled-stable]\nenabled=1\n"), 0o644)
			}
			now := c.local
			var slept time.Duration
			res, _ := Run(context.Background(), Config{
				DataDir:         dataDir,
				RootFS:          root,
				LockPath:        filepath.Join(root, "switch.lock"),
				EtcTrustPath:    filepath.Join(root, "etc/olivares/license-trust.json"),
				ServiceEnvPath:  filepath.Join(root, "etc/olivares/license-service.env"),
				EUID:            func() int { return 0 },
				Now:             func() time.Time { return now },
				Sleep:           func(_ context.Context, d time.Duration) error { slept += d; now = now.Add(d); return nil },
				EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
				DetectManager:   func() string { return entitledrepo.ManagerDNF },
				IsPaidInstalled: func(context.Context, string) (bool, error) { return true, nil },
			})
			channel := true // every channel file is there and on
			for _, p := range entitledrepo.ChannelPaths(entitledrepo.ManagerDNF) {
				if b, err := os.ReadFile(filepath.Join(root, strings.TrimPrefix(p, "/"))); err != nil || !strings.Contains(string(b), "enabled=1\n") {
					channel = false
				}
			}
			if res.Status.Phase != c.phase || res.Status.ErrorCode != c.code || slept != c.slept || channel != c.channel ||
				!strings.Contains(res.Status.Message, c.inMessage) {
				t.Fatalf("status %+v slept %v channel %v; want %s %q slept %v channel %v message with %q",
					res.Status, slept, channel, c.phase, c.code, c.slept, c.channel, c.inMessage)
			}
		})
	}
}
