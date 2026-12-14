// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// activation.go is the OPEN, build-independent half of the enterprise
// activation pack: the governed ACTIVATION MANIFEST and its overlay onto
// osGetenv. The manifest is a small, generic {env → materialized-config-path}
// mapping written by `olivares enterprise enable <preset>` (the enterprise-only
// writer, cmd-overlay). Reading it needs no enterprise knowledge, so it lives
// here and the community binary can carry a manifest across an in-place upgrade
// — the same reason the license file is community-readable.
//
// The overlay is deliberately minimal: an add-on activated by a preset gets its
// config path supplied WHEN its OLIVARES_*_CONFIG env is unset. A real env value
// always wins (override / break-glass), and an add-on the preset STAGED but could
// not fully activate (it needs an operator secret) is recorded as "pending" and
// is NOT overlaid — so a bought-but-unconfigured control never silently pretends
// to run (the "stage + needs-input" contract).

const activationManifestFile = "enterprise-activation.json"

// ActivationState is an entry's lifecycle in the manifest.
const (
	// ActivationActive: the add-on is enabled and its materialized config is
	// overlaid onto its env var (the add-on runs on the next reload/restart).
	ActivationActive = "active"
	// ActivationPending: the preset staged a config TEMPLATE but the add-on needs
	// an operator secret before it can run; NOT overlaid until promoted to active.
	ActivationPending = "pending"
)

// ActivationEntry is one add-on's activation record.
type ActivationEntry struct {
	// Addon is the canonical add-on key (e.g. "reporting", "rtbf-depth").
	Addon string `json:"addon"`
	// Env is the OLIVARES_*_CONFIG variable the add-on is gated by.
	Env string `json:"env"`
	// Value is the materialized config path (or a literal like "true" for the
	// boolean-gated add-ons) supplied when the entry is active.
	Value string `json:"value"`
	// State is ActivationActive or ActivationPending.
	State string `json:"state"`
	// NeedsSecret marks that the staged config carries placeholders the operator
	// must fill (drives the console "needs input" surface).
	NeedsSecret bool `json:"needs_secret,omitempty"`
	// Reason is a human explanation for a pending entry (what to fill/review before
	// it activates). Empty for an active entry. Display-only.
	Reason string `json:"reason,omitempty"`
	// Source says who turned the add-on on when it was not an operator:
	// ActivationSourceLicense for an add-on the license turned on by itself (the
	// catalog's safe defaults on a licensed deployment that had decided nothing).
	// Empty is an operator's choice. It is cleared the moment an operator acts on the
	// add-on (enable names it, configure or promote changes it): from then on it is theirs.
	Source string `json:"source,omitempty"`
}

// ActivationSourceLicense marks an entry the license turned on by itself, with no operator
// input (the licensed defaults). Those entries are turned off when the license is released
// or ends (releaseLicensedDefaults): they were never the operator's choice, and a Community
// binary refuses to start over them.
const ActivationSourceLicense = "licensed-defaults"

// activationLicenseActor is who a manifest written by the licensed defaults names
// (UpdatedBy), and the actor of their audit event.
const activationLicenseActor = "system:licensed-defaults"

// fromLicense reports whether the license turned this entry on by itself.
func (e ActivationEntry) fromLicense() bool { return e.Source == ActivationSourceLicense }

// markLegacyLicenseEntries gives the entries of a manifest written before entries carried
// their Source (Olivares AI Business 1.0.0 to 1.0.2 candidates) the Source they had: a
// manifest the licensed defaults wrote and nothing changed since (its preset and its writer
// are still theirs) holds only what the license turned on. Any other manifest is left as it
// is, so an entry whose origin cannot be told stays the operator's: the Community start
// then refuses and names it, and nothing an operator chose is turned off on a guess.
func (m *ActivationManifest) markLegacyLicenseEntries() {
	if m == nil || m.Preset != ActivationSourceLicense || m.UpdatedBy != activationLicenseActor {
		return
	}
	for i := range m.Entries {
		if m.Entries[i].Source == "" {
			m.Entries[i].Source = ActivationSourceLicense
		}
	}
}

