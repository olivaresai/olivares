// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license/activation"
)

// Against the license service after its successor-wins rule (the stand-in's KeepsPredecessor
// mode): the renewal after a stored activation is the successor's first use, which retires the
// predecessor; after an answer not stored the predecessor renews, the server keeps renewing with
// it, and a second activation then leaves it with a token the service accepts; after an answer
// not received whole the predecessor renews and nothing says to activate again.
func TestARenewalAfterAnActivationAgainstTheSuccessorWinsService(t *testing.T) {
	for _, p := range activationPaths {
		t.Run(p.name+", answer stored", func(t *testing.T) {
			s, _, url := cutStandIn(t)
			s.Set(func(s *activationtest.Service) { s.KeepsPredecessor = true })
			dir := answersDataDir(t)
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			st1, _, _ := activation.ReadRefreshState(dir)
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("second activation: %v\n%s", err, out)
			}
			t2 := storedTokenTag(t, dir)
			if got := renewalTokens(s); len(got) != 2 || got[1] != t2 {
				t.Fatalf("renewals %v, want the second with the new token %s", got, t2)
			}
			// The pair is closed: the predecessor is refused from now on.
			fp, _ := activation.Fingerprint(func() (string, error) { return instanceFingerprintFile(dir) })
			_, err := activation.NewClient(url, "test").Refresh(context.Background(), activation.RefreshRequest{
				RefreshToken: st1.RefreshToken, InstanceID: st1.InstanceID, Fingerprint: fp})
			if refused, ok := err.(*activation.Refused); !ok || refused.Reason != "invalid_credential" || s.RetiredUses(st1.InstanceID) != 1 {
				t.Fatalf("a renewal with the predecessor after the successor's first use: %v (retired uses %d)", err, s.RetiredUses(st1.InstanceID))
			}
			renewsWithItsToken(t, dir)
		})
		t.Run(p.name+", answer not stored", func(t *testing.T) {
			s, _, _ := cutStandIn(t)
			s.Set(func(s *activationtest.Service) { s.KeepsPredecessor = true })
			dir := answersDataDir(t)
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			held := storedTokenTag(t, dir)
			notStored(t, dir)
			if _, err := p.activate(t, dir); err == nil {
				t.Fatal("an activation whose answer was not stored succeeded")
			}
			activateStep = func(context.Context, string) {}
			got := renewalTokens(s)
			if len(got) != 2 || got[1] != held {
				t.Fatalf("renewals %v, want the second with the token held, %s", got, held)
			}
			activationKept(t, dir, held)
			// The server keeps renewing with the predecessor.
			renewsWithItsToken(t, dir)
			if got := renewalTokens(s); len(got) != 3 || got[2] != held || storedTokenTag(t, dir) != held {
				t.Fatalf("renewals %v: the ordinary renewal did not renew with the token held, %s", got, held)
			}
			// A second activation after it leaves the server with a token the service accepts.
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("activation after: %v\n%s", err, out)
			}
			now := storedTokenTag(t, dir)
			renewsWithItsToken(t, dir)
			if got := renewalTokens(s); got[len(got)-1] != now {
				t.Fatalf("renewals %v: the last is not with the token stored, %s", got, now)
			}
		})
		t.Run(p.name+", answer not received whole", func(t *testing.T) {
			s, cut, _ := cutStandIn(t)
			s.Set(func(s *activationtest.Service) { s.KeepsPredecessor = true })
			dir := answersDataDir(t)
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			held := storedTokenTag(t, dir)
			cut.Store(true)
			out, err := p.activate(t, dir)
			cut.Store(false)
			if err == nil {
				t.Fatalf("a cut activation succeeded: %s", out)
			}
			if p.name == "olivares activate" {
				requireErr(t, err, exitcode.Server, out, "Could not reach", "Nothing was changed on this server")
			}
			if strings.Contains(strings.ToLower(err.Error()), "activate again") || strings.Contains(err.Error(), "may no longer renew") {
				t.Fatalf("the predecessor renews, and the activation says to activate again: %v", err)
			}
			if got := renewalTokens(s); len(got) != 2 || got[1] != held {
				t.Fatalf("renewals %v, want the second with the token held, %s", got, held)
			}
			activationKept(t, dir, held)
			renewsWithItsToken(t, dir)
		})
	}
}
