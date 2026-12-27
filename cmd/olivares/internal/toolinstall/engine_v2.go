// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const fetchedObjectName = ".fetched"

// PlanV2 resolves a v2 request and reports the digest-bound selection. It
// creates nothing and does not fetch the package.
func (e *Engine) PlanV2(ctx context.Context, req RequestV2) (*PlanV2, error) {
	if err := validateRequestV2(req); err != nil {
		return nil, err
	}
	p, err := e.requestV2Provider(req)
	if err != nil {
		return nil, err
	}
	plan, _, err := p.ResolveV2(ctx, req)
	if err != nil {
		return nil, err
	}
	plan.Digest = ComputeDigestV2(plan)
	return plan, nil
}

// InstallV2 performs the v2 plan: private staging, bounded fetch, confined
// place, inventory, required verification, executable modes, probe, receipt,
// atomic publication. Error removes only this operation's staging.
//
// An engine that places helpers (EngineOptions.PlaceHelpers) also places the programs a
// tool runs beside it: the pinned Node.js before an ACP Registry npm agent (its probe and
// its launcher run it, so a host needs no Node.js of its own), and the pinned ripgrep
// the tools that search with rg run (ensureRipgrep: OpenCode, Qwen Code), after the
// release is placed or found in place. Installing again gives an earlier install its helper.
func (e *Engine) InstallV2(ctx context.Context, req RequestV2, approved *PlanV2, progress io.Writer) (*ReceiptV2, *PlanV2, error) {
	if progress == nil {
		progress = io.Discard
	}
	helpers := e.placeHelpers && req.Declaration == nil
	rec, plan, err := e.installV2(ctx, req, approved, progress)
	if err != nil || !helpers || !searchesWithRipgrep(req.Driver) {
		return rec, plan, err
	}
	var fetch fetcher
	switch p, _ := e.requestV2Provider(req); p := p.(type) {
	case *ReleaseArchive:
		fetch = p.fetch
	case *RegistryArchive:
		fetch = p.fetch
	default:
		return rec, plan, err
	}
	err = ensureRipgrep(ctx, fetch, req.DestRoot, req.Platform.Arch, progress)
	if err != nil && req.Driver != DriverOpenCode {
		// Qwen Code searches without it (its own search, or the rg its package bundles where
		// nothing refuses it), so a host that cannot fetch it still installs Qwen Code.
		fmt.Fprintf(progress, "the pinned ripgrep was not placed (%v); %s searches without it\n", err, req.Driver)
		return rec, plan, nil
	}
	return rec, plan, err
}