// ActivationManifest is the governed activation state: which add-ons a preset
// turned on, and where their config was materialized.
type ActivationManifest struct {
	Version string `json:"version"`
	Preset  string `json:"preset,omitempty"`
	// Modules is the customer-facing list (PRICING-CANON activation:
	// toggle per module, not only a preset name). Empty means "derive
	// from Entries".
	Modules   []string          `json:"modules,omitempty"`
	UpdatedAt string            `json:"updated_at,omitempty"`
	UpdatedBy string            `json:"updated_by,omitempty"`
	Entries   []ActivationEntry `json:"entries"`
}

// activationManifestVersion is the on-disk schema version.
const activationManifestVersion = "olivares.enterprise.activation.v1"

// activeOverlay returns the {env → value} overlay for the ACTIVE entries only.
func (m *ActivationManifest) activeOverlay() map[string]string {
	out := make(map[string]string, len(m.Entries))
	for _, e := range m.Entries {
		if e.overlaid() {
			out[e.Env] = e.Value
		}
	}
	return out
}

// overlaid reports whether the entry is active with a config to overlay: the
// add-on runs.
func (e ActivationEntry) overlaid() bool {
	return e.State == ActivationActive && e.Env != "" && e.Value != ""
}

// ActivationManifestPath returns the manifest path within a data dir.
func ActivationManifestPath(dataDir string) string {
	return filepath.Join(dataDir, activationManifestFile)
}

// LoadActivationManifest reads the manifest from dataDir. A missing file is not
// an error — it yields an empty manifest (nothing activated).
func LoadActivationManifest(dataDir string) (*ActivationManifest, error) {
	b, err := os.ReadFile(ActivationManifestPath(dataDir))
	if err != nil {
		if os.IsNotExist(err) {
			return &ActivationManifest{Version: activationManifestVersion}, nil
		}
		return nil, err
	}
	var m ActivationManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Version == "" {
		m.Version = activationManifestVersion
	}
	m.markLegacyLicenseEntries()
	return &m, nil
}

// ErrModuleNotPurchased is the deny-closed miss: the customer asked to
// activate a module that is not in the purchased set.
var ErrModuleNotPurchased = errors.New("activation refused: module is not in the purchased set")

