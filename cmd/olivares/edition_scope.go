// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"sync"

	"github.com/olivaresai/olivares/core/auth"
)

// editionScope is one engine's hold on its license: the live holder and the revocation view
// its boot resolved, and the seat policy the license port bound from them, for the edition to
// decide from. Boot makes one per engine before it builds anything (bootState.scope), so a
// gate built then keeps the scope and reads it at each decision; publishLicense fills it
// before any phase decides from the license, hands it to the scoped license port when the
// build fills one (editionPorts.scopedSeatPolicy) and records the policy either port returns;
// every seam that receives the engine's EditionConfig receives it too. The engine's close
// ends it after its edition resources, and a failed boot ends it after them as well.
//
// It belongs to its engine, never to the process: tests, `dr drill` and a promotion pair
// boot several engines in one process, and each holds its own license, revocation view and
// binding, so one engine's license never decides for another. Community publishes it and
// reads nothing from it.
type editionScope struct {
	mu      sync.RWMutex
	holder  *licenseHolder
	crl     crlViewFunc
	binding auth.SeatPolicy
	ended   bool
}

// publish gives the scope its engine's license: the live holder (a renewal installed later
// is read through it) and the revocation view. Boot calls it once, in publishLicense.
func (s *editionScope) publish(holder *licenseHolder, crl crlViewFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.holder, s.crl = holder, crl
	}
}

// bind records the seat policy the license port built for the engine: the edition's own
// binding of the engine's license, holding what the edition keeps for this engine. Boot calls
// it once, in publishLicense, right after the port returns.
func (s *editionScope) bind(policy auth.SeatPolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.binding = policy
	}
}

// license answers the engine's live license holder and revocation view. ok is false (no
// license, so a gate that reads it refuses) before publishLicense, after the engine closed,
// and for a nil scope: a composition that boots no engine holds none. A published holder
// still answers for itself whether it holds a valid license.
func (s *editionScope) license() (holder *licenseHolder, crl crlViewFunc, ok bool) {
	if s == nil {
		return nil, nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.ended || s.holder == nil {
		return nil, nil, false
	}
	return s.holder, s.crl, true
}

// seatPolicy answers the binding the license port built for this engine, which the edition
// reads as its own type; nil before publishLicense bound it, after the engine closed, and for
// a nil scope.
func (s *editionScope) seatPolicy() auth.SeatPolicy {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.ended {
		return nil
	}
	return s.binding
}

// Close ends the scope with its engine: from then on it reads as no license and no binding.
// It is idempotent, and a nil scope has nothing to end.
func (s *editionScope) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended, s.holder, s.crl, s.binding = true, nil, nil, nil
	return nil
}
