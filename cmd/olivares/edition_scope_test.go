// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// scopeHolder is a live holder over a license really signed for licensee, or over no
// license when licensee is empty.
func scopeHolder(t *testing.T, licensee string) *licenseHolder {
	t.Helper()
	pub, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	clock := func() time.Time { return now }
	if licensee == "" {
		return newLicenseHolder(pub, licenseSource{}, clock, discardLogger())
	}
	blob, err := license.Sign(license.Claims{Licensee: licensee, Serial: "scope-" + licensee,
		IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}, signer)
	if err != nil {
		t.Fatal(err)
	}
	return newLicenseHolder(pub, licenseSource{Blob: blob, Kind: licenseSourceDataDir}, clock, discardLogger())
}

// engineBinding is a seat policy that names its engine, as an edition's binding of one
// engine's license carries what it keeps for that engine.
type engineBinding struct {
	auth.SeatPolicy
	engine string
}

// scopeLicensee is what a gate that decides from the scope finds: the licensee of the
// valid license the scope holds, or "" for none.
func scopeLicensee(s *editionScope) string {
	holder, _, ok := s.license()
	if !ok {
		return ""
	}
	claims, valid := holder.claims()
	if !valid {
		return ""
	}
	return claims.Licensee
}

// Two engines' scopes in one process each hold their own license: a licensed engine's
// claims never reach an unlicensed one, nor the reverse, and ending one scope leaves the
// other as it was. A scope reads as no license before its engine publishes it, once its
// engine has closed, and where no engine was booted.
func TestEachEngineScopeHoldsItsOwnLicense(t *testing.T) {
	var noEngine *editionScope
	if got := scopeLicensee(noEngine); got != "" || noEngine.seatPolicy() != nil || noEngine.Close() != nil {
		t.Fatalf("a composition with no engine reads licensee %q", got)
	}
	licensed, unlicensed := new(editionScope), new(editionScope)
	if got := scopeLicensee(licensed); got != "" {
		t.Fatalf("a scope its engine has not published reads licensee %q", got)
	}
	licensed.publish(scopeHolder(t, "engine-a"), nil)
	unlicensed.publish(scopeHolder(t, ""), nil)
	bindingA := &engineBinding{SeatPolicy: auth.NewCommunitySeatPolicy(), engine: "engine-a"}
	bindingB := &engineBinding{SeatPolicy: auth.NewCommunitySeatPolicy(), engine: "unlicensed"}
	licensed.bind(bindingA)
	unlicensed.bind(bindingB)
	if licensed.seatPolicy() != bindingA || unlicensed.seatPolicy() != bindingB {
		t.Fatalf("the scopes of %s and %s answer each other's binding", bindingA.engine, bindingB.engine)
	}
	if got := scopeLicensee(licensed); got != "engine-a" {
		t.Fatalf("the licensed engine reads licensee %q, want engine-a", got)
	}
	if got := scopeLicensee(unlicensed); got != "" {
		t.Fatalf("the unlicensed engine reads licensee %q beside a licensed one, want none", got)
	}

	for range 2 {
		if err := licensed.Close(); err != nil {
			t.Fatal(err)
		}
	}
	licensed.publish(scopeHolder(t, "engine-a"), nil)
	licensed.bind(bindingA)
	if got := scopeLicensee(licensed); got != "" || licensed.seatPolicy() != nil {
		t.Fatalf("a closed engine's scope reads licensee %q and binding %v", got, licensed.seatPolicy())
	}
	if _, _, ok := unlicensed.license(); !ok || unlicensed.seatPolicy() != bindingB {
		t.Fatal("ending one engine's scope ended the other's")
	}
	other := new(editionScope)
	other.publish(scopeHolder(t, "engine-b"), nil)
	if got := scopeLicensee(other); got != "engine-b" {
		t.Fatalf("an engine booted after another closed reads licensee %q, want engine-b", got)
	}
}

