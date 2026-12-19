// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clockService is the license service as this server meets it: its clock runs `ahead` of this
// server's (negative: behind), it signs a 72-hour lease renewed every 12 hours, it keeps one refresh
// token per activation and refuses any other one with its final invalid_credential, and an activation
// of the same server rotates that token.
type clockService struct {
	t      *testing.T
	priv   ed25519.PrivateKey
	inst   string
	ahead  time.Duration
	local  *time.Time
	token  string
	tokens int
}

func (s *clockService) now() time.Time { return s.local.Add(s.ahead) }

func (s *clockService) Refresh(_ context.Context, req RefreshRequest) (Refreshed, error) {
	if req.RefreshToken != s.token || req.InstanceID != s.inst {
		cred := strings.TrimSpace(req.RefreshToken)
		if cred == "" {
			cred = strings.TrimSpace(req.Key)
		}
		return Refreshed{}, &Refused{
			Reason:  "invalid_credential",
			Message: "activation credential is invalid",
			Proof:   signTestRefusal(s.t, s.priv, s.inst, "invalid_credential", req.Fingerprint, cred, s.now()),
		}
	}
	at := s.now()
	return Refreshed{
		License:           signTestCred(s.t, s.priv, s.inst, at, 72*time.Hour),
		RefreshAfter:      at.Add(12 * time.Hour),
		PackageCredential: &PackageCredential{Username: "license", Password: signTestOch2(s.t, s.priv, s.inst, at)},
	}, nil
}

// activate is the answer to `olivares activate` on this server: the same instance, a rotated token.
func (s *clockService) activate() Answer {
	s.tokens++
	s.token = fmt.Sprintf("ort_%064x", s.tokens)
	at := s.now()
	return Answer{
		InstanceID:        s.inst,
		RefreshToken:      s.token,
		License:           signTestCred(s.t, s.priv, s.inst, at, 72*time.Hour),
		ChannelCredential: signTestOch2(s.t, s.priv, s.inst, at),
		RefreshAfter:      at.Add(12 * time.Hour),
		Edition:           "business",
	}
}

// loopWait is the engine loop's wait after a pass (activationRefreshLoop in cmd/olivares).
func loopWait(res RefreshResult) time.Duration {
	wait := time.Hour
	switch res.Outcome {
	case RefreshOutcomeUnreachable:
		if res.NextWait > 0 {
			wait = res.NextWait
		}
	case RefreshOutcomeSkipped:
		if res.Reason == "asked_recently" {
			wait = res.NextWait
		}
	}
	if res.HoldStarts > 0 && res.HoldStarts < wait {
		wait = res.HoldStarts
	}
	return wait
}

