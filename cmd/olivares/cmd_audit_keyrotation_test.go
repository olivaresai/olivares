// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestAKeyTransitionCostsNoEntry: a boundary is permanent and gives every entry before it to the
// keys retired by then. Each ledger here is what a rotation leaves when it goes as the runbook
// says, and when it does not. Whatever the transition answers, every entry still verifies.
func TestAKeyTransitionCostsNoEntry(t *testing.T) {
	ctx := context.Background()
	offBoxKey := newRecoveryTestKMS(t)
	offBox := audit.NewCheckpointVerifier()
	if err := offBox.AddCheckpointKey(ctx, offBoxKey); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		// entries is the ledger: the key that signed each entry, and | for a transition on
		// record from the key before it to the key after it.
		entries string
		// retired are the keys this installation knows it retired, oldest first; the
		// transition retires prior in favor of current.
		retired, prior, current string
		skips, refuses          string // what it says when it records nothing
		pins                    string // the ranges a refusal gives to the keys
	}{
		"the new key signed nothing yet": {
			entries: "aaa", retired: "a", prior: "a", current: "b",
		},
		"the rotation before this one is on record": {
			entries: "aa|bb", retired: "ab", prior: "b", current: "c",
		},
		"the rotation before this one was never recorded": {
			entries: "aabb", retired: "ab", prior: "b", current: "c",
		},
		"this rotation is on record": {
			entries: "aa|bb", retired: "a", prior: "a", current: "b",
		},
		"the server already ran with the new key": {
			entries: "aaabb", retired: "a", prior: "a", current: "b",
			refuses: "a later key signed 2 of the entries", pins: "a@3 b",
		},
		"the server ran with the new key, and with the old one again": {
			entries: "aabaa", retired: "a", prior: "a", current: "b",
			refuses: "a later key signed 1 of the entries",
		},
		"an organization created after the rotation": {
			entries: "bbb", retired: "a", prior: "a", current: "b",
			skips: "the retired key signed nothing in this ledger",
		},
		"an older key, which the boundary of the next one already holds": {
			entries: "aabb|c", retired: "ab", prior: "a", current: "c",
			skips: "already holds the retired key to entry 4",
		},
		"an older key, with entries of the next one after it": {
			entries: "aabb", retired: "ab", prior: "a", current: "c",
			refuses: "a later key signed 2 of the entries", pins: "a@2 b c",
		},
	} {
		t.Run(name, func(t *testing.T) {
			private := map[string]ed25519.PrivateKey{}
			signers := map[string]*audit.Signer{}
			names := map[string]string{} // by fingerprint
			for _, k := range []string{"a", "b", "c"} {
				_, key, err := ed25519.GenerateKey(nil)
				if err != nil {
					t.Fatal(err)
				}
				private[k], names[audit.KeyFingerprint(key.Public().(ed25519.PublicKey))] = key, k
				if signers[k], err = audit.NewSigner(key); err != nil {
					t.Fatal(err)
				}
			}
			public := func(k string) ed25519.PublicKey { return private[k].Public().(ed25519.PublicKey) }

			inUse := tc.entries[:1]
			st, err := coreengine.Open(ctx, store.Config{
				Engine: store.EngineSQLite, DSN: ":memory:",
				SignEvent: func(tenant string, seq int64, hash []byte) []byte { return signers[inUse].SignEvent(tenant, seq, hash) },
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			var tenant model.TenantID
			if err := st.System(ctx, func(sys store.SystemScope) error {
				if _, err := sys.EnsureSystemTenant(ctx); err != nil {
					return err
				}
				org, err := sys.CreateOrg(ctx, model.Org{Name: "Rotated", Slug: "rotated", Status: model.StatusActive})
				tenant = org.TenantID
				return err
			}); err != nil {
				t.Fatal(err)
			}
			// sign appends one entry with key k; the organization's first entry is its creation.
			sign := func(k string) {
				t.Helper()
				inUse = k
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					_, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "user:x", ActorKind: "user", Action: "agent.create", TargetKind: "core.agent"})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			for i := 1; i < len(tc.entries); i++ {
				if k := tc.entries[i : i+1]; k != "|" {
					sign(k)
					continue
				}
				retireAuditKeyIn(t, st, tenant, offBoxKey, private[tc.entries[i-1:i]], private[tc.entries[i+1:i+2]])
			}
			var retired []ed25519.PublicKey
			for _, k := range strings.Split(tc.retired, "") {
				retired = append(retired, public(k))
			}

			var skip string
			var refusal error
			if err := st.Custody(ctx, tenant, func(sc store.CustodyScope) error {
				tail, _, err := sc.Audit().Head(ctx)
				if err != nil {
					return err
				}
				skip, refusal = checkBoundaryAtTail(ctx, sc.Audit(), offBox, tenant, retired, public(tc.prior), public(tc.current), tail.Seq)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.refuses != "":
				if refusal == nil || !strings.Contains(refusal.Error(), tc.refuses) || !strings.Contains(refusal.Error(), "No boundary was recorded") {
					t.Fatalf("the transition answers %v, want a refusal that says %q", refusal, tc.refuses)
				}
			case tc.skips != "":
				if refusal != nil || !strings.Contains(skip, tc.skips) {
					t.Fatalf("the transition answers %q, %v, want it to skip the ledger: %q", skip, refusal, tc.skips)
				}
			case refusal != nil || skip != "":
				t.Fatalf("the transition records no boundary: %q, %v", skip, refusal)
			default:
				retireAuditKeyIn(t, st, tenant, offBoxKey, private[tc.prior], private[tc.current])
			}

			verify := func(keys []audit.FencedKey) (rep audit.EventSigReport) {
				t.Helper()
				if err := st.View(ctx, tenant, func(sc store.Scope) error {
					var err error
					rep, err = audit.VerifyEventsFenced(ctx, sc.Audit(), 1, keys)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return rep
			}
			// The ranges `olivares audit verify` gives to the keys of this installation.
			ranges := func() []audit.FencedKey {
				t.Helper()
				var fences map[string]int64
				if err := st.View(ctx, tenant, func(sc store.Scope) error {
					var err error
					fences, err = audit.LocateKeyFences(ctx, sc.Audit(), offBox)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return append(audit.FenceGenerations(retired, fences), audit.FencedKey{Key: public(tc.current)})
			}
			if rep := verify(ranges()); !rep.OK {
				t.Fatalf("after the transition the ledger no longer verifies: %+v", rep)
			}
			if tc.refuses == "" {
				if tc.skips == "" {
					// A boundary holds every key retired by then, the unrecorded ones too.
					sign(tc.retired[:1])
					if rep := verify(ranges()); rep.OK {
						t.Fatal("an entry that a retired key signed after the boundary verifies")
					}
				}
				return
			}

			var pins []audit.FencedKey
			var printed []string
			words := strings.Fields(refusal.Error())
			for i, word := range words {
				if word != "--event-pubkey" || i+1 == len(words) {
					continue
				}
				pin, err := parseEventPubKeySpec(words[i+1])
				if err != nil {
					t.Fatalf("`olivares audit verify` does not accept the printed pin: %v", err)
				}
				pins = append(pins, pin)
				text := names[audit.KeyFingerprint(pin.Key)]
				if pin.LastSeq > 0 {
					text += fmt.Sprintf("@%d", pin.LastSeq)
				}
				printed = append(printed, text)
			}
			if got := strings.Join(printed, " "); got != tc.pins {
				t.Fatalf("the refusal pins %q, want %q: %v", got, tc.pins, refusal)
			}
			if tc.pins != "" {
				if rep := verify(pins); !rep.OK {
					t.Fatalf("the ledger does not verify with the printed pins: %+v", rep)
				}
			}
		})
	}
}

// TestAKeyTransitionBesideAServingEngineIsRefused: an engine signs with the key it read when it
// started, so one that still serves would go on with the retired key after the boundary.
func TestAKeyTransitionBesideAServingEngineIsRefused(t *testing.T) {
	asEdition(t, "enterprise")
	t.Setenv(envLedgerSigner, "")
	dir := initialisedDataDir(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	if err := writeConsoleState(dir, consoleState{
		Version: consoleStateVersion, BootedAt: time.Now().UTC(),
		Browse: "https://" + listener.Addr().String(), Listen: listener.Addr().String(),
	}); err != nil {
		t.Fatal(err)
	}

	transition := func() error {
		t.Helper()
		_, _, err := execRootOwnProcess(t, "audit", "key-transition", "--data-dir", dir, "--yes")
		return err
	}
	err = transition()
	if got := exitcode.From(err); err == nil || got != exitcode.Conflict {
		t.Fatalf("a transition beside a serving engine = %v (exit %d), want exit %d", err, got, exitcode.Conflict)
	}
	for _, want := range []string{listener.Addr().String(), "retired key", "nothing was recorded"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	_ = listener.Close()
	if err := transition(); err == nil || !strings.Contains(err.Error(), "requires an off-box checkpoint signer") {
		t.Fatalf("a transition once the engine stopped = %v, want it to go on to the off-box signer", err)
	}
}

// TestAKeyTransitionOnAHalfWrittenRestoreIsRefused: a boundary is permanent, and the ledger of a
// restore that stopped part way may be the wrong one. The offline boot the command runs on lets
// such a data directory through, for the restore that finishes it.
func TestAKeyTransitionOnAHalfWrittenRestoreIsRefused(t *testing.T) {
	asEdition(t, "enterprise")
	t.Setenv(envLedgerSigner, "")
	dir := initialisedDataDir(t)
	entries := ledgerEntryCount(t, dir)
	if err := dr.MarkRestoreInProgress(dir, "estate.drbundle"); err != nil {
		t.Fatal(err)
	}
	transition := func() error {
		t.Helper()
		_, _, err := execRootOwnProcess(t, "audit", "key-transition", "--data-dir", dir, "--yes")
		return err
	}
	err := transition()
	if err == nil {
		t.Fatal("a transition on a half-written restore was not refused")
	}
	for _, want := range []string{"no boundary was recorded", dr.RestoreInProgressMarker, "olivares dr restore --force"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	if err := dr.ClearRestoreInProgress(dir); err != nil {
		t.Fatal(err)
	}
	if got := ledgerEntryCount(t, dir); got != entries {
		t.Errorf("the refused transition left %d entries in the ledger, want the %d of before", got, entries)
	}
	if err := transition(); err == nil || !strings.Contains(err.Error(), "requires an off-box checkpoint signer") {
		t.Fatalf("a transition once the restore finished = %v, want it to go on to the off-box signer", err)
	}
}