func (e *Engine) installV2(ctx context.Context, req RequestV2, approved *PlanV2, progress io.Writer) (*ReceiptV2, *PlanV2, error) {
	defer e.verified.Forget(req.Driver)
	if progress == nil {
		progress = io.Discard
	}
	if err := validateRequestV2(req); err != nil {
		return nil, nil, err
	}
	p, err := e.requestV2Provider(req)
	if err != nil {
		return nil, nil, err
	}
	// Pin metadata-only archive channels to the approved release. Archives with
	// checksum files keep their API-free resolution route.
	_, archive := p.(*ReleaseArchive)
	resolveReq := req
	requested := strings.TrimSpace(req.Version)
	if archive && releaseChecksumFile(req.Driver) == "" && approved != nil && (requested == ChannelLatest || requested == ChannelStable) {
		resolveReq.Version = approved.Selection.Version
	}
	fmt.Fprintf(progress, "resolving %s %s from %s\n", req.Driver, resolveReq.Version, orOfficial(req.Source))
	plan, material, err := p.ResolveV2(ctx, resolveReq)
	if err != nil {
		return nil, nil, err
	}
	plan.Digest = ComputeDigestV2(plan)
	fmt.Fprintf(progress, "selected %s %s %s verification %s\n", plan.Selection.Driver, plan.Selection.Version, plan.Selection.VendorPlatform, plan.Selection.Verification.Kind)
	if approved != nil && approved.Digest != plan.Digest && (!archive || !sameReleaseOtherRoute(p, plan, approved.Digest)) {
		approvedSelection, _ := json.Marshal(approved.Selection)
		resolvedSelection, _ := json.Marshal(plan.Selection)
		fmt.Fprintf(progress, "approved selection: %s\nresolved selection: %s\n", approvedSelection, resolvedSelection)
		return nil, plan, refuse(KindPlanChanged, "the approved plan (digest %s) no longer matches what resolves (digest %s); the selection changed, so a new plan must be reviewed", short(approved.Digest), short(plan.Digest))
	}
	if declared, ok := p.(*declaredProvider); ok {
		if approved == nil {
			return nil, plan, refuse(KindInvalidRequest, "an approved plan is required for a declared tool")
		}
		if err := declared.prepare(ctx, plan); err != nil {
			return nil, plan, err
		}
	}
	// The pinned Node.js an npm agent's or Gemini CLI's probe and launcher run is placed
	// before the agent (its launcher names it), and only for a valid request whose plan is
	// the approved one: a refused install downloads nothing. ensureNode takes the root's lock
	// itself.
	if e.placeHelpers && req.Declaration == nil {
		if reg, ok := p.(*RegistryArchive); ok && registryNPMDriver(req.Driver) {
			if err := ensureNode(ctx, reg.fetch, req.DestRoot, plan.Selection.Platform, progress); err != nil {
				return nil, plan, err
			}
		} else if ra, ok := p.(*ReleaseArchive); ok && req.Driver == DriverGemini {
			if err := ensureNode(ctx, ra.fetch, req.DestRoot, plan.Selection.Platform, progress); err != nil {
				return nil, plan, err
			}
		}
	}
	root, err := openRoot(req.DestRoot, true)
	if err != nil {
		return nil, plan, err
	}
	defer func() { _ = root.Close() }()
	release, err := lockRoot(root, req.DestRoot)
	if err != nil {
		return nil, plan, err
	}
	defer release()

	if err := ensureDir(root, plan.Selection.Driver, 0o755); err != nil {
		return nil, plan, err
	}
	relRelease := filepath.Join(plan.Selection.Driver, plan.Selection.Version+"-"+plan.Selection.VendorPlatform)
	// replaced: this install placed its release where a damaged one was moved aside.
	replaced := false
	if fi, err := root.Lstat(relRelease); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return nil, plan, refuse(KindConflict, "%s exists and is not a directory; it is left untouched", plan.Selection.Destination.ReleaseDir)
		}
		rec, err := e.revalidateV2(ctx, root, p, plan, relRelease)
		if err == nil {
			fmt.Fprintf(progress, "already installed and revalidated: %s\n", plan.Selection.Destination.Executable)
			return rec, plan, nil
		}
		if !repairable(err) {
			return nil, plan, err
		}
		finish, aerr := moveDamagedAside(root, req.DestRoot, relRelease, plan.Selection.Destination.ReleaseDir, err, progress)
		if aerr != nil {
			return nil, plan, aerr
		}
		defer func() { finish(replaced) }()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, plan, refuse(KindDestinationUnsafe, "inspect %s: %v", plan.Selection.Destination.ReleaseDir, err)
	}

	staging := filepath.Join(plan.Selection.Driver, stagingPrefix+plan.Selection.Version+"-"+plan.Selection.VendorPlatform+"."+randHex(8))
	if err := root.Mkdir(staging, stagingDirMode); err != nil {
		return nil, plan, refuse(KindDestinationNotWritable, "create staging directory under %s: %v", plan.Selection.Destination.Root, err)
	}
	placed := false
	defer func() {
		if !placed {
			_ = root.RemoveAll(staging)
		}
	}()
	marker, _ := json.Marshal(stagingMarkerDoc{
		Schema: "olivares.ai/tool-install/staging/v1", PID: os.Getpid(), StartedAt: e.now(),
		PlanDigest: plan.Digest, Driver: plan.Selection.Driver, Version: plan.Selection.Version, VendorPlatform: plan.Selection.VendorPlatform,
		InstallerVersion: e.installerVersion,
	})
	if err := writeFileExcl(root, filepath.Join(staging, stagingMarker), marker, 0o600); err != nil {
		return nil, plan, err
	}
	fetchedRel := filepath.Join(staging, fetchedObjectName)
	fmt.Fprintf(progress, "downloading from %s\n", plan.Selection.Source.Package.URL)
	f, err := root.OpenFile(fetchedRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, plan, refuse(KindDestinationNotWritable, "create fetched object: %v", err)
	}
	// The stream is OBSERVED, not intercepted: the file is still fsynced and
	// closed through its own handle below, and the provider still computes the
	// digest from the bytes it writes. Grok declares only a MAXIMUM size
	// (SizeStateBounded), so a percentage is not always available and the counter
	// says bytes in that case rather than inventing a denominator.
	total := int64(0)
	if plan.Selection.FetchedObject.SizeState == SizeStateExact {
		total = plan.Selection.FetchedObject.Size
	}
	counted := newFetchProgress(f, progress, total)
	got, ferr := p.FetchV2(ctx, plan, counted)
	if ferr == nil {
		counted.done()
	}
	if ferr == nil {
		ferr = f.Sync()
		if ferr != nil {
			ferr = refuse(KindDestinationNotWritable, "fsync fetched object: %v", ferr)
		}
	}
	if cerr := f.Close(); ferr == nil && cerr != nil {
		ferr = refuse(KindDestinationNotWritable, "close fetched object: %v", cerr)
	}
	if ferr != nil {
		return nil, plan, ferr
	}
	fmt.Fprintf(progress, "fetched %d bytes sha256 %s\n", got.Size, got.SHA256)
	inv, err := p.PlaceV2(ctx, plan, root, staging, fetchedRel)
	if err != nil {
		return nil, plan, err
	}
	if err := root.Remove(fetchedRel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, plan, refuse(KindDestinationNotWritable, "remove fetched object: %v", err)
	}
	if material != nil && len(material.Proofs) > 0 {
		if err := ensureDir(root, filepath.Join(staging, ".proofs"), 0o700); err != nil {
			return nil, plan, err
		}
		for _, pr := range material.Proofs {
			if err := writeFileExcl(root, filepath.Join(staging, ".proofs", pr.Role), pr.Bytes, 0o600); err != nil {
				return nil, plan, err
			}
		}
	}
	policy := PackagePolicyV2{
		ID:               plan.Selection.PackagePolicyID,
		RequiredSubjects: plan.Selection.RequiredSubjects,
		Layout:           plan.Selection.Layout,
		Verification:     plan.Selection.Verification,
	}
	access := stagingAccess{root: root, prefix: staging}
	if err := p.VerifyPayload(ctx, access, inv, policy); err != nil {
		return nil, plan, err
	}
	if releaseArchiveLayoutID(plan.Selection.Layout.ID) || plan.Selection.Tool != nil {
		if err := applyReleaseArchiveModes(root, staging, inv); err != nil {
			return nil, plan, err
		}
	} else if err := applyFinalModes(root, staging, plan.Selection.Layout, inv); err != nil {
		return nil, plan, err
	}
	scratch := filepath.Join(staging, ".probe")
	if err := root.Mkdir(scratch, 0o700); err != nil {
		return nil, plan, refuse(KindDestinationNotWritable, "create probe scratch: %v", err)
	}
	exeAbs := filepath.Join(req.DestRoot, staging, filepath.FromSlash(plan.Selection.Layout.EntryPoint))
	fmt.Fprintf(progress, "probing the staged executable: %s --version\n", exeAbs)
	if err := e.refuseUnconfinedUnsigned(plan.Selection.Driver); err != nil {
		return nil, plan, err
	}
	probe, err := p.Probe(e.probeContext(ctx, req.DestRoot), exeAbs, filepath.Join(req.DestRoot, scratch), plan.Selection.Version)
	if err != nil {
		return nil, plan, err
	}
	fmt.Fprintf(progress, "probe reported %q in %d ms\n", firstLine(probe.Output), probe.DurationMS)
	if err := root.RemoveAll(scratch); err != nil {
		return nil, plan, refuse(KindDestinationNotWritable, "remove probe scratch: %v", err)
	}
	if err := root.RemoveAll(filepath.Join(staging, ".proofs")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, plan, refuse(KindDestinationNotWritable, "remove proofs: %v", err)
	}
	rec := &ReceiptV2{
		Schema:           ReceiptSchemaV2,
		Tool:             plan.Selection.Tool,
		Driver:           plan.Selection.Driver,
		Version:          plan.Selection.Version,
		VendorPlatform:   plan.Selection.VendorPlatform,
		Platform:         plan.Selection.Platform,
		Destination:      plan.Selection.Destination,
		PlanDigest:       plan.Digest,
		PackagePolicyID:  plan.Selection.PackagePolicyID,
		VerificationKind: plan.Selection.Verification.Kind,
		FetchedObject:    got,
		Payload:          *inv,
		Probe:            probe,
		AuthObservation:  AuthObservation{State: AuthStateAbsent, Kind: AuthKindLoginFilePresence, Note: authNote()},
		InstalledAt:      e.now(),
		InstallerVersion: e.installerVersion,
	}
	recJSON, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, plan, err
	}
	if len(recJSON) > MaxReceiptBytes {
		return nil, plan, refuse(KindResponseTooLarge, "receipt inventory exceeds its bounded document size")
	}
	if err := writeFileExcl(root, filepath.Join(staging, ReceiptFile), recJSON, 0o644); err != nil {
		return nil, plan, err
	}
	if err := root.Remove(filepath.Join(staging, stagingMarker)); err != nil {
		return nil, plan, refuse(KindDestinationNotWritable, "finish staging: %v", err)
	}
	if err := syncDir(root, staging); err != nil {
		return nil, plan, err
	}
	if e.beforePlace != nil {
		if err := e.beforePlace(); err != nil {
			placed = true
			return nil, plan, err
		}
	}
	if err := root.Chmod(staging, releaseDirMode); err != nil {
		return nil, plan, refuse(KindDestinationNotWritable, "set release directory mode: %v", err)
	}
	if err := root.Rename(staging, relRelease); err != nil {
		if _, lerr := root.Lstat(relRelease); lerr == nil {
			return nil, plan, refuse(KindConflict, "%s appeared while this install was staging; the staged copy is discarded and the existing directory is left as found", plan.Selection.Destination.ReleaseDir)
		}
		return nil, plan, refuse(KindDestinationNotWritable, "place release at %s: %v", plan.Selection.Destination.ReleaseDir, err)
	}
	placed, replaced = true, true
	if err := syncDir(root, plan.Selection.Driver); err != nil {
		return rec, plan, err
	}
	fmt.Fprintf(progress, "placed %s\n", plan.Selection.Destination.Executable)
	return rec, plan, nil
}

