// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

// Package residency is, in the Community build, single-region only. Data
// residency (EDITIONS A11) is Business: pinning a tenant to a region and running
// a region-scoped instance. The Community build holds no registry, so no tenant is
// ever pinned (the first organization is pinned only by an enforcing registry, and
// the organization routes that set a region answer organizations_unavailable), and
// Guard returns the store unchanged, exactly as a Business instance does without
// --region. A --region or --known-regions given to this build refuses the boot.
// InferenceGeoCompatible stays: it judges a pin a store may already carry.
package residency

import (
	"errors"
	"log/slog"

	"github.com/olivaresai/olivares/core/store"
)

// ErrResidencyRequiresBusiness refuses a residency configuration in the Community
// build: it names the edition that holds data residency.
var ErrResidencyRequiresBusiness = errors.New("residency: --region and --known-regions are part of Olivares AI Business; this Community build serves a single region, so remove them to start")

// Registry is the Community build's: it never exists. NewRegistry answers nil and a
// nil *Registry is single-region mode, as in the licensed build without --region.
type Registry struct{}

// NewRegistry refuses any region configuration and otherwise answers (nil, nil),
// single-region mode.
func NewRegistry(home string, known []string) (*Registry, error) {
	if Normalize(home) != "" || hasNonEmpty(known) {
		return nil, ErrResidencyRequiresBusiness
	}
	return nil, nil
}

// Home is "": no home region.
func (*Registry) Home() Region { return "" }

// Enforces is false: residency is never enforced, every tenant is served.
func (*Registry) Enforces() bool { return false }

// IsKnown is false: no region is configured.
func (*Registry) IsKnown(Region) bool { return false }

// Known is empty.
func (*Registry) Known() []Region { return nil }

// Serves is true for every pin, as single-region mode answers.
func (*Registry) Serves(string) bool { return true }

// ValidatePin accepts only an unpinned tenant: pinning is Business.
func (*Registry) ValidatePin(pin string) error {
	if Normalize(pin) == "" {
		return nil
	}
	return ErrResidencyRequiresBusiness
}

// Guard returns inner unchanged: with no registry nothing is enforced, as the
// licensed build's Guard answers in single-region mode.
func Guard(inner store.Store, _ *Registry, _ *slog.Logger) store.Store { return inner }