// Each engine owns its scope: two engines open at once in one process hand the edition seams
// each their own scope, holding that engine's own live license holder (the one `license install`
// applies to), and the license port that engine's license: to a build that binds per engine
// (scopedSeatPolicy) the scope itself, to any other (seatPolicy) the same holder and its CRL
// view. Boot calls one port per engine, records the policy it returns in the engine's scope,
// and closing one engine ends its scope alone.
func TestEachEngineHandsItsEditionItsOwnScope(t *testing.T) {
	for _, scoped := range []bool{true, false} {
		name := "holder port"
		if scoped {
			name = "scoped port"
		}
		t.Run(name, func(t *testing.T) {
			previous := thisEdition
			t.Cleanup(func() { thisEdition = previous })
			// The policies the port built, by the holder it was handed. They are plain policies:
			// the test reads the wiring, not an edition's binding.
			calls := 0
			policies := map[*licenseHolder]auth.SeatPolicy{}
			build := func(holder *licenseHolder) auth.SeatPolicy {
				calls++
				policies[holder] = &engineBinding{SeatPolicy: auth.NewCommunitySeatPolicy(), engine: strconv.Itoa(calls)}
				return policies[holder]
			}
			thisEdition.seatPolicy = func(holder *licenseHolder, crl crlViewFunc) auth.SeatPolicy {
				if scoped {
					t.Error("boot called the holder port of a build that binds per engine")
				}
				if crl == nil {
					t.Error("boot handed the holder port no CRL view")
				}
				return build(holder)
			}
			thisEdition.scopedSeatPolicy = nil
			reached := map[*licenseHolder]*editionScope{}
			if scoped {
				thisEdition.scopedSeatPolicy = func(scope *editionScope) auth.SeatPolicy {
					holder, crl, ok := scope.license()
					if !ok || crl == nil {
						t.Error("boot handed the scoped port a scope it had not published")
					}
					reached[holder] = scope
					return build(holder)
				}
			}
			var bound []*editionScope
			thisEdition.bindModuleDependencies = func(_ context.Context, cfg EditionConfig, _ []api.Module, _ EditionDependencies, _ *slog.Logger) ([]io.Closer, error) {
				bound = append(bound, cfg.Scope)
				return nil, nil
			}
			var engines []*engine
			closed := []bool{false, false}
			for i := range 2 {
				eng, err := boot(context.Background(), bootConfig{
					DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: discardLogger(),
				})
				if err != nil {
					t.Fatalf("boot %d: %v", i, err)
				}
				t.Cleanup(func() {
					if !closed[i] {
						_ = eng.Close()
					}
				})
				engines = append(engines, eng)
			}
			if calls != 2 || len(bound) != 2 {
				t.Fatalf("two engines reached the license port %d times and bound their modules %d times, want 2 and 2", calls, len(bound))
			}
			for i, eng := range engines {
				scope := eng.editionConfig.Scope
				holder, _, ok := scope.license()
				if !ok || eng.licenseService == nil || holder != eng.licenseService.holder {
					t.Fatalf("engine %d's scope holds holder %p (published %v), want the engine's own live holder", i, holder, ok)
				}
				if policies[holder] == nil || scope.seatPolicy() != policies[holder] {
					t.Errorf("engine %d's scope binds %v, want the policy the port built from the engine's own holder", i, scope.seatPolicy())
				}
				if scoped && reached[holder] != scope {
					t.Errorf("engine %d's license reached the scoped port in another scope than the engine's", i)
				}
				if bound[i] != scope {
					t.Errorf("engine %d's modules were bound with another scope than the engine's", i)
				}
			}
			first, second := engines[0], engines[1]
			if first.editionConfig.Scope == second.editionConfig.Scope {
				t.Fatal("two engines open at once share one scope")
			}
			closed[0] = true
			if err := first.Close(); err != nil {
				t.Fatalf("close the first engine: %v", err)
			}
			if _, _, ok := first.editionConfig.Scope.license(); ok || first.editionConfig.Scope.seatPolicy() != nil {
				t.Fatal("a closed engine's scope still reads a license or a binding")
			}
			if holder, _, ok := second.editionConfig.Scope.license(); !ok || holder != second.licenseService.holder {
				t.Fatal("closing one engine ended the other engine's scope")
			}
		})
	}
}
