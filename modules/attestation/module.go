// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package attestation is the proof of origin of the running binary, in every edition,
// read at GET /v1/m/observability/attestation: measured facts about the running binary
// (ldflags build metadata, debug.ReadBuildInfo, FIPS 140-3 mode, a self-SHA256 of the
// executable), the measured release state and the DECLARED-only release pipeline.
//
// V9 is in every edition, and the rest of observability is Engineer's (V12). So the read
// lives here, in a package every edition carries, and not in modules/observability, which
// the Community export withholds. The observability module serves it in the licensed build
// (modules/observability api.go); the Community build mounts it under the same namespace
// (cmd/olivares observability_standin_noenterprise.go). Same address, same permission, same
// code.
package attestation

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Permission is the read's permission in every edition. It is an administrator's read
// (core/auth adminReadPerms).
const Permission auth.Permission = "observability:attestation:read"

// BuildInfo is the ldflags build metadata the composition root plumbs in
// (cmd/olivares/main.go:28-32 defines -X main.{version,commit,date}). The
// zero-value defaults mirror the ldflags defaults so an unplumbed module
// reports exactly what an unstamped binary would: dev/none/unknown — never a
// fabricated version.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// Option configures a Module at construction.
type Option func(*Module)

// WithClock overrides the module clock (tests inject a deterministic clock).
func WithClock(now func() time.Time) Option {
	return func(m *Module) {
		if now != nil {
			m.now = now
		}
	}
}

// WithBuildInfo plumbs the ldflags build metadata from the composition root
// (package main is the only place the -X vars exist). Empty fields keep the
// unstamped defaults rather than erasing them.
func WithBuildInfo(bi BuildInfo) Option {
	return func(m *Module) {
		if bi.Version != "" {
			m.build.Version = bi.Version
		}
		if bi.Commit != "" {
			m.build.Commit = bi.Commit
		}
		if bi.Date != "" {
			m.build.Date = bi.Date
		}
	}
}

// Module holds what the read measures once per process (the self-hash) and the build
// metadata it reports. It owns no store entities and runs nothing.
type Module struct {
	now   func() time.Time
	build BuildInfo

	// selfHash is computed at most once per process (the executable does not
	// change underneath a running binary; re-hashing per request would be waste).
	selfHashOnce sync.Once
	selfHash     string
	selfHashNote string

	// sbomSummary is computed at most once per process from debug.ReadBuildInfo.
	sbomOnce    sync.Once
	sbomSummary SBOMSummary

	// Optional hooks for GET /supply-chain. Nil keeps honest Community defaults.
	advisoryStatus      func(context.Context) AdvisorySummary
	supplyChainEnricher func(context.Context, model.TenantID) (*AISupplyChainSummary, error)
}

// New returns the read with the unstamped defaults, then opts.
func New(opts ...Option) *Module {
	m := &Module{now: time.Now, build: BuildInfo{Version: "dev", Commit: "none", Date: "unknown"}}
	for _, o := range opts {
		o(m)
	}
	return m
}

// Read is the handler of GET /attestation, as a module registers it under Permission.
func (m *Module) Read(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.handleAttestation(w, r, mc)
}

var writeJSON = api.WriteJSON

// rfc3339 formats t for the wire: RFC3339 UTC, with sub-second precision kept
// when present (RFC3339Nano trims trailing zeros, so whole seconds stay
// compact). The zero instant formats to "" so an omitempty field stays absent
// rather than claiming the epoch.
func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// isLowerHexLoose reports whether s is non-empty lowercase hex of any length
// (path-input validation; length is bounded by the caller).
func isLowerHexLoose(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// clampStr truncates s to AT MOST n runes including the ellipsis marker (never
// bytes, so a multibyte rune is never split) — the documented caps are real
// ceilings, not cap-plus-one.
func clampStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 1 {
		return ""
	}
	return string(r[:n-1]) + "…"
}