// A renewal never leaves this server without a valid license, whatever its clock's distance from
// the license service's, and the server never holds an older refresh token than the service's. Each
// row runs the engine's refresh loop for 85 hours against a service whose clock is off by the row's
// distance; while a renewal is held for this server's clock, `olivares activate` runs (the service
// rotates the token) and the loop goes on. After every pass and after the activation:
//   - license.key is valid at this server's clock (for a clock so far ahead that no renewal is ever
//     valid here: until the license in place ends, and the state says the clock is ahead);
//   - the stored refresh token is the one the service holds;
//   - a channel credential written by the pass is good at the service's clock;
//   - license.changed rings only for a license valid here.
func TestARenewalNeverLeavesTheServerWithoutAValidLicense(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := []ed25519.PublicKey{pub}
	const inst = "inst_0123456789abcdef01234567"
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	// behind > 0: this server's clock runs behind the service's; < 0: ahead.
	var rows []time.Duration
	for _, d := range []time.Duration{time.Second, 6 * time.Minute, time.Hour, 7 * time.Hour, 25 * time.Hour} {
		rows = append(rows, d, -d)
	}
	rows = append(rows, 0, 2*time.Second, 4*time.Minute, ClockSkew, -80*time.Hour)
	for _, behind := range rows {
		t.Run(behind.String(), func(t *testing.T) {
			local := start
			never := behind <= -72*time.Hour // no license the service signs is ever valid here
			// The license in place was renewed 13 hours ago. A server whose clock is behind installed it
			// when its clock reached the license's start, so it was signed 13 hours ago by this clock;
			// one whose clock is ahead installed it on arrival, signed 13 hours ago by the service's
			// clock. (A clock that jumped ahead past every lease holds the one it had before the jump.)
			signed := local.Add(-13 * time.Hour)
			if behind < 0 && !never {
				signed = signed.Add(behind)
			}
			dir, _, _ := activatedServer(t, priv, signed)
			inPlaceEnd := signed.Add(72 * time.Hour)
			svc := &clockService{t: t, priv: priv, inst: inst, ahead: behind, local: &local, token: "ort_" + strings.Repeat("d", 64)}
			rings, installs := 0, 0
			validHere := func() bool {
				v, ok := verifyLicense(readFile(dir, LicenseFile), keys)
				return ok && valid(v.Status(local))
			}
			r := &Refresher{
				DataDir:     dir,
				Client:      func() (RefreshClient, error) { return svc, nil },
				Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
				TrustedKeys: func() []ed25519.PublicKey { return keys },
				Now:         func() time.Time { return local },
				OnReload:    func(context.Context) { installs++ },
				OnTouchEvent: func(string) error {
					rings++
					if !validHere() {
						t.Errorf("at %s license.changed rang for a license that is not valid at this server's clock", local.Format(time.RFC3339))
					}
					return nil
				},
			}
			check := func(when string, credBefore string) {
				t.Helper()
				st, ok, err := ReadRefreshState(dir)
				if err != nil || !ok || st.State != StateActive {
					t.Fatalf("%s: state %+v ok=%v err=%v", when, st, ok, err)
				}
				if st.RefreshToken != svc.token {
					t.Fatalf("%s: this server holds refresh token …%s, the service holds …%s: its next renewal is a final refusal",
						when, st.RefreshToken[len(st.RefreshToken)-4:], svc.token[len(svc.token)-4:])
				}
				if !validHere() && (!never || local.Before(inPlaceEnd)) {
					t.Fatalf("%s: this server holds no license valid at its clock (%s)", when, local.Format(time.RFC3339))
				}
				if cred := readFile(dir, ChannelCredentialFile); cred != credBefore {
					if _, err := VerifyChannelToken(cred, keys, svc.now()); err != nil {
						t.Fatalf("%s: a channel credential that is not good at the service's clock was written: %v", when, err)
					}
				}
			}

			answered, failures, activated := false, 0, false
			for elapsed := time.Duration(0); elapsed < 85*time.Hour; {
				credBefore := readFile(dir, ChannelCredentialFile)
				res, err := r.RefreshOnce(context.Background(), !answered, failures)
				if res.Outcome == RefreshOutcomeRefused {
					t.Fatalf("at %v the renewal was refused: %v", elapsed, err)
				}
				if res.Outcome == RefreshOutcomeUnreachable {
					failures++
				} else {
					failures, answered = 0, true
				}
				check(fmt.Sprintf("after the pass at %v (%s %s)", elapsed, res.Outcome, res.Reason), credBefore)

				st, _, _ := ReadRefreshState(dir)
				if !activated && (len(st.Held) > 0 || elapsed >= 30*time.Hour) {
					// `olivares activate` with the same key: the service rotates the token.
					activated = true
					credBefore = readFile(dir, ChannelCredentialFile)
					acc, err := Accept(dir, keys, svc.activate(), nil, "", local)
					if err != nil {
						t.Fatalf("activate: %v", err)
					}
					check(fmt.Sprintf("after an activation at %v (%s, %d renewals held before it)", elapsed, acc.Outcome, len(st.Held)), credBefore)
				}
				wait := loopWait(res)
				local = local.Add(wait)
				elapsed += wait
			}
			if !activated {
				t.Fatal("no activation ran")
			}
			st, _, _ := ReadRefreshState(dir)
			switch {
			case never:
				if st.LastError != "clock_ahead" || !strings.Contains(st.LastErrorDetail, "about 3 days ahead") ||
					!strings.Contains(st.LastErrorDetail, "timedatectl set-ntp true") {
					t.Fatalf("the state does not say the clock is ahead: %+v", st)
				}
			case installs < 5:
				t.Fatalf("in 85 hours %d renewals were installed", installs)
			}
		})
	}
}

