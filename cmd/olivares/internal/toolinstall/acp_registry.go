// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// An agent of the official ACP Registry (https://agentclientprotocol.com) is installed from
// its registry entry as this build's snapshot records it (core/driverfacts acp_registry.json):
// the vendor's own archive for this platform, refused unless its SHA-256 and length are the
// ones the snapshot holds. Nothing is read from the registry at install time, and only the
// snapshot's version is installable: latest, stable and that exact version are one plan.
//
// The archive is placed whole under lib/<program>, because an agent may run beside files it
// ships (Antigravity's server and its helper); bin/<program> is a fixed wrapper that runs
// the registry's command there. A confined session reads lib/<program> through the shared
// grant for the program beside bin (modules/sessions/confine programLibrary).
const (
	LayoutIDRegistryPackageV1      = "acp-registry-package-v1"
	PackagePolicyRegistryArchiveV1 = "acp-registry-archive-v1"
	VerificationRegistrySHA256     = "acp-registry-sha256"

	registryMaxArchive  = int64(maxV2FetchedBytes)
	registryMaxExpanded = int64(3 << 30)
	registryMaxMember   = int64(1 << 30)
	registryMaxMembers  = 16384
)

// registryPlatforms maps the host architecture to the registry's platform word.
var registryPlatforms = map[string]string{"amd64": "linux-x86_64", "arm64": "linux-aarch64"}

// RegistryArchive installs one registry agent: a driverfacts row whose Installer is
// InstallRegistry.
type RegistryArchive struct {
	driver, program string
	entry           driverfacts.RegistryEntry
	fetch           fetcher
	probeBudget     time.Duration
}

// registryRow returns the row and snapshot entry of a registry agent, or false for any
// other driver. Tests replace it with stand-in agents served by a local origin.
var registryRow = func(driver string) (driverfacts.Facts, driverfacts.RegistryEntry, bool) {
	facts, ok := driverfacts.Lookup(driver)
	if !ok || facts.Installer != driverfacts.InstallRegistry {
		return driverfacts.Facts{}, driverfacts.RegistryEntry{}, false
	}
	entry, ok := driverfacts.Registry(facts.Registry)
	return facts, entry, ok
}

// registryDriver reports whether driver is installed from the ACP Registry.
func registryDriver(driver string) bool {
	_, _, ok := registryRow(driver)
	return ok
}

// NewRegistryArchive returns the installer of a registry agent. A row without its snapshot
// entry is a build defect (core/driverfacts TestRegistrySnapshotHoldsEveryRegistryRow).
func NewRegistryArchive(driver string, client *http.Client) *RegistryArchive {
	facts, entry, ok := registryRow(driver)
	if !ok {
		panic(fmt.Sprintf("toolinstall: %q is not an ACP Registry agent of this build", driver))
	}
	if client == nil {
		client = NewHTTPClient()
	}
	return &RegistryArchive{driver: driver, program: facts.Program, entry: entry, fetch: fetcher{client: client}, probeBudget: 60 * time.Second}
}

func (r *RegistryArchive) Key() string { return r.driver }
func (r *RegistryArchive) VerificationLevel() string {
	if registryNPMDriver(r.driver) {
		return VerificationRegistryNPMSRI
	}
	return VerificationRegistrySHA256
}

// registryBuild is the snapshot's build for a registry platform word.
func registryBuild(driver, vendor string) (driverfacts.RegistryBuild, string, bool) {
	facts, entry, ok := registryRow(driver)
	if !ok {
		return driverfacts.RegistryBuild{}, "", false
	}
	b, ok := entry.Linux[vendor]
	return b, facts.Program, ok
}

// registryLibDir is where the archive is placed; registryLauncher, the registry's command in it.
func registryLibDir(program string) string { return "lib/" + program }
func registryLauncher(program string, b driverfacts.RegistryBuild) string {
	return registryLibDir(program) + "/" + b.CmdPath()
}