func (e *Engine) revalidateV2(ctx context.Context, root *os.Root, p PackageProviderV2, plan *PlanV2, relRelease string) (*ReceiptV2, error) {
	rec, err := readReceiptV2(root, filepath.Join(relRelease, ReceiptFile), plan.Selection.Destination.ReleaseDir)
	if err != nil {
		return nil, refuse(KindDamaged, "%s exists but its receipt is not usable (%v)", plan.Selection.Destination.ReleaseDir, err)
	}
	if rec.Driver != plan.Selection.Driver || rec.Version != plan.Selection.Version || rec.VendorPlatform != plan.Selection.VendorPlatform {
		return nil, refuse(KindDamaged, "%s records a different driver, version or platform than the plan", plan.Selection.Destination.ReleaseDir)
	}
	if rec.PlanDigest != plan.Digest && !sameReleaseOtherRoute(p, plan, rec.PlanDigest) {
		return nil, refuse(KindDamaged, "%s receipt plan digest %s does not match the current plan %s", plan.Selection.Destination.ReleaseDir, short(rec.PlanDigest), short(plan.Digest))
	}
	if rec.VerificationKind == VerificationGitHubReleaseSHA256 {
		if rec.FetchedObject.SHA256 != plan.Selection.FetchedObject.SHA256 || rec.FetchedObject.Size != plan.Selection.FetchedObject.Size {
			return nil, refuse(KindDamaged, "archive receipt differs from the approved official checksum")
		}
		if err := verifyReleaseArchiveReceipt(ctx, root, relRelease, rec); err != nil {
			return nil, err
		}
	}
	if rec.VerificationKind == VerificationCatalogSHA256 {
		if err := verifyDeclaredReceipt(ctx, root, relRelease, rec); err != nil {
			return nil, err
		}
	}
	if rec.VerificationKind == VerificationOriginTarball {
		if err := verifyCursorReceipt(ctx, root, relRelease, rec); err != nil {
			return nil, err
		}
	}
	// The receipt's own kind never chooses the check for a registry agent: a receipt that
	// names another kind is refused by verifyRegistryReceipt, not skipped.
	if registryDriver(plan.Selection.Driver) {
		// An npm agent's stream has no one digest (each package had its own, checked as it
		// was fetched): its plan binds the exact length only, as verifyRegistryReceipt reads it.
		want := plan.Selection.FetchedObject
		if rec.FetchedObject.Size != want.Size || (want.DigestState == DigestStateExact && rec.FetchedObject.SHA256 != want.SHA256) {
			return nil, refuse(KindDamaged, "archive receipt differs from the ACP Registry digest")
		}
		if err := verifyRegistryReceipt(ctx, root, relRelease, rec); err != nil {
			return nil, err
		}
	}
	entry := filepath.Join(relRelease, filepath.FromSlash(plan.Selection.Layout.EntryPoint))
	sum, size, err := fileSHA256Root(root, entry)
	if err != nil {
		return nil, refuse(KindDamaged, "%s: executable cannot be read (%v)", plan.Selection.Destination.ReleaseDir, err)
	}
	want, _, herr := memberHash(&rec.Payload, plan.Selection.Layout.EntryPoint)
	if herr != nil || want != sum {
		return nil, refuse(KindDamaged, "%s executable sha256 %s does not match the receipt inventory", plan.Selection.Destination.Executable, sum)
	}
	if rec.VerificationKind == VerificationNoneOriginOnly && rec.FetchedObject.SHA256 != sum {
		return nil, refuse(KindDamaged, "%s origin-only receipt fetched-object digest %s does not match the executable %s", plan.Selection.Destination.ReleaseDir, rec.FetchedObject.SHA256, sum)
	}
	_ = size
	_ = p
	_ = ctx
	return rec, nil
}

