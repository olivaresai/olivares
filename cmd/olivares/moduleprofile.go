// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// The module profile is the set of modules this node runs: the administrator's
// selection, closed over what each selected module requires. A module outside
// the profile is dormant: its tables stay, but it is not started, its routes
// answer "module_not_enabled" and its periodic jobs are not scheduled.
//
// Requirements cover constructor/boot wiring, live data owners and event
// consumers. The shared spec records them beside the constructor declaration.
// A namespace outside the catalog (edition modules, host modules) is always
// active: the profile only turns off what it knows.

// moduleCatalog is the selectable projection of the shared module spec.
var moduleCatalog = func() map[string]modulespec.Spec {
	catalog := make(map[string]modulespec.Spec)
	for _, spec := range modulespec.All() {
		if spec.Selectable {
			catalog[spec.Namespace] = spec
		}
	}
	return catalog
}()

// standardModuleSelection is the selection of a new installation.
func standardModuleSelection() []string {
	var out []string
	for name, spec := range moduleCatalog {
		if spec.Standard {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// freshModuleSelection is the selection a new installation saves at the edition its license
// entitles: the standard one plus the catalog modules this edition names for that edition
// (thisEdition.freshInstallModules). A name the catalog does not hold is dropped, so an
// edition port cannot stop a first boot.
func freshModuleSelection(licensed string) []string {
	out := standardModuleSelection()
	if thisEdition.freshInstallModules != nil {
		for _, name := range thisEdition.freshInstallModules(licensed) {
			if _, ok := moduleCatalog[name]; ok && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// freshModuleSelectionAt is freshModuleSelection for a first boot: it reads the license the
// binary resolves by its own precedence (flag, environment, the data directory's file), and
// only when the edition has a port, so a build with none reads no license here.
func freshModuleSelectionAt(dataDir, licenseFile string, getenv func(string) string) []string {
	if thisEdition.freshInstallModules == nil {
		return standardModuleSelection()
	}
	return freshModuleSelection(licensedEditionAt(dataDir, licenseFile, getenv))
}

// licensedEditionAt is the edition the license resolved from these sources entitles now, as
// the engine would read it at boot: Community when there is none, when it cannot be read or
// verified, or when it has lapsed.
func licensedEditionAt(dataDir, licenseFile string, getenv func(string) string) string {
	src, err := resolveLicense(licenseFile, dataDir, getenv)
	if err != nil {
		return license.EditionCommunity
	}
	d := newDataDirLicenseHolder(dataDir, src, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil))).display()
	return licensedEditionOf(d)
}

// licensedEditionOf is the edition a license display entitles: Community unless it is a
// verified, live license.
func licensedEditionOf(d licenseDisplay) string {
	if !d.verified {
		return license.EditionCommunity
	}
	return d.lic.Edition(license.Status(d.status))
}

// licensedModulesToAdd is what applying a license adds to selected: the modules the edition
// names at the edition the license entitles, while the non-Community-optional selection is
// still today's standard default or the default selection saved by 1.0.0-1.0.3 (so enabling
// an extra Community module like ocr, or upgrading an unlicensed 1.0.0-1.0.3 store, never
// blocks additive Engineer/Business first-day auto-enablement), and only those it does not
// already hold. A selection where an administrator changed standard or paid modules is never
// added to; the modules given, which the engine itself added, are no such change.
func licensedModulesToAdd(selected []string, licensed string, given ...string) []string {
	if thisEdition.freshInstallModules == nil || !isDefaultModuleSelection(selected, given...) {
		return nil
	}
	var add []string
	for _, name := range freshModuleSelection(licensed) {
		if !slices.Contains(selected, name) {
			add = append(add, name)
		}
	}
	return add
}

// isDefaultModuleSelection reports whether selected, ignoring optional Community modules,
// matches today's standard selection or the default selection saved by 1.0.0-1.0.3, with the
// modules given on top.
func isDefaultModuleSelection(selected []string, given ...string) bool {
	base := withoutOptionalCommunity(selected)
	for _, published := range [][]string{standardModuleSelection(), published100To103ModuleSelection()} {
		if sameModules(base, withoutOptionalCommunity(sortedUnion(published, given))) {
			return true
		}
	}
	return false
}

// withoutOptionalCommunity drops optional Community modules (such as ocr or claude-agents)
// from sel, keeping every standard module and every paid-edition module. Turning on an
// optional Community module never counts as customizing the paid module profile when a
// commercial license is later applied.
func withoutOptionalCommunity(sel []string) []string {
	out := make([]string, 0, len(sel))
	for _, name := range sel {
		if spec, ok := moduleCatalog[name]; ok && spec.Edition == license.EditionCommunity && !spec.Standard {
			continue
		}
		out = append(out, name)
	}
	return out
}

// sameModules reports whether a and b name the same modules, in any order.
func sameModules(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// allModuleSelection selects every module in the catalog.
func allModuleSelection() []string {
	out := make([]string, 0, len(moduleCatalog))
	for name := range moduleCatalog {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// published26100ModuleSelection is the profile-free default shipped in 26.10.0.
// Keep it fixed: adding a catalog module must not silently enable it on upgrade.
func published26100ModuleSelection() []string {
	var out []string
	for name, spec := range moduleCatalog {
		if spec.Published26100 {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// published100To103ModuleSelection is the default module selection saved by
// Olivares AI 1.0.0 through 1.0.3 (the released Community tags 1.0.0..1.0.3),
// before capabilities, claude-policy, eventing, and skills left the Community
// standard selection. Keep it fixed: an unlicensed 1.0.0-1.0.3 installation
// upgraded to 1.0.4 and then licensed still receives the edition's first-day
// modules.
func published100To103ModuleSelection() []string {
	return []string{
		"capabilities",
		"claude-policy",
		"consoleviews",
		"documents",
		"eventing",
		"gitpublish",
		"identity",
		"liveingest",
		"observability",
		"skills",
	}
}

// moduleProfile is a resolved selection.
type moduleProfile struct {
	selected []string
	active   map[string]bool
	// existingInstallation is observed before this boot ensures SYSTEM. It lets
	// the first settings import preserve profile-free 26.10.0 installations.
	existingInstallation bool
	// activatedBy names, per module, the active activation add-ons that run it.
	activatedBy map[string][]string
}

// activationModules is the module to add-on map of m's active entries: while an
// add-on is active, the modules its edition names for it run, whatever the
// administrator selected. Enabling a family is then one action, its activation.
func activationModules(m *ActivationManifest) map[string][]string {
	if m == nil {
		return nil
	}
	out := map[string][]string{}
	if thisEdition.activationModules == nil {
		return out
	}
	add := func(addon string) {
		for _, name := range thisEdition.activationModules(addon) {
			if _, ok := moduleCatalog[name]; ok && !slices.Contains(out[name], addon) {
				out[name] = append(out[name], addon)
			}
		}
	}
	hasRow := map[string]bool{}
	for _, e := range m.Entries {
		hasRow[normalizeAddonKey(e.Addon)] = true
		if e.overlaid() {
			add(e.Addon)
		}
	}
	// An add-on that needs nothing materialized (a wired module) has no row; the
	// module list says it is on. One whose row is not active (staged, waiting for
	// input) is not on, whatever the list says.
	for _, addon := range m.Modules {
		if n := normalizeAddonKey(addon); !hasRow[n] {
			add(n)
		}
	}
	for name := range out {
		sort.Strings(out[name])
	}
	return out
}

// resolveModuleProfile closes selected over the catalog's requirements and adds
// the kernel. An unknown name is an error: a selection names catalog modules.
func resolveModuleProfile(selected []string) (moduleProfile, error) {
	return resolveModuleProfileWith(selected, nil)
}

// resolveModuleProfileWith is resolveModuleProfile plus the modules active
// activation add-ons run (activationModules): they run, with their
// requirements, without being selected.
func resolveModuleProfileWith(selected []string, activated map[string][]string) (moduleProfile, error) {
	p := moduleProfile{active: map[string]bool{}, activatedBy: activated}
	var queue []string
	for name := range activated {
		queue = append(queue, name)
	}
	for _, name := range selected {
		if _, ok := moduleCatalog[name]; !ok {
			return moduleProfile{}, fmt.Errorf("unknown module %q", name)
		}
		if !slices.Contains(p.selected, name) {
			p.selected = append(p.selected, name)
		}
		queue = append(queue, name)
	}
	sort.Strings(p.selected)
	for name, spec := range moduleCatalog {
		if spec.Kind == "kernel" {
			queue = append(queue, name)
		}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if p.active[name] {
			continue
		}
		p.active[name] = true
		queue = append(queue, moduleCatalog[name].Requires...)
	}
	return p, nil
}

// Active reports whether the module with this API namespace runs on this node.
// The zero profile (an engine composed without one) runs every module.
func (p moduleProfile) Active(namespace string) bool {
	if _, known := moduleCatalog[namespace]; !known || p.active == nil {
		return true
	}
	return p.active[namespace]
}

// Selected is the selection the profile was resolved from, sorted.
func (p moduleProfile) Selected() []string { return slices.Clone(p.selected) }

// ActiveNames are the catalog modules that run, sorted.
func (p moduleProfile) ActiveNames() []string {
	out := make([]string, 0, len(p.active))
	for name := range p.active {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ActivatedBy names the active activation add-ons that run name, sorted.
func (p moduleProfile) ActivatedBy(name string) []string { return slices.Clone(p.activatedBy[name]) }

// bootBoundModules are the modules whose wiring the engine builds once, when it
// starts: eventing (communication custody and the work sink). Turning one on or off
// in a running engine would report it running with nothing wired, so such a change
// waits for the next start.
var bootBoundModules = []string{"eventing"}

// routedInference reports whether sessions route their model calls through the
// inference proxy (inferenceRoutingPosture, OLIVARES_SESSION_RUNTIME_BASE_URL).
// Tests replace it.
var routedInference = func() bool { return inferenceRoutingPosture(osGetenv) == inferenceRouted }

// bootBoundChange names the modules a change between two profiles turns on or off
// that the running engine cannot follow live: the boot-bound modules, and the
// inference proxy going off while sessions route their model calls through it
// (their next call would fail mid-turn), which waits for the next start too.
func bootBoundChange(have, want moduleProfile) []string {
	var out []string
	for _, name := range bootBoundModules {
		if have.Active(name) != want.Active(name) {
			out = append(out, name)
		}
	}
	if have.Active("inferenceproxy") && !want.Active("inferenceproxy") && routedInference() {
		out = append(out, "inferenceproxy")
	}
	return out
}

// followNow is the part of the change from have to want that the running engine can follow. A
// module it cannot turn on or off live (bootBoundChange) keeps the state it has: what requires
// one that is still off waits with it, and one that is still on keeps what it requires.
func followNow(have, want moduleProfile) moduleProfile {
	var stillOff, stillOn []string
	for _, name := range bootBoundChange(have, want) {
		if have.Active(name) {
			stillOn = append(stillOn, name)
		} else {
			stillOff = append(stillOff, name)
		}
	}
	waits := func(name string) bool {
		alone, err := resolveModuleProfile([]string{name})
		return err != nil || slices.ContainsFunc(stillOff, alone.Active)
	}
	activated := maps.Clone(want.activatedBy)
	maps.DeleteFunc(activated, func(name string, _ []string) bool { return waits(name) })
	// Every name is one of want's or have's, which the catalog resolved.
	now, _ := resolveModuleProfileWith(append(slices.DeleteFunc(want.Selected(), waits), stillOn...), activated)
	return now
}

// sameActive reports whether two profiles run the same modules.
func (p moduleProfile) sameActive(q moduleProfile) bool {
	return slices.Equal(p.ActiveNames(), q.ActiveNames())
}

// requiredBy names the active modules that require name, sorted: the reason a
// module the administrator did not select still runs.
func (p moduleProfile) requiredBy(name string) []string {
	var out []string
	for other := range p.active {
		if slices.Contains(moduleCatalog[other].Requires, name) {
			out = append(out, other)
		}
	}
	sort.Strings(out)
	return out
}

// running is the view of set of what p runs: a module outside it is nil there. Boot takes it
// once, for the modules wired once (bootBoundModules); it does not follow a module turned on
// or off in the running engine. The modules themselves are still built and registered
// (dormant), so direct wiring that requires them keeps its value.
func (set moduleSet) running(p moduleProfile) moduleSet {
	r := set
	r.complianceSet = r.complianceSet.forProfile(p)
	if !p.Active("recording") {
		r.recorder = nil
	}
	r.eventingWiring = r.eventingWiring.forProfile(p)
	r.skillsWiring = r.skillsWiring.forProfile(p)
	if !p.Active("orchestration") {
		r.orchestration = nil
	}
	if !p.Active("finops") {
		r.finops = nil
		r.finopsBackstop = nil
	}
	r.modelsWiring = r.modelsWiring.forProfile(p)
	if !p.Active("inferenceproxy") {
		r.inferenceProxy = nil
	}
	if !p.Active("knowledge") {
		r.knowledge = nil
	}
	r.reportingSet = r.reportingSet.forProfile(p)
	if !p.Active("gitpublish") {
		r.gitpublish = nil
	}
	r.withheldModules = r.withheldModules.forProfile(p)
	return r
}

// privilegedRecorder is what the composition holds of privileged-session recording
// (Business): the API's route recorder, governance's break-glass gate,
// and the namespaces it may record. A Community build holds none: its recorder is nil
// (wire_recording_noenterprise.go), the licensed build's is the recording module
// (recording.go).
type privilegedRecorder interface {
	api.SessionRecorder
	governance.RecordingGate
	UseKnownNamespaces(known []string)
}

// sessionRecorderOf is the API's route recorder: the recorder behind the live profile
// (on), so turning recording on or off applies to the next call with no restart. A nil
// recorder gives an untyped nil, never a non-nil interface around a nil module.
func sessionRecorderOf(rec privilegedRecorder, on func(namespace string) bool) api.SessionRecorder {
	if rec == nil {
		return nil
	}
	return liveSessionRecorder{rec: rec, on: on}
}

// governanceRecordingGateOf is break-glass's recording gate (governance.RecordingGate): the
// recorder while the live profile runs recording, deny-closed while it does not. It follows
// the live profile as sessionRecorderOf does, so recording turned on after the start (by the
// console, or by the activation the start applies before serving) opens break-glass with its
// recording, as a start with recording on does, and turning it off refuses again. No recorder
// (a Community build) is the module's own deny-closed default (nil).
func governanceRecordingGateOf(rec privilegedRecorder, on func(namespace string) bool) governance.RecordingGate {
	if rec == nil {
		return nil
	}
	return liveRecordingGate{rec: rec, on: on}
}

// installRecordingGate hands break-glass the gate the boot built; the boot test reads it here.
var installRecordingGate = func(gov *governance.Module, g governance.RecordingGate) { gov.UseRecordingGate(g) }

// errRecordingNotRunning is liveRecordingGate's refusal while recording does not run.
var errRecordingNotRunning = errors.New("session recording does not run on this server; break-glass requires an actively recorded session")

// liveRecordingGate is governanceRecordingGateOf's gate. Opening an emergency window
// (EnsureActive, BindGrant, BindGrantInScope) needs recording to run now; sealing a grant
// at its review (SealGrantInScope) closes a recording that already exists, so it reaches the
// recorder whatever the profile says now.
type liveRecordingGate struct {
	rec privilegedRecorder
	on  func(namespace string) bool
}

func (g liveRecordingGate) EnsureActive(ctx context.Context, tenant model.TenantID, p auth.Principal) (model.ID, error) {
	if !g.on("recording") {
		return "", errRecordingNotRunning
	}
	return g.rec.EnsureActive(ctx, tenant, p)
}

func (g liveRecordingGate) BindGrant(ctx context.Context, tenant model.TenantID, session, grant model.ID, p auth.Principal) error {
	if !g.on("recording") {
		return errRecordingNotRunning
	}
	return g.rec.BindGrant(ctx, tenant, session, grant, p)
}

func (g liveRecordingGate) BindGrantInScope(ctx context.Context, sc store.Scope, session, grant model.ID, p auth.Principal) error {
	atomic, ok := g.rec.(governance.AtomicRecordingGate)
	if !ok || !g.on("recording") {
		return api.ErrRecordingSessionPrecondition
	}
	return atomic.BindGrantInScope(ctx, sc, session, grant, p)
}

func (g liveRecordingGate) SealGrantInScope(ctx context.Context, sc store.Scope, grant model.ID, reviewer auth.Principal) error {
	atomic, ok := g.rec.(governance.AtomicRecordingGate)
	if !ok {
		return api.ErrRecordingSessionPrecondition
	}
	return atomic.SealGrantInScope(ctx, sc, grant, reviewer)
}

// liveSessionRecorder gates a call through rec only while recording runs; while it
// does not, every call is unrecorded, as on an engine started without it. Record
// follows the decision its Gate returned, so a call gated while recording ran keeps
// its frame even if recording is turned off before the call completes.
type liveSessionRecorder struct {
	rec api.SessionRecorder
	on  func(namespace string) bool
}

func (r liveSessionRecorder) Gate(ctx context.Context, call api.RecordedCall) (api.RecordingDecision, error) {
	if !r.on("recording") {
		return api.RecordingDecision{}, nil
	}
	return r.rec.Gate(ctx, call)
}

func (r liveSessionRecorder) Record(ctx context.Context, call api.RecordedCall, dec api.RecordingDecision, res api.RecordedResult) error {
	return r.rec.Record(ctx, call, dec, res)
}