// registryWrapperScript is the one file this installer writes.
func registryWrapperScript(program string, b driverfacts.RegistryBuild) string {
	return "#!/bin/sh\nexec \"$(dirname \"$0\")/../" + registryLauncher(program, b) + "\" \"$@\"\n"
}

// registryLayout is the one layout of a registry agent on a platform: the wrapper, the
// archive's directory and the registry's command inside it.
func registryLayout(driver, vendor string) (ExpectedLayout, bool) {
	b, program, ok := registryBuild(driver, vendor)
	if !ok {
		return ExpectedLayout{}, false
	}
	members := []ExpectedMember{
		{Path: "bin", Kind: MemberKindDirectory, Role: MemberRoleArchiveOnly, FinalMode: v2ModeExec},
		{Path: "bin/" + program, Kind: MemberKindRegular, Role: MemberRoleArchiveOnly, FinalMode: v2ModeExec},
		{Path: "lib", Kind: MemberKindDirectory, Role: MemberRoleArchiveOnly, FinalMode: v2ModeExec},
		{Path: registryLibDir(program), Kind: MemberKindDirectory, Role: MemberRoleArchiveOnly, FinalMode: v2ModeExec},
		{Path: registryLauncher(program, b), Kind: MemberKindRegular, Role: MemberRoleArchiveOnly, FinalMode: v2ModeExec},
	}
	return ExpectedLayout{ID: LayoutIDRegistryPackageV1, Variant: driver, EntryPoint: "bin/" + program, Members: members,
		Limits: ExtractionLimits{MaxCompressedBytes: registryMaxArchive, MaxExpandedBytes: registryMaxExpanded, MaxMembers: registryMaxMembers, MaxMemberBytes: registryMaxMember}}, true
}

// registryMember is the confinement rule for every installed path of a registry agent.
func registryMember(driver, name string) bool {
	facts, _, ok := registryRow(driver)
	if !ok || facts.Program == "" {
		return false
	}
	lib := registryLibDir(facts.Program)
	return name == "bin" || name == "bin/"+facts.Program || name == "lib" || name == lib || strings.HasPrefix(name, lib+"/")
}

// registryOrigins are the origins an archive may be fetched from: its own, and for a GitHub
// release download the asset host GitHub redirects it to.
func registryOrigins(archive string) ([]string, RedirectPolicyV2, error) {
	origin, err := canonicalOrigin(archive)
	if err != nil {
		return nil, RedirectPolicyV2{}, err
	}
	if origin == "https://github.com" {
		assets := []string{"https://objects.githubusercontent.com", "https://release-assets.githubusercontent.com"}
		return append([]string{origin}, assets...), RedirectPolicyV2{MaxHops: 3, AllowedOrigins: assets}, nil
	}
	return []string{origin}, RedirectPolicyV2{MaxHops: 0, AllowedOrigins: []string{}}, nil
}