// sameReleaseOtherRoute reports whether digest is the plan for plan's release
// selected through another route a person can type: its exact version, latest or
// stable (CONTRACT, 09570b6b: Grok installed as stable, then asked for 1.0.46, was
// called damaged). Those plans differ only in the channel, the requested version
// and the pointer; the version, platform, source, package, checksum and layout
// they bind are the same, and the rest of revalidation still checks the release
// on disk against its receipt. A release planned from another of its official
// checksum documents is the same release too (an install planned from GitHub's API
// metadata, now planned from the release's own checksum file). An adapter that
// cannot name its pointers keeps the exact digest match.
func sameReleaseOtherRoute(p PackageProviderV2, plan *PlanV2, digest string) bool {
	routes, ok := p.(releaseRoutes)
	if !ok {
		return false
	}
	checksums := []URLRef{plan.Selection.Source.Checksums}
	if other, ok := p.(releaseChecksumRoutes); ok {
		checksums = append(checksums, other.otherChecksums(plan.Selection)...)
	}
	for _, sums := range checksums {
		for _, channel := range []string{ChannelExact, ChannelLatest, ChannelStable} {
			alt := &PlanV2{Schema: plan.Schema, Selection: plan.Selection}
			alt.Selection.Channel = channel
			alt.Selection.RequestedVersion = channel
			if channel == ChannelExact {
				alt.Selection.RequestedVersion = plan.Selection.Version
			}
			alt.Selection.Source.Checksums = sums
			alt.Selection.Source.Pointer = URLRef{State: URLStatePresent, URL: routes.routePointer(alt.Selection, channel)}
			if ComputeDigestV2(alt) == digest {
				return true
			}
		}
	}
	return false
}

