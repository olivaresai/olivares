// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// silentKMS is an off-box key whose service does not give its public half.
type silentKMS struct{ *recoveryTestKMS }

func (silentKMS) PublicKey(context.Context) ([]byte, error) {
	return nil, errors.New("key service unreachable")
}

// TestARetiredAuditKeyIsJudgedByTheOffBoxKey: only the off-box key retires a signing key. One
// that says it did not sign the transition leaves the server free to start, with a warning;
// one that cannot answer does not, and the refusal says the entry was not checked.
func TestARetiredAuditKeyIsJudgedByTheOffBoxKey(t *testing.T) {
	ctx := context.Background()
	genuine, stranger := newRecoveryTestKMS(t), newRecoveryTestKMS(t) // one name, two keys
	successor := newRecoveryTestKMS(t)
	successor.keyID = "test-kms://its-successor"

	for name, tc := range map[string]struct {
		signedBy   *recoveryTestKMS    // who signed the transition in the ledger
		configured audit.CheckpointKey // the off-box signer of this start, nil for none
		starts     bool
		says       string // in the refusal, or in the log when it starts
		checked    bool   // the refusal rests on a signature that was checked
	}{
		"the off-box key signed it":                {signedBy: genuine, configured: genuine, checked: true},
		"it names the off-box key, which did not":  {signedBy: stranger, configured: genuine, starts: true, says: "does not verify"},
		"the key service does not answer":          {signedBy: genuine, configured: silentKMS{genuine}, says: "key service unreachable"},
		"another off-box key is configured now":    {signedBy: genuine, configured: successor, says: "test-kms://audit-recovery"},
		"no off-box signer is configured any more": {signedBy: genuine, says: "OLIVARES_LEDGER_SIGNER"},
	} {
		t.Run(name, func(t *testing.T) {
			st := ledgerInMemory(t)
			_, inUse, _ := ed25519.GenerateKey(nil)
			_, next, _ := ed25519.GenerateKey(nil)
			retireAuditKeyIn(t, st, model.SystemTenantID, tc.signedBy, inUse, next)

			var opts []audit.Option
			if tc.configured != nil {
				opts = append(opts, audit.WithCheckpointKey(tc.configured))
			}
			signer, err := audit.NewSigner(inUse, opts...)
			if err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			err = refuseRetiredAuditKey(ctx, st, signer, custodyModeMinted, "/var/lib/olivares", slog.New(slog.NewTextHandler(&log, nil)))
			if tc.starts {
				if err != nil {
					t.Fatalf("refused over a transition its off-box key did not sign: %v", err)
				}
				if !strings.Contains(log.String(), tc.says) {
					t.Fatalf("the log does not say %q: %s", tc.says, log.String())
				}
				return
			}
			if got := exitcode.From(err); err == nil || got != exitcode.Refused {
				t.Fatalf("a start with the retired key = %v (exit %d), want Refused (%d)", err, got, exitcode.Refused)
			}
			if !strings.Contains(err.Error(), tc.says) || !strings.Contains(err.Error(), "/var/lib/olivares/audit-signing.key") {
				t.Fatalf("the refusal does not say %q and where the key goes: %v", tc.says, err)
			}
			if checked := !strings.Contains(err.Error(), "could not be checked"); checked != tc.checked {
				t.Fatalf("the refusal says the signature was checked = %v, want %v: %v", checked, tc.checked, err)
			}
		})
	}
}

// TestAKeyIsRetiredOnlyOnceInALedger: the key that took the place of a retired one is lost, and
// another is made from the old sealed envelope. A transition that names the retired key again
// would leave the ledger with two boundaries for it, and `olivares audit verify` failing for good.
func TestAKeyIsRetiredOnlyOnceInALedger(t *testing.T) {
	ctx := context.Background()
	genuine, stranger := newRecoveryTestKMS(t), newRecoveryTestKMS(t) // one name, two keys
	offBox := audit.NewCheckpointVerifier()
	if err := offBox.AddCheckpointKey(ctx, genuine); err != nil {
		t.Fatal(err)
	}
	_, retired, _ := ed25519.GenerateKey(nil)
	_, lost, _ := ed25519.GenerateKey(nil)
	_, next, _ := ed25519.GenerateKey(nil)

	for name, tc := range map[string]struct {
		signedBy       *recoveryTestKMS // who signed the transition in the ledger
		prior, current ed25519.PrivateKey
		refused        bool
	}{
		"the retired key again":             {signedBy: genuine, prior: retired, current: next, refused: true},
		"the same transition again":         {signedBy: genuine, prior: retired, current: lost},
		"the key that was lost":             {signedBy: genuine, prior: lost, current: next},
		"the off-box key did not retire it": {signedBy: stranger, prior: retired, current: next},
	} {
		t.Run(name, func(t *testing.T) {
			st := ledgerInMemory(t)
			retireAuditKeyIn(t, st, model.SystemTenantID, tc.signedBy, retired, lost)
			var err error
			if verr := st.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
				err = refuseSecondBoundary(ctx, sc.Audit(), offBox, tc.prior.Public().(ed25519.PublicKey), tc.current.Public().(ed25519.PublicKey))
				return nil
			}); verr != nil {
				t.Fatal(verr)
			}
			if !tc.refused {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("a second boundary for the retired key would be recorded")
			}
			for _, want := range []string{audit.KeyFingerprint(lost.Public().(ed25519.PublicKey)), "--prior-pubkey"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q: %v", want, err)
				}
			}
		})
	}
}

// ledgerInMemory is a store whose installation ledger exists.
func ledgerInMemory(t *testing.T) store.Store {
	t.Helper()
	st, err := coreengine.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		_, err := sys.EnsureSystemTenant(context.Background())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return st
}