func (r *RegistryArchive) ResolveV2(_ context.Context, req RequestV2) (*PlanV2, *ResolvedMaterialV2, error) {
	if req.Driver != r.driver || req.Source != "" {
		return nil, nil, refuse(KindUnsupportedSource, "%s installs only the ACP Registry build this server carries", r.driver)
	}
	platform, vendor, err := PlatformV2For(r.driver, Platform{OS: req.Platform.OS, Arch: req.Platform.Arch})
	if err != nil {
		return nil, nil, err
	}
	if req.Platform.Libc != "" {
		return nil, nil, refuse(KindUnsupportedPlatform, "the ACP Registry build of %s has no libc variant", r.driver)
	}
	switch requested := strings.TrimSpace(req.Version); {
	case requested == ChannelLatest || requested == ChannelStable:
	case !ValidVersion(requested):
		return nil, nil, refuse(KindInvalidRequest, "select latest, stable or an exact version")
	case requested != r.entry.Version:
		return nil, nil, refuse(KindVersionUnknown, "this server carries %s %s from the ACP Registry; %s has no recorded digest", r.driver, r.entry.Version, requested)
	}
	layout, _ := registryLayout(r.driver, vendor)
	form, err := registrySelectionForm(r.driver, vendor)
	if err != nil {
		return nil, nil, err
	}
	sel := SelectionV2{
		Driver: r.driver, Channel: ChannelExact, RequestedVersion: r.entry.Version, Version: r.entry.Version,
		Platform: platform, VendorPlatform: vendor,
		Source: SourcePolicyV2{
			Kind: SourceOfficial, Pointer: URLRef{State: URLStateAbsent}, Checksums: URLRef{State: URLStateAbsent},
			Package: URLRef{State: URLStatePresent, URL: form.url}, Proofs: []ProofLocator{},
			AllowedOrigins: form.origins, Redirects: form.redirects,
		},
		FetchedObject:    form.object,
		Layout:           layout,
		RequiredSubjects: []SubjectExpectation{},
		PackagePolicyID:  form.policy,
		Verification:     VerificationProfileV2{Kind: form.verification},
		Destination:      destinationFor(req.DestRoot, r.driver, r.entry.Version, vendor, r.program),
	}
	plan := &PlanV2{Schema: PlanSchemaV2, Selection: sel}
	if err := plan.validate(); err != nil {
		return nil, nil, err
	}
	plan.Digest = ComputeDigestV2(plan)
	return plan, &ResolvedMaterialV2{Pointer: ResolvedObjectV2{State: URLStateAbsent}, Checksums: ResolvedObjectV2{State: URLStateAbsent}, Proofs: []ResolvedProofV2{}}, nil
}

// validateRegistrySelection is the closed form of a registry agent's plan: exactly the
// snapshot's build for the plan's platform, its digest and length, its origin, the fixed
// layout, and no pointer, checksum document, proof or publisher-signature claim.
func (s SelectionV2) validateRegistrySelection() error {
	plat, vendor, err := PlatformV2For(s.Driver, Platform{OS: s.Platform.OS, Arch: s.Platform.Arch})
	if err != nil {
		return err
	}
	if s.Platform != plat || s.VendorPlatform != vendor {
		return refuse(KindInvalidRequest, "%s platform does not match the registry's platform words", s.Driver)
	}
	_, entry, _ := registryRow(s.Driver)
	layout, _ := registryLayout(s.Driver, vendor)
	form, err := registrySelectionForm(s.Driver, vendor)
	if err != nil {
		return err
	}
	switch {
	case s.PackagePolicyID != form.policy || s.Verification.Kind != form.verification || s.Verification.Cosign != nil:
		return refuse(KindInvalidRequest, "%s requires the ACP Registry policy of its form without a publisher signature claim", s.Driver)
	case s.Channel != ChannelExact || s.Version != entry.Version:
		return refuse(KindInvalidRequest, "%s plans name the registry version this server carries, %s", s.Driver, entry.Version)
	case !reflect.DeepEqual(s.Layout, layout):
		return refuse(KindInvalidRequest, "%s layout must match its fixed policy", s.Driver)
	case s.FetchedObject != form.object:
		return refuse(KindInvalidRequest, "%s archive digest and size must be the registry's", s.Driver)
	case s.Source.Kind != SourceOfficial || s.Source.Package != (URLRef{State: URLStatePresent, URL: form.url}):
		return refuse(KindInvalidRequest, "%s archive address must be the registry's", s.Driver)
	case s.Source.Pointer.State != URLStateAbsent || s.Source.Checksums.State != URLStateAbsent || len(s.Source.Proofs) != 0 || len(s.RequiredSubjects) != 0:
		return refuse(KindInvalidRequest, "%s has no pointer, checksum document or proof: the digest is the registry's", s.Driver)
	case !reflect.DeepEqual(s.Source.AllowedOrigins, form.origins) || !reflect.DeepEqual(s.Source.Redirects, form.redirects):
		return refuse(KindInvalidRequest, "%s may be fetched only from the archive's own origin", s.Driver)
	}
	return nil
}

