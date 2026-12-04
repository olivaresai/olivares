// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package attestation

// --- GET /attestation -----------------------------------------------------------

// attestationDTO is the GET /attestation response: the MEASURED truth about the
// running binary, the measured ABSENCE of any release/signature, and the
// DECLARED-only pipeline. The three blocks never blur (ARCHITECTURE.md).
type attestationDTO struct {
	Binary     binaryDTO   `json:"binary"`
	Release    releaseDTO  `json:"release"`
	Pipeline   pipelineDTO `json:"pipeline"`
	CapturedAt string      `json:"captured_at"` // RFC3339 (module clock)
}

// fipsDTO is the FIPS 140-3 MODE of this process, self-verified in-process
// (SCP-09 wording: mode, never a validation claim — cmd/olivares/main.go:59-70).
type fipsDTO struct {
	Enabled bool   `json:"enabled"`
	Version string `json:"version,omitempty"`
}

// mainModDTO identifies the main module from debug.ReadBuildInfo. Under a
// go.work workspace build the version is "(devel)" with no sum — reported
// verbatim, never upgraded to a release claim.
type mainModDTO struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// sumsDTO summarizes the dependency integrity data baked into the binary:
// external deps carry h1: module sums; workspace modules do not (go.work).
type sumsDTO struct {
	ExternalDeps int    `json:"external_deps"`
	SumsPresent  bool   `json:"sums_present"`
	Note         string `json:"note"`
}

// vcsDTO reports whether the Go toolchain stamped vcs.* build settings.
// Empirically verified for this repo: it does NOT under go.work workspace
// mode, even with -buildvcs=true — the only revision signal is the ldflags
// commit and the "-dirty" suffix git describe bakes into version (Taskfile.yml:88).
type vcsDTO struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

// binaryDTO is the measured block. Version is reported verbatim: a "-dirty"
// suffix (from git describe) is the only dirty signal that exists — it is
// never converted into a boolean claim.
type binaryDTO struct {
	Version      string     `json:"version"`    // ldflags; "dev" default
	Commit       string     `json:"commit"`     // ldflags; "none" default
	BuildDate    string     `json:"build_date"` // ldflags; "unknown" default
	GoVersion    string     `json:"go_version"`
	OS           string     `json:"os"`
	Arch         string     `json:"arch"`
	FIPS140      fipsDTO    `json:"fips140"`
	SelfSHA256   string     `json:"self_sha256,omitempty"` // stream-SHA256 of os.Executable(); omitted on error
	SelfHashNote string     `json:"self_hash_note,omitempty"`
	MainModule   mainModDTO `json:"main_module"`
	ModuleSums   sumsDTO    `json:"module_sums"`
	VCSStamp     vcsDTO     `json:"vcs_stamp"`
	Status       string     `json:"status"` // always "measured"
}

// tlogDTO is the transparency-log posture: the native verifier never claims
// Rekor inclusion (core/secure/modelsign), so verified is constant false.
type tlogDTO struct {
	Verified bool   `json:"verified"`
	Note     string `json:"note"`
}

// provenanceDTO is the EPISTEMIC CLASS of the release verdict beside it: what kind
// of evidence the verdict rests on, and whether anything authenticated it.
//
// kind is the constant "self_declared" and attested is constant false, and that is
// NOT the defect PR #730 fixed — it is the opposite of it. published/status were
// constant because a fact the binary CAN read (its own link-time stamps) was never
// read; these two are constant because the fact they describe is not reachable from
// a running process AT ALL: every anchor it holds was chosen by whoever linked it,
// and the detached signature over checksums.txt is not carried inside the binary.
// The shape is the one this DTO already uses for exactly this situation —
// tlogDTO.Verified is a constant false with a note saying why (no Rekor claim is
// ever fabricated). If an out-of-band pin ever gives a running binary something it
// did not choose, this is the field that stops being constant.
type provenanceDTO struct {
	Kind     string `json:"kind"`     // "self_declared"
	Attested bool   `json:"attested"` // false: nothing outside the linker vouched for the facts below
	Note     string `json:"note"`
}

// releaseDTO is the MEASURED release block: whether the binary answering this
// request carries the release build's link-time identity — an orderable main.version
// stamp and an embedded OTA anchor (see the block comment above measuredRelease). It
// used to be a measured ABSENCE with no inputs at all, which meant a real release
// reported itself unpublished. verifier_available is true BY CONSTRUCTION (the
// binary links core/secure/modelsign.VerifyAttestation — see the compile-time
// reference in attestation.go), so the capability claim is compile-time-proven,
// not asserted.
//
// SEALED vs ATTESTED. published/status/reason are the SEAL: what the link-time facts
// say. provenance is the ATTESTATION dimension, and it says nothing authenticated
// them. Read together they claim exactly what a running process can support and no
// more — a binary forged with two -ldflags values reaches published:true, and says so
// about itself in provenance.note on the same response.
type releaseDTO struct {
	Published bool `json:"published"`
	// Status is "not_published" for every build that is not a release — which is
	// every source build, and was every build in existence when this block was
	// written — and "published" once both link-time facts are present.
	Status string `json:"status"`
	// Reason names WHICH fact decided the verdict; it is not boilerplate.
	Reason string `json:"reason"`
	// Provenance travels in BOTH polarities: the class of evidence does not change
	// with the verdict, and a consumer that reads published without it is reading
	// half the sentence.
	Provenance provenanceDTO `json:"provenance"`
	// SignatureStatus is "not_verified" in BOTH states and never flips with
	// Published: the detached signature over checksums.txt is not inside the
	// binary, so a running process cannot check its own. Only SignatureReason
	// differs, because "no release artifacts exist" is false on a published one.
	SignatureStatus   string  `json:"signature_status"`
	SignatureReason   string  `json:"signature_reason"`
	VerifierAvailable bool    `json:"verifier_available"`
	TransparencyLog   tlogDTO `json:"transparency_log"`
}

// pipelineDTO is the DECLARED block: the release workflows exist in the source
// tree the binary was built from; the running process cannot observe
// repository or CI state, so this never claims more than "declared".
type pipelineDTO struct {
	Workflows []string `json:"workflows"`
	Status    string   `json:"status"` // "declared"
	Note      string   `json:"note"`
}