func readFile(dir, name string) string {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// A held renewal is installed onto the state as it is then: an activation that stored a newer
// refresh token while the renewal was held keeps it.
func TestAHeldRenewalKeepsTheTokenAnActivationWrote(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	keys := []ed25519.PublicKey{pub}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, behind := range []time.Duration{3 * time.Minute, time.Hour, 25 * time.Hour} {
		t.Run(behind.String(), func(t *testing.T) {
			local := now
			dir, _, _ := activatedServer(t, priv, local.Add(-13*time.Hour))
			svc := &clockService{t: t, priv: priv, inst: "inst_0123456789abcdef01234567", ahead: behind, local: &local, token: "ort_" + strings.Repeat("d", 64)}
			r := &Refresher{DataDir: dir, Client: func() (RefreshClient, error) { return svc, nil },
				Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
				TrustedKeys: func() []ed25519.PublicKey { return keys }, Now: func() time.Time { return local },
				OnTouchEvent: func(string) error { return nil }}
			res, _ := r.RefreshOnce(context.Background(), false, 0)
			if res.Outcome != RefreshOutcomePending || res.HoldStarts <= 0 {
				t.Fatalf("want a held renewal, got %+v", res)
			}
			local = local.Add(res.HoldStarts / 2)
			if _, err := Accept(dir, keys, svc.activate(), nil, "", local); err != nil {
				t.Fatal(err)
			}
			local = local.Add(behind + time.Second)
			if res, err := r.RefreshOnce(context.Background(), false, 0); res.Outcome == RefreshOutcomeRefused {
				t.Fatalf("refused: %v", err)
			}
			st, _, _ := ReadRefreshState(dir)
			if st.RefreshToken != svc.token {
				t.Fatal("the held renewal put back the rotated-away refresh token")
			}
			if v, ok := verifyLicense(readFile(dir, LicenseFile), keys); !ok || !valid(v.Status(local)) {
				t.Fatal("no valid license after the held renewal's start")
			}
		})
	}
}

// The order of the writes after the service's answer: the refresh token first, alone. The process
// is stopped (exit, no cleanup) right after each write an activation of an already activated
// server makes; after each stop, the stored token is the service's, the license on disk is valid at
// this clock, and the next renewal pass completes. The only moment that loses the token is before
// the first write: the reading of the answer itself (TestKillHelper with stop 0).
func TestEveryStopAfterTheAnswerKeepsTheNewestToken(t *testing.T) {
	if os.Getenv("OLV_KILL_HELPER") != "" {
		t.Skip("helper")
	}
	for _, behind := range []time.Duration{0, 3 * time.Minute, 2 * time.Hour, -80 * time.Hour} {
		for stop := 0; stop <= 4; stop++ {
			t.Run(fmt.Sprintf("%v/after write %d", behind, stop), func(t *testing.T) {
				pub, priv, _ := ed25519.GenerateKey(rand.Reader)
				now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
				dir, lic, _ := activatedServer(t, priv, now.Add(-13*time.Hour))
				out := runKillHelper(t, dir, priv, now, behind, stop)
				st, ok, err := ReadRefreshState(dir)
				if err != nil || !ok {
					t.Fatalf("state after the stop: %v %v\n%s", ok, err, out)
				}
				newToken := fmt.Sprintf("ort_%064x", 1)
				if stop == 0 {
					// Stopped before anything was written: the answer was read and lost with the process.
					if st.RefreshToken == newToken || readFile(dir, LicenseFile) != lic {
						t.Fatalf("a stop before the first write changed the files:\n%s", out)
					}
					return
				}
				if st.RefreshToken != newToken {
					t.Fatalf("stopped after write %d: the stored token is …%s, not the rotated one\n%s", stop, st.RefreshToken[len(st.RefreshToken)-4:], out)
				}
				v, ok := verifyLicense(readFile(dir, LicenseFile), []ed25519.PublicKey{pub})
				if !ok || !valid(v.Status(now)) {
					t.Fatalf("stopped after write %d: no valid license on disk\n%s", stop, out)
				}
			})
		}
	}
}

// runKillHelper runs this test binary as a separate process that answers an activation (rotated
// token, its clock `behind`) into dir and exits with no cleanup right after write number stop.
func runKillHelper(t *testing.T, dir string, priv ed25519.PrivateKey, now time.Time, behind time.Duration, stop int) string {
	t.Helper()
	cmd := execTestHelper(t, "TestKillHelper",
		"OLV_KILL_HELPER=1", "OLV_KILL_DIR="+dir, "OLV_KILL_STOP="+fmt.Sprint(stop),
		"OLV_KILL_NOW="+now.Format(time.RFC3339), "OLV_KILL_BEHIND="+behind.String(),
		"OLV_KILL_PRIV="+fmt.Sprintf("%x", []byte(priv)))
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func TestKillHelper(t *testing.T) {
	if os.Getenv("OLV_KILL_HELPER") == "" {
		return
	}
	var privBytes []byte
	if _, err := fmt.Sscanf(os.Getenv("OLV_KILL_PRIV"), "%x", &privBytes); err != nil {
		t.Fatal(err)
	}
	priv := ed25519.PrivateKey(privBytes)
	pub := priv.Public().(ed25519.PublicKey)
	now, _ := time.Parse(time.RFC3339, os.Getenv("OLV_KILL_NOW"))
	behind, _ := time.ParseDuration(os.Getenv("OLV_KILL_BEHIND"))
	var stop int
	_, _ = fmt.Sscan(os.Getenv("OLV_KILL_STOP"), &stop)
	writes := 0
	afterWrite = func(name string) {
		writes++
		fmt.Printf("write %d: %s\n", writes, name)
		if writes == stop {
			os.Exit(9)
		}
	}
	if stop == 0 {
		os.Exit(9) // the answer is read; nothing written yet
	}
	local := now
	svc := &clockService{t: t, priv: priv, inst: "inst_0123456789abcdef01234567", ahead: behind, local: &local}
	acc, err := Accept(os.Getenv("OLV_KILL_DIR"), []ed25519.PublicKey{pub}, svc.activate(), nil, "", now)
	fmt.Printf("accepted: %s %v (%d writes)\n", acc.Outcome, err, writes)
	os.Exit(0)
}

// Two processes write the key activation's state at once (the engine and `olivares activate` are two
// processes): each reads, changes and writes under the activation's lock, so no change is lost.
func TestTwoProcessesWriteTheStateAtOnce(t *testing.T) {
	if os.Getenv("OLV_WRITER_HELPER") != "" {
		t.Skip("helper")
	}
	dir := t.TempDir()
	if err := WriteRefreshState(dir, &RefreshState{InstanceID: "inst_0123456789abcdef01234567", RefreshToken: "ort_0", State: StateActive}); err != nil {
		t.Fatal(err)
	}
	const procs, each = 4, 40
	var cmds []*execCmd
	for i := 0; i < procs; i++ {
		c := execTestHelper(t, "TestWriterHelper", "OLV_WRITER_HELPER=1", "OLV_WRITER_DIR="+dir, fmt.Sprintf("OLV_WRITER_N=%d", each))
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Fatalf("writer: %v", err)
		}
	}
	st, _, err := ReadRefreshState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("ort_%d", procs*each); st.RefreshToken != want {
		t.Fatalf("after %d writes in %d processes the counter is %s, want %s: a write was lost", procs*each, procs, st.RefreshToken, want)
	}
}

func TestWriterHelper(t *testing.T) {
	if os.Getenv("OLV_WRITER_HELPER") == "" {
		return
	}
	var n int
	_, _ = fmt.Sscan(os.Getenv("OLV_WRITER_N"), &n)
	for i := 0; i < n; i++ {
		if err := Update(os.Getenv("OLV_WRITER_DIR"), func(tx *Tx) error {
			next := *tx.State
			var k int
			_, _ = fmt.Sscanf(next.RefreshToken, "ort_%d", &k)
			next.RefreshToken = fmt.Sprintf("ort_%d", k+1)
			time.Sleep(time.Millisecond) // widen the window between the read and the write
			return tx.WriteState(&next)
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// A write keeps the file's mode, and each file of the activation is replaced whole.
func TestTheActivationFilesKeepTheirMode(t *testing.T) {
	dir := t.TempDir()
	if err := Update(dir, func(tx *Tx) error {
		if err := tx.WriteState(&RefreshState{InstanceID: "inst_0123456789abcdef01234567", RefreshToken: "ort_1", State: StateActive}); err != nil {
			return err
		}
		if err := tx.WriteLicense("lic"); err != nil {
			return err
		}
		return tx.WriteChannelCredential("och2.x.y")
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{RefreshStateFile, LicenseFile, ChannelCredentialFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v mode %v, want 0600", name, err, info.Mode().Perm())
		}
	}
	info, err := os.Stat(filepath.Join(dir, ActivationLockFile))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("lock file: %v %v, want 0644 so that the engine's account and root both open it", err, info)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 4 {
		t.Fatalf("the data directory holds %d entries (a temporary file left behind?)", len(entries))
	}
}