// registryForm is what a plan of a registry agent binds, by its distribution: the
// archive's address, digest and length for a binary build; for an npm package, the
// agent's own tarball as the address, the npm registry as the one origin, and the exact
// length of the verified tarballs' stream (each bound by its own integrity).
type registryForm struct {
	url                  string
	origins              []string
	redirects            RedirectPolicyV2
	object               FetchedObjectExpectation
	policy, verification string
}

func registrySelectionForm(driver, vendor string) (registryForm, error) {
	if n, pkgs, ok := registryNPMPackages(driver, vendor); ok {
		var url string
		for _, p := range pkgs {
			if err := requirePresentOrigin(p.Tarball, p.Path+" tarball", registryNPMOrigin); err != nil {
				return registryForm{}, err
			}
			if p.Path == driverfacts.NPMPackagePath(n.Package) {
				url = p.Tarball
			}
		}
		size := registryNPMStreamSize(pkgs)
		if url == "" || size > registryMaxArchive {
			return registryForm{}, refuse(KindInvalidRequest, "%s has no npm package of its own, or its packages exceed %d bytes", driver, registryMaxArchive)
		}
		return registryForm{url: url, origins: []string{registryNPMOrigin}, redirects: RedirectPolicyV2{MaxHops: 0, AllowedOrigins: []string{}},
			object: FetchedObjectExpectation{DigestState: DigestStateUnknown, SizeState: SizeStateExact, Size: size, MaxSize: registryMaxArchive},
			policy: PackagePolicyRegistryNPMV1, verification: VerificationRegistryNPMSRI}, nil
	}
	b, _, ok := registryBuild(driver, vendor)
	if !ok {
		return registryForm{}, refuse(KindUnsupportedPlatform, "the ACP Registry has no %s build of %s", vendor, driver)
	}
	origins, redirects, err := registryOrigins(b.Archive)
	if err != nil {
		return registryForm{}, err
	}
	return registryForm{url: b.Archive, origins: origins, redirects: redirects,
		object: FetchedObjectExpectation{DigestState: DigestStateExact, SHA256: b.SHA256, SizeState: SizeStateExact, Size: b.Size, MaxSize: registryMaxArchive},
		policy: PackagePolicyRegistryArchiveV1, verification: VerificationRegistrySHA256}, nil
}

// registryVendorOf is the registry platform word a registry layout was made for.
func registryVendorOf(l ExpectedLayout) string {
	for _, vendor := range registryPlatforms {
		if want, ok := registryLayout(l.Variant, vendor); ok && reflect.DeepEqual(l, want) {
			return vendor
		}
	}
	return ""
}

func validateRegistryLayout(l ExpectedLayout) error {
	for _, vendor := range registryPlatforms {
		if want, ok := registryLayout(l.Variant, vendor); ok && reflect.DeepEqual(l, want) {
			return nil
		}
	}
	return refuse(KindInvalidRequest, "layout is not the registry layout of %q", l.Variant)
}

func (r *RegistryArchive) FetchV2(ctx context.Context, plan *PlanV2, w io.Writer) (FetchedObjectObserved, error) {
	if err := plan.validate(); err != nil {
		return FetchedObjectObserved{}, err
	}
	if registryNPMDriver(r.driver) {
		return r.fetchRegistryNPM(ctx, plan, w)
	}
	expected := plan.Selection.FetchedObject
	f := r.fetch.confine(plan.Selection.Source.Redirects, plan.Selection.Source.AllowedOrigins)
	return f.exactSizeHash(ctx, plan.Selection.Source.Package.URL, expected.SHA256, expected.Size, expected.MaxSize, w)
}