type stagingAccess struct {
	root   *os.Root
	prefix string
}

func (s stagingAccess) Lstat(rel string) (fs.FileInfo, error) {
	return s.root.Lstat(filepath.Join(s.prefix, filepath.FromSlash(rel)))
}

func (s stagingAccess) OpenFile(rel string) (*os.File, error) {
	return s.root.Open(filepath.Join(s.prefix, filepath.FromSlash(rel)))
}

// InstalledReleases returns the StateInstalled releases for driver under root, the
// last installed first. It does not execute anything.
func (e *Engine) InstalledReleases(ctx context.Context, root, driver string) ([]Installed, error) {
	inv, err := e.list(ctx, root, driver)
	if err != nil {
		return nil, err
	}
	var releases []Installed
	for _, in := range inv.Installed {
		if in.Driver == driver && in.State == StateInstalled {
			releases = append(releases, in)
		}
	}
	slices.SortStableFunc(releases, func(a, b Installed) int {
		return cmp.Or(b.InstalledAt.Compare(a.InstalledAt), strings.Compare(b.Version, a.Version))
	})
	return releases, nil
}

// LatestInstalled returns the newest StateInstalled release for driver under
// root. It is used to pin a session runtime to a managed install. It does not
// execute anything.
func (e *Engine) LatestInstalled(ctx context.Context, root, driver string) (Installed, bool, error) {
	releases, err := e.InstalledReleases(ctx, root, driver)
	if err != nil || len(releases) == 0 {
		return Installed{}, false, err
	}
	return releases[0], true, nil
}