// RequestedModules is the list the customer asked to turn on: Modules if
// set, otherwise every Entry.Addon. A preset name alone is not a module.
func (m *ActivationManifest) RequestedModules() []string {
	if m == nil {
		return nil
	}
	if len(m.Modules) > 0 {
		out := make([]string, 0, len(m.Modules))
		for _, id := range m.Modules {
			if n := normalizeAddonKey(id); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	out := make([]string, 0, len(m.Entries))
	for _, e := range m.Entries {
		if n := normalizeAddonKey(e.Addon); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// AdmitActivationModules is the entry point PRICING-CANON A.2 requires:
// it accepts a MODULE LIST (not a preset) and refuses anything not owned.
// An empty owned set is not a grant: any requested name is refused.
func AdmitActivationModules(owned, requested []string) error {
	want := make([]string, 0, len(requested))
	for _, id := range requested {
		if n := normalizeAddonKey(id); n != "" {
			want = append(want, n)
		}
	}
	if len(want) == 0 {
		return nil
	}
	have := make(map[string]struct{}, len(owned))
	for _, id := range owned {
		if n := normalizeAddonKey(id); n != "" {
			have[n] = struct{}{}
		}
	}
	var missing []string
	seen := map[string]struct{}{}
	for _, id := range want {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if _, ok := have[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s", ErrModuleNotPurchased, strings.Join(missing, ", "))
	}
	return nil
}

// SaveActivationManifest writes the manifest to dataDir atomically (temp +
// rename), mode 0600. It stamps UpdatedAt from now.
func SaveActivationManifest(dataDir string, m *ActivationManifest, now time.Time) error {
	return SaveActivationManifestOwned(dataDir, m, nil, now)
}

// SaveActivationManifestOwned writes the manifest after AdmitActivationModules.
// owned == nil skips the purchase check (legacy preset writer). A non-nil
// owned list — including empty — is deny-closed. When run as root over a data
// directory owned by the engine's service account, the staged manifest is given
// to that account before it is renamed into place, so the service can read its
// 0600 file on start whatever instant the command stops at (writeAtomicOwned).
func SaveActivationManifestOwned(dataDir string, m *ActivationManifest, owned []string, now time.Time) error {
	if owned != nil {
		if err := AdmitActivationModules(owned, m.RequestedModules()); err != nil {
			return err
		}
	}
	owner, err := dataowner.For(dataDir, "olivares …")
	if err != nil {
		return err
	}
	return writeActivationManifest(dataDir, m, now, owner)
}

// releasedByLicense reports whether m holds nothing an operator chose: a license release turned
// off all it held (releaseLicensedDefaults). Such a deployment is undecided again, as one with no
// manifest is: the licensed defaults of a license activated later apply to it.
func (m *ActivationManifest) releasedByLicense() bool {
	return m != nil && len(m.Entries) == 0 && m.UpdatedBy == activationReleaseActor
}

// activationWriteOwner is the account what a command writes for the activation in dataDir
// belongs to (dataowner.For): nil when this account is the one that reads it, the directory's
// account when root writes into a directory another account owns, and a refusal, before
// anything is written, for any other account.
//
//nolint:unused // called by the enterprise overlay (activation_apply_enterprise.go, activation_configuration_enterprise.go)
func activationWriteOwner(dataDir string) (*dataowner.Owner, error) {
	return dataowner.For(dataDir, "olivares enterprise …")
}

// writeActivationManifest publishes m as dataDir's manifest: schema version, the UpdatedAt
// stamp, 0600, one trailing newline, staged under a name of its own and given to owner before
// the rename (writeAtomicOwned).
func writeActivationManifest(dataDir string, m *ActivationManifest, now time.Time, owner *dataowner.Owner) error {
	m.Version = activationManifestVersion
	m.UpdatedAt = now.UTC().Format(time.RFC3339)
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the activation manifest: %w", err)
	}
	return writeAtomicOwned(ActivationManifestPath(dataDir), append(b, '\n'), 0o600, owner)
}

// --- the osGetenv overlay -------------------------------------------------------

// activationOverlay is the process-wide overlay loaded by initActivationManifest.
// It is only ever populated with the specific activation env keys, so overlaying
// osGetenv globally cannot affect any other env read.
var (
	activationOverlay   map[string]string
	activationOverlayMu sync.RWMutex
	// activationGeneration counts the overlays published, so a capability built from
	// the configuration can tell that it may have changed (activationEpoch).
	activationGeneration atomic.Uint64
)

// activationOverlayMatches says the engine reads the configuration m would give it. It is
// false for a manifest written to the node's file by something other than the running
// engine: nothing applied it.
func activationOverlayMatches(m *ActivationManifest) bool {
	activationOverlayMu.RLock()
	defer activationOverlayMu.RUnlock()
	return maps.Equal(m.activeOverlay(), activationOverlay)
}

// publishActivationOverlay makes m the configuration osGetenv reads, for a running
// engine whose activation changed.
func publishActivationOverlay(m *ActivationManifest) {
	activationOverlayMu.Lock()
	activationOverlay = m.activeOverlay()
	activationGeneration.Add(1)
	activationOverlayMu.Unlock()
}

// initActivationManifest loads the activation manifest from dataDir into the
// process-wide overlay (called by boot() before buildModules). A read error is
// non-fatal — it logs via the returned error and leaves the overlay empty, so a
// corrupt manifest degrades to "nothing activated" rather than failing boot.
func initActivationManifest(dataDir string) error {
	m, err := LoadActivationManifest(dataDir)
	if err != nil {
		return err
	}
	publishActivationOverlay(m)
	return nil
}

// activationManifestLookup returns the overlaid value for an activation env key,
// or "" when the key is not an active manifest entry.
func activationManifestLookup(k string) string {
	activationOverlayMu.RLock()
	defer activationOverlayMu.RUnlock()
	if activationOverlay == nil {
		return ""
	}
	return activationOverlay[k]
}

// setActivationOverlayForTest replaces the overlay (test seam).
func setActivationOverlayForTest(overlay map[string]string) {
	activationOverlayMu.Lock()
	activationOverlay = overlay
	activationGeneration.Add(1)
	activationOverlayMu.Unlock()
}

// normalizeAddonKey canonicalizes an add-on key (lowercase, hyphenated) so the
// CLI, the manifest and the generated table agree on spelling.
func normalizeAddonKey(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