// PlaceV2 writes no member until the whole fetched object matches the registry's digest.
// The same open file is hashed and then read as the archive, so no other file can take its
// place between the two.
func (r *RegistryArchive) PlaceV2(ctx context.Context, plan *PlanV2, root *os.Root, staging, fetched string) (*ObservedPayloadInventory, error) {
	if err := plan.validate(); err != nil {
		return nil, err
	}
	f, err := root.Open(fetched)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if n, pkgs, ok := registryNPMPackages(r.driver, plan.Selection.VendorPlatform); ok {
		if info, err := f.Stat(); err != nil || info.Size() != plan.Selection.FetchedObject.Size {
			return nil, refuse(KindSizeMismatch, "the fetched packages of %s are not the length the plan binds", r.driver)
		}
		b, _, _ := registryBuild(r.driver, plan.Selection.VendorPlatform)
		return placeRegistryNPM(ctx, root, staging, f, r.program, n, pkgs, b, plan.Selection.Layout, nodeProgram(plan.Selection.Destination.Root, plan.Selection.Platform))
	}
	hash := sha256.New()
	size, err := io.Copy(hash, archiveContextReader{ctx: ctx, reader: f})
	if err != nil {
		return nil, err
	}
	want := plan.Selection.FetchedObject
	if hex.EncodeToString(hash.Sum(nil)) != want.SHA256 || size != want.Size {
		return nil, refuse(KindDigestMismatch, "archive does not match the ACP Registry digest of %s", r.driver)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	b, _, _ := registryBuild(r.driver, plan.Selection.VendorPlatform)
	return extractRegistryPackage(ctx, root, staging, f, size, r.program, b, plan.Selection.Layout)
}

// registryFormat is the archive's kind, from its address's path: a zip, a gzip or bzip2
// tarball, or the program itself.
func registryFormat(archive string) string {
	u, err := url.Parse(archive)
	if err != nil {
		return ""
	}
	name := strings.ToLower(path.Base(u.Path))
	switch {
	case strings.HasSuffix(name, ".zip"):
		return "zip"
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(name, ".tar.bz2"):
		return "tar.bz2"
	case strings.HasSuffix(name, ".tar.xz"), strings.HasSuffix(name, ".tar.zst"), strings.HasSuffix(name, ".tar"), strings.HasSuffix(name, ".7z"):
		return ""
	}
	return "raw"
}

// registryPlacer writes members under lib/<program>. It accepts regular files and
// directories at confined paths; a link, special file or repeated path refuses the whole
// archive. A file is 0755 when the archive marks it executable, else 0644; the registry's
// command is always 0755.
type registryPlacer struct {
	ctx      context.Context
	root     *os.Root
	lib      string
	limits   ExtractionLimits
	command  string
	seen     map[string]bool
	modes    map[string]os.FileMode
	expanded int64
	members  int
}

func (p *registryPlacer) dir(name string) error {
	if err := p.count(name); err != nil {
		return err
	}
	return ensureDirAll(p.root, filepath.Join(p.lib, filepath.FromSlash(name)), 0o755)
}

func (p *registryPlacer) count(name string) error {
	if p.members++; p.members > p.limits.MaxMembers {
		return refuse(KindResponseTooLarge, "archive member count exceeds policy")
	}
	if p.seen[name] {
		return refuse(KindManifestInvalid, "duplicate archive member %q", name)
	}
	p.seen[name] = true
	return nil
}

func (p *registryPlacer) file(name string, size int64, executable bool, src io.Reader) error {
	if err := p.count(name); err != nil {
		return err
	}
	if size < 0 || size > p.limits.MaxMemberBytes || p.expanded > p.limits.MaxExpandedBytes-size {
		return refuse(KindResponseTooLarge, "archive member %q or the expanded size exceeds policy", name)
	}
	p.expanded += size
	relative := filepath.Join(p.lib, filepath.FromSlash(name))
	if err := ensureDirAll(p.root, filepath.Dir(relative), 0o755); err != nil {
		return err
	}
	target, err := p.root.OpenFile(relative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return refuse(KindManifestInvalid, "archive member %q conflicts with another", name)
	}
	if err != nil {
		return refuse(KindDestinationNotWritable, "create %q: %v", name, err)
	}
	var writeErr error
	n, copyErr := io.Copy(&cursorWriter{w: target, err: &writeErr}, io.LimitReader(archiveContextReader{ctx: p.ctx, reader: src}, size+1))
	syncErr := target.Sync()
	closeErr := target.Close()
	switch {
	case writeErr != nil:
		return refuse(KindDestinationNotWritable, "write %q: %v", name, writeErr)
	case p.ctx.Err() != nil:
		return p.ctx.Err()
	case copyErr != nil:
		return refuse(KindManifestInvalid, "archive member %q is damaged: %v", name, copyErr)
	case n != size:
		return refuse(KindSizeMismatch, "archive member %q is %d bytes, not the %d its header says", name, n, size)
	case syncErr != nil:
		return syncErr
	case closeErr != nil:
		return closeErr
	}
	mode := os.FileMode(0o644)
	if executable || name == p.command {
		mode = 0o755
	}
	p.modes[relative] = mode
	return nil
}

func extractRegistryPackage(ctx context.Context, root *os.Root, prefix string, archive *os.File, size int64, program string, b driverfacts.RegistryBuild, layout ExpectedLayout) (*ObservedPayloadInventory, error) {
	p := &registryPlacer{ctx: ctx, root: root, lib: filepath.Join(prefix, filepath.FromSlash(registryLibDir(program))), limits: layout.Limits,
		command: b.CmdPath(), seen: map[string]bool{}, modes: map[string]os.FileMode{}}
	if err := ensureDirAll(root, p.lib, 0o755); err != nil {
		return nil, err
	}
	var err error
	switch registryFormat(b.Archive) {
	case "zip":
		err = p.zip(archive, size)
	case "tar.gz":
		var gz *gzip.Reader
		if gz, err = gzip.NewReader(archiveContextReader{ctx: ctx, reader: archive}); err != nil {
			return nil, refuse(KindManifestInvalid, "invalid gzip archive: %v", err)
		}
		defer gz.Close()
		err = p.tar(gz)
	case "tar.bz2":
		err = p.tar(bzip2.NewReader(archiveContextReader{ctx: ctx, reader: archive}))
	case "raw":
		err = p.file(b.CmdPath(), size, true, archive)
	default:
		return nil, refuse(KindManifestInvalid, "the archive format of %s is not one this installer reads", b.Archive)
	}
	if err != nil {
		return nil, err
	}
	if !p.seen[b.CmdPath()] {
		return nil, refuse(KindManifestInvalid, "the archive has no %s, the registry's command", b.CmdPath())
	}
	wrapper := filepath.Join(prefix, "bin", program)
	if err := ensureDirAll(root, filepath.Dir(wrapper), 0o755); err != nil {
		return nil, err
	}
	if err := writeFileExcl(root, wrapper, []byte(registryWrapperScript(program, b)), 0o755); err != nil {
		return nil, err
	}
	p.modes[wrapper] = 0o755
	for relative, mode := range p.modes {
		if err := root.Chmod(relative, mode); err != nil {
			return nil, err
		}
	}
	inv, err := inventoryReleaseArchive(ctx, root, prefix, layout.Variant, layout.Limits)
	if err != nil {
		return nil, err
	}
	return requireArchiveMembers(inv, layout)
}

func (p *registryPlacer) zip(archive io.ReaderAt, size int64) error {
	z, err := zip.NewReader(archive, size)
	if err != nil {
		return refuse(KindManifestInvalid, "invalid zip archive: %v", err)
	}
	for _, entry := range z.File {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		name, err := releaseArchivePath(entry.Name)
		if err != nil || name == "" {
			return refuse(KindManifestInvalid, "unsafe zip member %q", entry.Name)
		}
		mode := entry.Mode()
		switch {
		case mode.IsDir():
			err = p.dir(name)
		case mode.IsRegular():
			if entry.UncompressedSize64 > uint64(p.limits.MaxMemberBytes) {
				return refuse(KindResponseTooLarge, "zip member %q exceeds the size policy", name)
			}
			var src io.ReadCloser
			if src, err = entry.Open(); err != nil {
				return refuse(KindManifestInvalid, "zip member %q: %v", name, err)
			}
			err = p.file(name, int64(entry.UncompressedSize64), mode&0o111 != 0, src)
			if closeErr := src.Close(); err == nil && closeErr != nil {
				err = refuse(KindManifestInvalid, "zip member %q fails its checksum", name)
			}
		default:
			return refuse(KindManifestInvalid, "zip member %q is a link or special file", name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *registryPlacer) tar(decompressed io.Reader) error {
	decoded := &io.LimitedReader{R: decompressed, N: p.limits.MaxExpandedBytes + 1}
	tr := tar.NewReader(archiveContextReader{ctx: p.ctx, reader: decoded})
	for {
		hdr, err := tr.Next()
		if decoded.N == 0 {
			return refuse(KindResponseTooLarge, "decoded archive exceeds policy")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return refuse(KindManifestInvalid, "read archive: %v", err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, err := releaseArchivePath(hdr.Name)
		if err != nil {
			return refuse(KindManifestInvalid, "unsafe archive member %q", hdr.Name)
		}
		if name == "" {
			continue // the archive's own root, "./"
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = p.dir(name)
		case tar.TypeReg: // tar.Reader.Next reports a legacy TypeRegA member as TypeReg (TypeDir with a trailing slash)
			err = p.file(name, hdr.Size, hdr.Mode&0o111 != 0, tr)
		default:
			return refuse(KindManifestInvalid, "archive member %q is a link or special file", name)
		}
		if err != nil {
			return err
		}
	}
	// Reading on to the end checks the compressed stream's own trailer.
	if _, err := io.Copy(io.Discard, decoded); err != nil {
		return refuse(KindManifestInvalid, "read archive: %v", err)
	}
	if decoded.N == 0 {
		return refuse(KindResponseTooLarge, "decoded archive exceeds policy")
	}
	return nil
}

func (r *RegistryArchive) VerifyPayload(ctx context.Context, access PayloadAccess, inv *ObservedPayloadInventory, policy PackagePolicyV2) error {
	form, err := registrySelectionForm(r.driver, registryVendorOf(policy.Layout))
	if err != nil {
		return err
	}
	if policy.ID != form.policy || policy.Verification.Kind != form.verification || policy.Layout.ID != LayoutIDRegistryPackageV1 || policy.Layout.Variant != r.driver || len(policy.RequiredSubjects) != 0 {
		return refuse(KindInvalidRequest, "%s verification policy mismatch", r.driver)
	}
	return verifyReleaseArchiveInventory(ctx, access, inv, r.driver, policy.Layout.Limits)
}

// verifyRegistryReceipt re-reads every installed file against the receipt: damage to a file
// the agent ships beside its command is damage, not only damage to the command.
func verifyRegistryReceipt(ctx context.Context, root *os.Root, prefix string, rec *ReceiptV2) error {
	if !registryDriver(rec.Driver) {
		return refuse(KindDamaged, "%s receipt has a different verification policy", rec.Driver)
	}
	layout, ok := registryLayout(rec.Driver, rec.VendorPlatform)
	form, err := registrySelectionForm(rec.Driver, rec.VendorPlatform)
	if !ok || err != nil {
		return refuse(KindDamaged, "%s receipt names a platform this server does not carry", rec.Driver)
	}
	if rec.PackagePolicyID != form.policy || rec.VerificationKind != form.verification {
		return refuse(KindDamaged, "%s receipt has a different verification policy", rec.Driver)
	}
	// The receipt must name the build this server carries, as revalidation does: a receipt of
	// another version, digest or length is not this release's, whatever files it lists. An
	// npm agent's stream has no one digest (each package had its own); its length is exact.
	b, program, _ := registryBuild(rec.Driver, rec.VendorPlatform)
	if _, entry, _ := registryRow(rec.Driver); rec.Version != entry.Version || rec.FetchedObject.Size != form.object.Size ||
		(form.object.DigestState == DigestStateExact && rec.FetchedObject.SHA256 != form.object.SHA256) {
		return refuse(KindDamaged, "%s receipt differs from the ACP Registry build this server carries", rec.Driver)
	}
	inv, err := inventoryReleaseArchive(ctx, root, prefix, rec.Driver, layout.Limits)
	if err != nil {
		return err
	}
	if _, err := requireArchiveMembers(inv, layout); err != nil {
		return refuse(KindDamaged, "%s release is incomplete: %v", rec.Driver, err)
	}
	if !receiptMembersMatch(inv.Members, rec.Payload.Members, layout) {
		return refuse(KindDamaged, "%s files do not match the receipt inventory", rec.Driver)
	}
	// The wrapper is the one file this installer writes: it must be exactly that script.
	// An npm agent's launcher runs a Node.js installed with it (this build's pin or an
	// earlier one still in place), or, placed where none was, the host's (an install from
	// before the pinned Node.js): each is this installer's.
	wants := []string{registryWrapperScript(program, b)}
	if n, _, ok := registryNPMPackages(rec.Driver, rec.VendorPlatform); ok {
		wants = []string{registryNPMLauncher(program, n, b, "")}
		if nodePinned(rec.Platform) {
			for _, node := range placedNodes(rec.Destination.Root) {
				wants = append(wants, registryNPMLauncher(program, n, b, node))
			}
		}
	}
	wrapper, err := root.ReadFile(filepath.Join(prefix, "bin", program))
	if err != nil || !slices.Contains(wants, string(wrapper)) {
		return refuse(KindDamaged, "%s wrapper is not the one this installer writes", rec.Driver)
	}
	return nil
}

// Probe runs the installed program with --version, confined, and reads its version
// (registryProbeVersion). The budget is long: a large single-file server unpacks itself
// before it answers (Antigravity 1.5.0 took 4.3 s). Python's warnings are off, because
// a Python-built agent can warn on stderr before it answers (Antigravity 1.5.0 prints a
// SyntaxWarning of its bundled libraries), and the first line is what a person reads.
func (r *RegistryArchive) Probe(ctx context.Context, exe, scratch, want string) (ProbeReport, error) {
	if registryNPMDriver(r.driver) {
		return r.probeNPM(ctx, exe, scratch, want)
	}
	home := filepath.Join(scratch, "home")
	tmp := filepath.Join(scratch, "tmp")
	for _, dir := range []string{home, tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return ProbeReport{}, refuse(KindProbeFailed, "prepare probe home: %v", err)
		}
	}
	report, err := runProbe(ctx, probeSpec{Exe: exe, Args: []string{"--version"}, Dir: home, Write: []string{scratch}, Budget: r.probeBudget, Grace: 3 * time.Second,
		Env: []string{"HOME=" + home, "TMPDIR=" + tmp, "PATH=/usr/bin:/bin", "TERM=dumb", "LANG=C.UTF-8", "PYTHONWARNINGS=ignore"}})
	if err != nil {
		return report, err
	}
	got := registryProbeVersion(report.Output)
	if got == "" || (want != "" && got != want) {
		return report, refuse(KindProbeMismatch, "%s --version does not report the selected %s release", exe, r.driver)
	}
	return report, nil
}

// registryProbeVersion reads the release from --version output: the value of a "Build
// label:" line (Antigravity prints its build date and toolchain first), else the first
// version in the output, as for the other tools.
// ponytail: one rule for every registry agent, measured on Antigravity only; an agent whose
// output it misreads is refused at install (KindProbeMismatch), never installed as another
// version. Upgrade trigger: the first agent it refuses.
func registryProbeVersion(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if label, ok := strings.CutPrefix(strings.TrimSpace(line), "Build label:"); ok {
			if label = strings.TrimSpace(label); ValidVersion(label) {
				return label
			}
			return ""
		}
	}
	return firstVersionToken(output)
}

// DefaultPaths are the usual local prefixes; an executable found there is only observed,
// never run, unless it is registered or named.
func (r *RegistryArchive) DefaultPaths(home string) []string {
	paths := []string{"/usr/local/bin/" + r.program}
	if filepath.IsAbs(home) {
		paths = append(paths, filepath.Join(home, ".local", "bin", r.program))
	}
	return paths
}

var _ PackageProviderV2 = (*RegistryArchive)(nil)
