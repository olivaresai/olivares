// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/release"
)

// appliedbinary.go keeps an OTA-applied release across a container recreate.
//
// A container's image is immutable and its data volume is not, so `olivares upgrade` run in a
// container installs into the volume (<data-dir>/ota/) and every start of the image binary hands
// over to that release when it is newer. The volume is writable by the engine, so nothing in it
// is trusted on its own: a hand-over verifies the signed manifest, the artifact digest and the
// binary it is about to execute against the OTA key embedded in the image binary.
//
// Proving that the applied binary is the one the artifact holds means unpacking the artifact, which
// costs a second of CPU and a gigabyte of memory for a 170 MB binary, and a health probe runs
// `olivares readyz` every few seconds. So a proof is remembered, in the container's temporary
// directory (appliedStamp): not in the volume, which its writer can edit, and emptied by a recreate.
// A command skips the unpack only while the stamp names the manifest and the applied binary's
// identity (device, inode, size, mtime, ctime) exactly as they are now and the binary still hashes
// to the digest the proof found; otherwise it unpacks. The identity alone does not prove the bytes:
// a rewrite within one tick of a coarse filesystem clock keeps all of it.
//
// ponytail: the evidence is checked against the image's key and the image's version, not against a
// floor kept where the volume's writer cannot reach, and only the signature and the version are
// decided from the manifest. A writer of the volume can therefore replace the release with any
// other validly signed one at the image's version or above (an older release, an expired one, the
// other edition's build). The hand-over runs the open file it hashed (leaseSlot), the applied binary
// starts itself again from the image it runs (coreconfine.SelfImage) or through the image's own
// binary (reexecBinary), and an upgrade runs the open files it proved (probeOpenFile). That writer is
// the engine's own account: another one that may write in the volume is kept out by ota, which is
// the engine's own directory or the release in it is ignored (pinAppliedDir). It can also make every command unpack the artifact, by keeping the
// proof from forming. The data directory is read from the arguments, as the commands read it, not
// from the parsed command. Code running in the container as the engine's uid can also write the
// stamp, and is run by commands until the container is recreated; another user's stamp is not
// read. While the volume also holds a live activation of a licensed edition, a licensed release
// recorded there runs even when it is older than the image (keepsLicensedBuild): that writer can
// then also pick an older validly signed licensed release. Upgrade trigger: a store the engine's own uid cannot write (a read-only mount, or the key
// held outside the volume).
//
// <data-dir>/ota/olivares              the applied binary (derived from the artifact; healed on start)
// <data-dir>/ota/release.json          the signed manifest the artifact was verified against, its
//                                      detached signature and the binary's digest, in ONE file so
//                                      the evidence changes atomically
// <data-dir>/ota/artifact-<sha256>     the artifact archive whose SHA-256 the manifest signs; the name
//                                      carries the digest so a new one never overwrites the one the
//                                      current release.json points to

const (
	appliedDirName     = "ota"
	appliedReleaseName = "release.json"
	appliedArtifactPfx = "artifact-"
	maxEvidenceBytes   = 1 << 20 // release.json holds a manifest, a signature and a digest
	maxStampBytes      = 4 << 10
	// probeArg0 is the name `olivares upgrade` runs its version probes under (argv[0], nothing else
	// reads it): a binary it is about to decide about must answer for itself and never hand over to
	// the applied release.
	probeArg0 = "olivares-upgrade-probe"
)

// appliedEvidence is release.json: the verified manifest bytes, their detached signature and the
// SHA-256 of the binary the artifact held when it was unpacked. The digest is a hint, never a
// reason to run a file: it is only trusted to say "the image is this very build", where being
// wrong runs the image, and an unpack must find the same digest in the artifact before it counts.
type appliedEvidence struct {
	Manifest     []byte `json:"manifest"`
	Signature    []byte `json:"signature"`
	BinarySHA256 string `json:"binary_sha256"`
	// Edition is the licensed edition the release was installed for (engineer, business or
	// enterprise), "" for a Community release. The channel manifest does not say it, so the
	// installer records what it asked the entitled channel for. It only decides whether an applied
	// release older than the image still runs on a live activation (keepLicensedBuild).
	Edition string `json:"edition,omitempty"`
}

// appliedStamp is what a full verification leaves in the container's temporary directory.
type appliedStamp struct {
	Manifest string `json:"manifest"` // SHA-256 of the signed manifest bytes the binary was derived for
	Slot     string `json:"slot"`     // slotIdentity of the applied binary when it was proved
	SHA256   string `json:"sha256"`   // digest of that binary
}

// inContainer reports a Docker or Podman container, where the image is read-only and the data
// volume is the one place an upgrade can persist. A Kubernetes pod is declarative: its image is
// rolled by the operator and `olivares upgrade` is not run in it (docs: upgrade-and-rollback).
// A variable so a test can stand either answer in.
var inContainer = func() bool {
	return runningInContainer() && os.Getenv("KUBERNETES_SERVICE_HOST") == ""
}

// inPod reports a Kubernetes pod. Its image is as read-only as a container's, and its data volume
// (the PersistentVolumeClaim) is likewise where a licensed build persists across restarts and
// rollouts, so the applied release lives there too. A variable so a test can stand either answer in.
var inPod = func() bool {
	return os.Getenv("KUBERNETES_SERVICE_HOST") != "" && runningInContainer()
}

// holdsAppliedRelease reports an installation whose program comes from an image and whose data
// volume holds the applied release: Docker, Podman or a Kubernetes pod.
func holdsAppliedRelease() bool { return inContainer() || inPod() }

func appliedBinaryPath(dataDir string) string {
	return filepath.Join(dataDir, appliedDirName, binaryName)
}

// readVolumeFile reads a file of the data volume that is at most max bytes. The volume is writable
// by the engine, so a read must neither follow a link out of it, nor block on a pipe, nor load a
// file of any size: it opens without following, then asks the descriptor what it is.
func readVolumeFile(path string, limit int64) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("%s is larger than the %d bytes it may hold", path, limit)
	}
	buf := make([]byte, fi.Size())
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// afterSlotHash runs between the hash of the applied binary and the second look at it. A seam for
// the test that swaps the file there, which a volume's writer can do at any moment.
var afterSlotHash = func() {}

// slotProofRetries and slotProofRetryWait bound how long a start waits for a slot that another
// start of the same image is writing at the same moment.
const (
	slotProofRetries   = 5
	slotProofRetryWait = 200 * time.Millisecond
)

// openProvedSlot opens the slot when it is a regular, owner-executable file of the engine's that
// nobody else may write (slotIsPrivate) and whose SHA-256 is want, and says which file that was: one
// open descriptor is looked at, leased, hashed and looked at again, and the identity returned is
// that descriptor's, never whatever the path names a moment later. Nobody can write to the file
// while it stays open (leaseSlot says where that does not hold), so the caller runs the bytes that
// were hashed by running the descriptor. A slot that fails any of it is rewritten from the verified
// artifact, never run as it is. The binary is streamed through the hash, not loaded.
func openProvedSlot(slot, want string) (f *os.File, identity string, ok bool) {
	f, err := openRegular(slot)
	if err != nil {
		return nil, "", false
	}
	defer func() {
		if !ok {
			_ = f.Close()
			f = nil
		}
	}()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0o100 == 0 || before.Size() > maxArtifactBytes || !slotIsPrivate(before) {
		return f, "", false
	}
	leased, free := leaseSlot(f)
	if !free {
		return f, "", false
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return f, "", false
	}
	afterSlotHash()
	after, err := f.Stat()
	// The descriptor keeps naming the file it opened after a rename has replaced the path, so the path
	// must still be that file: the inode catches a swap whatever the timestamps of the old one say.
	named, nerr := os.Lstat(slot)
	if err != nil || nerr != nil || !os.SameFile(before, named) || fileIdentity(before) != fileIdentity(after) || !slotIsPrivate(after) ||
		(leased && !slotLeaseHolds(f)) || hex.EncodeToString(h.Sum(nil)) != want {
		return f, "", false
	}
	return f, fileIdentity(after), true
}

// slotProof is openProvedSlot for a caller that only needs to know which file was proved.
func slotProof(slot, want string) (identity string, ok bool) {
	f, identity, ok := openProvedSlot(slot, want)
	if ok {
		_ = f.Close()
	}
	return identity, ok
}

// appliedProbeTarget is the file a container upgrade decides its ordering guards about: the
// applied binary when its evidence verifies, the file is exactly the verified binary and the
// release is at least as new as the image's, else the image's own file. The slot is never run
// before that: it sits in a volume the engine can write, so only a verified file is executed, and
// held is that very file, open, for the probes to run whatever the path names by then (nil for the
// image's, which nobody writes). The caller closes it.
func appliedProbeTarget(dataDir string, pub ed25519.PublicKey, image string) (target string, held *os.File) {
	return appliedProbeTargetWithVerify(dataDir, func(d string) (release.Manifest, string, error) {
		return verifyAppliedRelease(d, pub)
	}, image)
}

func appliedProbeTargetWithKeys(dataDir string, stablePub, nightlyPub ed25519.PublicKey, image string) (target string, held *os.File) {
	return appliedProbeTargetWithVerify(dataDir, func(d string) (release.Manifest, string, error) {
		return verifyAppliedReleaseWithKeys(d, stablePub, nightlyPub)
	}, image)
}

func appliedProbeTargetWithVerify(dataDir string, verifyFn func(string) (release.Manifest, string, error), image string) (target string, held *os.File) {
	m, binSHA, err := verifyFn(dataDir)
	if err != nil {
		return image, nil
	}
	// The hand-over ignores the volume in an image that carries no version; so does this.
	applied, err := release.ParseBuildVersion(m.Version)
	if err != nil || release.IsUnstamped(m.Version) || release.IsUnstamped(version) {
		return image, nil
	}
	self, err := release.ParseBuildVersion(version)
	if err != nil || release.Compare(applied, self) < 0 {
		return image, nil
	}
	slot := appliedBinaryPath(dataDir)
	f, _, ok := openProvedSlot(slot, binSHA)
	if !ok {
		return image, nil
	}
	return slot, f
}

// seedAppliedSlot makes the applied binary a copy of the image's, so the one upgrade flow
// (probe, back up, swap, roll back) runs on a file of the volume.
func seedAppliedSlot(image, slot string) error {
	if err := ensureAppliedDir(filepath.Dir(slot)); err != nil {
		return err
	}
	return copyFilePreserve(image, slot)
}

// ensureAppliedDir makes the directory of the applied release and insists that it is one: a link
// there would send what the upgrade writes and removes somewhere else.
func ensureAppliedDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the applied-release directory in the data volume: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	// Refused now, before anything is put there: the next start would ignore it.
	_, done, err := pinAppliedDir(filepath.Dir(dir))
	if err != nil {
		return err
	}
	done()
	return nil
}

// recordAppliedArtifact stores the evidence the next start re-verifies. The artifact goes first,
// moved from the upgrade's download (copied when it sits on another file system: it is never held
// in memory) under a name that carries its digest, and release.json is replaced in one rename, so a
// crash or a full disk leaves the previous release intact. It runs after the swap: a failure leaves
// the volume without evidence for the new binary, which the next start ignores, so the caller must
// report it rather than call the upgrade done.
func recordAppliedArtifact(dataDir string, manifest, sig []byte, stage *upgradeStage, binarySHA string) error {
	return recordAppliedArtifactAs(dataDir, manifest, sig, stage, binarySHA, "")
}

// recordAppliedArtifactAs is recordAppliedArtifact for a release of the licensed edition edition
// ("" for Community).
func recordAppliedArtifactAs(dataDir string, manifest, sig []byte, stage *upgradeStage, binarySHA, edition string) error {
	dir := filepath.Join(dataDir, appliedDirName)
	if err := ensureAppliedDir(dir); err != nil {
		return err
	}
	keep := appliedArtifactPfx + stage.artifactSHA
	dst := filepath.Join(dir, keep)
	if err := os.Chmod(stage.artifact, 0o600); err != nil {
		return err
	}
	if err := os.Rename(stage.artifact, dst); err != nil {
		if err := copyFilePreserve(stage.artifact, dst); err != nil {
			return err
		}
	} else {
		stage.takeArtifact()
	}
	return writeAppliedEvidenceAs(dir, keep, manifest, sig, binarySHA, edition)
}

func writeAppliedEvidenceAs(dir, keep string, manifest, sig []byte, binarySHA, edition string) error {
	raw, err := json.Marshal(appliedEvidence{Manifest: manifest, Signature: sig, BinarySHA256: binarySHA, Edition: edition})
	if err != nil {
		return err
	}
	if err := writeAtomicMode(filepath.Join(dir, appliedReleaseName), raw, 0o600); err != nil {
		return err
	}
	// The superseded artifacts are dead weight now; a failed removal is only wasted space.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if n := e.Name(); strings.HasPrefix(n, appliedArtifactPfx) && n != keep {
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
	}
	return nil
}

// pruneAppliedBackups removes the backups the swap leaves beside the applied binary: every upgrade
// would otherwise leave one more full binary in the volume.
func pruneAppliedBackups(slot string) {
	entries, err := os.ReadDir(filepath.Dir(slot))
	if err != nil {
		return
	}
	prefix := filepath.Base(slot) + ".bak-"
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			_ = os.Remove(filepath.Join(filepath.Dir(slot), e.Name()))
		}
	}
}

// appliedNote is the line `olivares upgrade` prints about what a recreate does with the release it
// just applied. embedded is the key the image binary carries; pub is the one the release was
// verified with. imageVersion is "" when the upgrade runs as the applied binary itself, which
// cannot tell the image's version: it then says nothing about the order.
func appliedNote(pub, embedded ed25519.PublicKey, imageVersion, appliedVersion, target, keySrc string) string {
	if !bytes.Equal(pub, embedded) {
		return fmt.Sprintf("note: this release was verified with %s, not the key embedded in this image, so recreating the container will not start it\n", keySrc)
	}
	if imageVersion != "" {
		image, err := release.ParseBuildVersion(imageVersion)
		if err != nil || release.IsUnstamped(imageVersion) {
			return "note: this image carries no version to order the release against, so recreating the container runs the image\n"
		}
		if applied, err := release.ParseBuildVersion(appliedVersion); err != nil || release.IsUnstamped(appliedVersion) || release.Compare(applied, image) < 0 {
			return fmt.Sprintf("note: this release is older than the image (%s), so recreating the container runs the image\n", imageVersion)
		}
	}
	return fmt.Sprintf("kept: %s is in the data volume, so recreating the container starts it\n", target)
}

// handOverIfApplied is main's first act in a container: start the release the data volume
// carries when it is newer than this image's binary. Anything it cannot verify is ignored, with
// a message, and the image binary runs.
// The managed Claude Code hook never hands over: it runs inside a session's container, which
// is not the engine's, and its $HOME is a provider account's.
func handOverIfApplied() {
	if !canReexec || filepath.Base(os.Args[0]) == probeArg0 || (len(os.Args) > 1 && os.Args[1] == "claude-hook") || !holdsAppliedRelease() {
		return
	}
	self, err := runningBinary()
	if err != nil {
		return
	}
	if os.Getenv(envHandedOverFrom) != "" {
		// A hand-over runs a descriptor, whose number the kernel took for this process's name.
		_ = os.WriteFile("/proc/self/comm", []byte(binaryName), 0)
	}
	// The image's binary names itself to whatever it hands over to, so a release running from the
	// volume restarts through the image (reexecSelf) and knows the version it should match. No image's
	// binary is in the data volume: one that runs from there was handed over to, also when the ota it
	// started from has been renamed since.
	if dataDir := dataDirFromArgs(os.Args[1:]); dataDir != "" && !insideDir(self, dataDir) {
		_ = os.Setenv(envHandedOverFrom, self)
		_ = os.Setenv(envImageVersion, version)
		if len(os.Args) > 1 && os.Args[1] == "serve" {
			prepareLicensedBuild(context.Background(), dataDir, self, os.Stderr)
		}
	}
	if code := handOverWithKeys(os.Args, self, release.EmbeddedKey(), release.EmbeddedNightlyKey(), os.Stderr, execApplied); code != 0 {
		os.Exit(code)
	}
}

// handOver is handOverIfApplied with a single explicit verification key given (used by tests).
func handOver(args []string, self string, pub ed25519.PublicKey, stderr io.Writer, exec func(path string) error) int {
	return handOverWithReader(args, self, func(dataDir string) (release.Manifest, appliedEvidence, error) {
		return readAppliedEvidence(dataDir, pub)
	}, stderr, exec)
}

// handOverWithKeys is handOverIfApplied with domain-separated stable and nightly keys:
// stable/security/lts manifests verify ONLY under stablePub, and nightly manifests verify
// ONLY under nightlyPub.
func handOverWithKeys(args []string, self string, stablePub, nightlyPub ed25519.PublicKey, stderr io.Writer, exec func(path string) error) int {
	return handOverWithReader(args, self, func(dataDir string) (release.Manifest, appliedEvidence, error) {
		return readAppliedEvidenceWithKeys(dataDir, stablePub, nightlyPub)
	}, stderr, exec)
}

func handOverWithReader(args []string, self string, readEvidence func(string) (release.Manifest, appliedEvidence, error), stderr io.Writer, exec func(path string) error) int {
	if len(args) == 0 || installsTrust(args, self) {
		return 0
	}
	dataDir := dataDirFromArgs(args[1:])
	if dataDir == "" {
		return 0
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	if _, err := readConsoleState(dataDir); errors.Is(err, fs.ErrPermission) {
		fmt.Fprintf(stderr, "olivares: %s cannot be read by uid %d: it belongs to another user. "+
			"Run the command as that user: docker exec -it olivares olivares <command> (without -u root)\n", dataDir, os.Getuid())
		return 1
	}
	serve := len(args) > 1 && args[1] == "serve"
	notice := io.Discard
	if serve {
		notice = stderr
	}
	if err := handOverToAppliedKeeping(dataDir, self, readEvidence, keepsLicensedBuild(args, dataDir), notice, stderr, exec); err != nil {
		fmt.Fprintf(stderr, "olivares: %v\n", err)
		if serve {
			fmt.Fprintf(stderr, "olivares: to run the image's binary instead, remove %s\n", filepath.Join(dataDir, appliedDirName))
			return 1
		}
	}
	return 0
}

// containerInit is the init the image's entry point starts the engine under (Dockerfile.release).
const containerInit = "/usr/libexec/catatonit/catatonit"

// installsTrust says whether args (os.Args) run `release install-trust`: directly, after the root's own
// -o/--output, or through the image's exact entry point (__cpu-floor LEVEL catatonit -- <this binary>
// release install-trust). It runs as root in a one-off container of the image to fill the installation's
// trust volume, and reads no data directory: the image's own binary runs it, checked under the key that
// binary embeds, whatever the data volume holds or hides. Any other command line, one that only carries
// the two words further on included, is guarded and handed over as before.
func installsTrust(args []string, self string) bool {
	if len(args) < 2 {
		return false
	}
	rest := args[1:]
	if len(rest) >= 5 && rest[0] == "__cpu-floor" && !strings.HasPrefix(rest[1], "-") && rest[2] == containerInit &&
		rest[3] == "--" && (rest[4] == args[0] || rest[4] == self) {
		rest = rest[5:]
	}
	i := 0
	for i < len(rest) {
		switch a := rest[i]; {
		case a == "-o" || a == "--output":
			i += 2
		case strings.HasPrefix(a, "--output=") || strings.HasPrefix(a, "-o") && !strings.HasPrefix(a, "--"):
			i++
		default:
			return len(rest) >= i+2 && rest[i] == "release" && rest[i+1] == "install-trust"
		}
	}
	return false
}

// dataDirFromArgs reads --data-dir the way the commands do (the last one wins, none after `--`),
// else the default data directory.
func dataDirFromArgs(args []string) string {
	dir := ""
scan:
	for i, a := range args {
		switch {
		case a == "--":
			break scan
		case a == "--data-dir" && i+1 < len(args):
			dir = args[i+1]
		case strings.HasPrefix(a, "--data-dir="):
			dir = strings.TrimPrefix(a, "--data-dir=")
		}
	}
	if dir != "" {
		return dir
	}
	if d, err := defaultDataDir(); err == nil {
		return d
	}
	return ""
}

// readReleaseFile reads release.json. In a container or a pod an ota that is not the engine's own
// holds no release for it, whatever is in there (pinAppliedDir): the error says why.
func readReleaseFile(dataDir string) ([]byte, error) {
	dir, done, err := pinAppliedDir(dataDir)
	if err != nil {
		if _, serr := os.Lstat(filepath.Join(dataDir, appliedDirName, appliedReleaseName)); serr != nil {
			return nil, serr // nothing applied, or not for this account to see
		}
		return nil, err
	}
	defer done()
	return readVolumeFile(filepath.Join(dir, appliedReleaseName), maxEvidenceBytes)
}

// readAppliedEvidence reads release.json and verifies the manifest's signature against pub. It does
// not touch the artifact. fs.ErrNotExist (wrapped) means nothing is applied.
func readAppliedEvidence(dataDir string, pub ed25519.PublicKey) (release.Manifest, appliedEvidence, error) {
	var ev appliedEvidence
	raw, err := readReleaseFile(dataDir)
	if err != nil {
		return release.Manifest{}, ev, err
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return release.Manifest{}, ev, fmt.Errorf("%s is not readable: %w", appliedReleaseName, err)
	}
	if pub == nil {
		return release.Manifest{}, ev, errors.New("this build embeds no OTA key to verify it with")
	}
	m, err := release.VerifyManifest(ev.Manifest, ev.Signature, pub)
	return m, ev, err
}

// readAppliedEvidenceWithKeys reads release.json and verifies the manifest's signature under
// domain-separated channel keys: stablePub verifies only stable/security/lts manifests, and
// nightlyPub verifies only ChannelNightly manifests. Signatures are checked before trusting
// any parsed field.
func readAppliedEvidenceWithKeys(dataDir string, stablePub, nightlyPub ed25519.PublicKey) (release.Manifest, appliedEvidence, error) {
	var ev appliedEvidence
	raw, err := readReleaseFile(dataDir)
	if err != nil {
		return release.Manifest{}, ev, err
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return release.Manifest{}, ev, fmt.Errorf("%s is not readable: %w", appliedReleaseName, err)
	}
	if stablePub == nil && nightlyPub == nil {
		return release.Manifest{}, ev, errors.New("this build embeds no OTA key to verify it with")
	}
	var lastErr error
	if stablePub != nil {
		m, verr := release.VerifyManifest(ev.Manifest, ev.Signature, stablePub)
		if verr == nil {
			if m.Channel != release.ChannelNightly {
				return m, ev, nil
			}
			lastErr = release.ErrBadSignature
		} else {
			lastErr = verr
		}
	}
	if nightlyPub != nil {
		m, verr := release.VerifyManifest(ev.Manifest, ev.Signature, nightlyPub)
		if verr == nil {
			if m.Channel == release.ChannelNightly {
				return m, ev, nil
			}
			lastErr = release.ErrBadSignature
		} else if lastErr == nil {
			lastErr = verr
		}
	}
	if lastErr == nil {
		lastErr = release.ErrBadSignature
	}
	return release.Manifest{}, ev, lastErr
}

// openArtifact opens the artifact file of the volume and checks, as a stream through the hash, that
// it is the one the manifest signs: a file of any size that merely carries the right name costs
// neither memory nor a write. The caller unpacks from the descriptor it returns, never by name
// again, and extractVerifiedBinary checks the bytes it unpacks once more: the volume is writable.
func openArtifact(path, wantSHA256 string) (*os.File, int64, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path)
	}
	if err == nil && fi.Size() > maxArtifactBytes {
		err = fmt.Errorf("%s is larger than the %d bytes it may hold", path, maxArtifactBytes)
	}
	if err == nil {
		h := sha256.New()
		if _, err = io.Copy(h, io.NewSectionReader(f, 0, fi.Size())); err == nil &&
			release.VerifySHA256Hex(hex.EncodeToString(h.Sum(nil)), wantSHA256) != nil {
			err = errArtifactNotSigned
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

var errArtifactNotSigned = errors.New("the artifact's SHA-256 is not the one the signed manifest names")

// verifyAppliedArtifact unpacks the binary inside the artifact the verified manifest signs into w,
// as a stream. The digest recorded in the evidence must be that binary's, or the evidence is not
// what the upgrade stored; it returns that digest.
func verifyAppliedArtifact(dataDir string, m release.Manifest, ev appliedEvidence, w io.Writer) (string, error) {
	art, ok := m.ArtifactFor(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return "", fmt.Errorf("its manifest has no %s/%s artifact", runtime.GOOS, runtime.GOARCH)
	}
	f, size, err := openArtifact(filepath.Join(dataDir, appliedDirName, appliedArtifactPfx+art.SHA256), art.SHA256)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if err := extractVerifiedBinary(f, size, art.SHA256, binaryName, io.MultiWriter(w, h)); err != nil {
		return "", err
	}
	binSHA := hex.EncodeToString(h.Sum(nil))
	if binSHA != ev.BinarySHA256 {
		return "", fmt.Errorf("the binary digest recorded in %s is not the artifact's", appliedReleaseName)
	}
	return binSHA, nil
}

// verifyAppliedRelease re-verifies all of the evidence in dataDir/ota: the manifest signature, the
// artifact digest the manifest signs, and the binary inside the artifact. It returns the verified
// manifest and the binary's SHA-256; fs.ErrNotExist (wrapped) means nothing is applied.
func verifyAppliedRelease(dataDir string, pub ed25519.PublicKey) (release.Manifest, string, error) {
	m, ev, err := readAppliedEvidence(dataDir, pub)
	if err != nil {
		return release.Manifest{}, "", err
	}
	binSHA, err := verifyAppliedArtifact(dataDir, m, ev, io.Discard)
	if err != nil {
		return release.Manifest{}, "", err
	}
	return m, binSHA, nil
}

func verifyAppliedReleaseWithKeys(dataDir string, stablePub, nightlyPub ed25519.PublicKey) (release.Manifest, string, error) {
	m, ev, err := readAppliedEvidenceWithKeys(dataDir, stablePub, nightlyPub)
	if err != nil {
		return release.Manifest{}, "", err
	}
	binSHA, err := verifyAppliedArtifact(dataDir, m, ev, io.Discard)
	if err != nil {
		return release.Manifest{}, "", err
	}
	return m, binSHA, nil
}

// handOverToApplied verifies the applied release in dataDir and, when it should run instead of
// self, replaces this process with it through exec. It returns nil whenever self should run:
// nothing applied, the applied binary is this one, the image is newer, or the evidence does not
// verify (warn says why). The only error is a verified release that could not be started: the
// operator asked for that release, so running something else silently would be the wrong answer.
//
// The version is compared first, so an image that is newer than the release costs no reads but
// release.json. Whether the applied binary is the one the artifact holds is checked by hashing it
// against the digest an earlier proof stamped when the stamp still fits, and proved by unpacking the
// artifact when not.
func handOverToApplied(dataDir, self string, pub ed25519.PublicKey, notice, warn io.Writer, exec func(path string) error) error {
	return handOverToAppliedWithReader(dataDir, self, func(d string) (release.Manifest, appliedEvidence, error) {
		return readAppliedEvidence(d, pub)
	}, notice, warn, exec)
}

func handOverToAppliedWithReader(dataDir, self string, readEvidence func(string) (release.Manifest, appliedEvidence, error), notice, warn io.Writer, exec func(path string) error) error {
	return handOverToAppliedKeeping(dataDir, self, readEvidence, false, notice, warn, exec)
}

// handOverToAppliedKeeping is handOverToAppliedWithReader where keepLicensed says the data volume
// holds a live activation of a licensed edition: a licensed release applied there then runs even
// when this image is newer, rather than this image's build (see keepsLicensedBuild).
func handOverToAppliedKeeping(dataDir, self string, readEvidence func(string) (release.Manifest, appliedEvidence, error), keepLicensed bool, notice, warn io.Writer, exec func(path string) error) error {
	slot := appliedBinaryPath(dataDir)
	if insideDir(self, dataDir) {
		// The applied binary asking itself, also from an ota renamed since it started, or a file the
		// upgrade is probing or has backed up there: none of them hands over, or a candidate's self-check would run the old release.
		return nil
	}
	ignore := func(format string, a ...any) error {
		fmt.Fprintf(warn, "olivares: ignoring the applied release in %s: %s\n", filepath.Join(dataDir, appliedDirName), fmt.Sprintf(format, a...))
		return nil
	}
	m, ev, err := readEvidence(dataDir)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil // nothing applied
	}
	if err != nil {
		return ignore("%v", err)
	}
	selfVer, err := release.ParseBuildVersion(version)
	if err != nil || release.IsUnstamped(version) {
		return ignore("this binary carries no version to order it against")
	}
	appliedVer, err := release.ParseBuildVersion(m.Version)
	if err != nil || release.IsUnstamped(m.Version) {
		return ignore("its manifest version %q: %v", m.Version, err)
	}
	c := release.Compare(appliedVer, selfVer)
	if c < 0 {
		if !keepLicensed || !isLicensedEdition(ev.Edition) || thisEdition.name != "community" {
			fmt.Fprintf(notice, "olivares: this image (%s) is newer than the applied release %s; running the image. Run `olivares upgrade` to apply a newer one.\n", version, m.Version)
			return nil
		}
		// A live activation, and the licensed build of this image's version is not in the volume
		// (no network, or not yet in the channel on a release day). The licensed build already
		// applied keeps running: the image's Community build would stop the paid capabilities and
		// could carry the store forward to a schema that build cannot read.
		fmt.Fprintf(warn, "olivares: this image is Olivares AI Community %s and its licensed build is not in the data volume yet; "+
			"running the licensed build %s (%s) from the data volume until %s is available (it is fetched by itself when the license service offers it)\n",
			version, m.Version, editionTitle(ev.Edition), version)
	}
	selfSHA := ""
	isImage := func(digest string) bool { // the same version, and the very build this image holds
		if c != 0 || digest == "" {
			return false
		}
		if selfSHA == "" {
			selfSHA = fingerprintTarget(self).SHA256
		}
		return digest == selfSHA
	}
	if isImage(ev.BinarySHA256) {
		return nil // only ever a reason to run the image: no read of the artifact
	}
	// The slot is proved, healed and run in the ota that is the engine's own: another directory put at
	// that path is ignored, now or at any later start, and never runs.
	dir, done, err := pinAppliedDir(dataDir)
	if err != nil {
		return ignore("%v", err)
	}
	defer done()
	pinned := filepath.Join(dir, binaryName)
	bin, binSHA, healthy := rememberedBinary(dataDir, ev.Manifest, pinned)
	defer func() {
		if bin != nil {
			_ = bin.Close()
		}
	}()
	verified := false // this call unpacked the artifact and proved the binary
	proved := ""      // the identity of the applied binary, when this call proved it
	if !healthy {
		// Unpacked as a stream into nothing but the hash: a release's binary is never held in
		// memory, at a start no more than in an upgrade, and a slot that is already the verified
		// binary costs no write (the volume may be read-only).
		if binSHA, err = verifyAppliedArtifact(dataDir, m, ev, io.Discard); err != nil {
			return ignore("%v", err)
		}
		verified = true
		bin, proved, healthy = openProvedSlot(pinned, binSHA)
	}
	if isImage(binSHA) {
		return nil
	}
	// The volume copy is derived from the verified artifact, never trusted: heal it. The release
	// is verified and newer, so failing to prepare it is an error like failing to start it.
	if !healthy {
		var verr error
		// A new file, which no descriptor or link another account holds reaches. Others may run and
		// read it, as they may the image's binary, if they reach it at all: ota is the engine's alone.
		give := func(f *os.File) error { return dataowner.MatchDirOwner(f, slot) }
		err := writeAtomicGiven(pinned, 0o755, give, func(w io.Writer) error {
			_, verr = verifyAppliedArtifact(dataDir, m, ev, w)
			return verr
		})
		if verr != nil {
			return ignore("%v", verr)
		}
		if err != nil {
			return fmt.Errorf("the applied release %s verified but its binary could not be written to %s: %w", m.Version, slot, err)
		}
		// The file just written is proved as the file it is: another can replace it at once. Another
		// start of the same image (its health check, a `docker exec`) may heal the slot at the same
		// moment from the same verified artifact, and its rename replaces this one: what the path
		// names is proved again, hash and all, before it is given up on.
		for try := 0; ; try++ {
			if bin, proved, healthy = openProvedSlot(pinned, binSHA); healthy {
				break
			}
			if try == slotProofRetries {
				return ignore("the applied binary changed while it was being verified")
			}
			time.Sleep(slotProofRetryWait)
		}
	}
	if verified {
		if err := rememberApplied(dataDir, ev.Manifest, binSHA, proved); err != nil {
			fmt.Fprintf(warn, "olivares: cannot remember this verification, so every command verifies in full: %v\n", err)
		}
	}
	fmt.Fprintf(notice, "olivares: starting the applied release %s from the data volume (%s)\n", m.Version, slot)
	// The open file that was hashed is what runs: no path is looked up again, and its bytes are held.
	if err := exec(openFilePath(bin)); err != nil {
		return fmt.Errorf("the applied release %s verified but could not be started: %w", m.Version, err)
	}
	return nil
}

// stampPath is where the proof for dataDir's applied binary is kept: in the temporary directory,
// which must be absolute and must not be the data directory or inside it, for that is the volume
// again. ok is false when no proof can be kept.
func stampPath(dataDir string) (path string, ok bool) {
	dir := os.TempDir()
	if !filepath.IsAbs(dir) {
		return "", false
	}
	rel, err := filepath.Rel(resolvePath(dataDir), resolvePath(dir))
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return "", false // the data directory itself, or inside it
	}
	sum := sha256.Sum256([]byte(resolvePath(appliedBinaryPath(dataDir))))
	return filepath.Join(dir, "olivares-applied-"+hex.EncodeToString(sum[:8])+".json"), true
}

// rememberedBinary opens the applied binary and returns its digest when a stamp proves it: the stamp must
// be this user's alone and name this very manifest and the applied binary as the filesystem knows it
// now, and that binary must still hash to the digest the stamp remembers.
func rememberedBinary(dataDir string, manifest []byte, slot string) (bin *os.File, sha string, ok bool) {
	path, ok := stampPath(dataDir)
	if !ok {
		return nil, "", false
	}
	f, err := openRegular(path)
	if err != nil {
		return nil, "", false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxStampBytes || !ownedPrivately(fi) {
		return nil, "", false
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxStampBytes))
	if err != nil {
		return nil, "", false
	}
	var st appliedStamp
	if json.Unmarshal(raw, &st) != nil {
		return nil, "", false
	}
	cur, err := os.Lstat(slot)
	if err != nil || !cur.Mode().IsRegular() {
		return nil, "", false
	}
	if id := fileIdentity(cur); id == "" || st.Slot != id || st.Manifest != sha256hex(manifest) || st.SHA256 == "" {
		return nil, "", false
	}
	// The identity cannot vouch for the bytes on its own: where timestamps are coarse, a rewrite within
	// one clock tick of the proof keeps the device, inode, size, mtime and ctime alike. So every
	// hand-over hashes the slot against the digest the unpack proved, and the file hashed must be the
	// one the stamp names. It is a stream through SHA-256, 0.09 s for a 155 MB binary with the CPU's
	// SHA instructions and 0.7 s with none, where the unpack the stamp spares is a second and a gigabyte.
	bin, id, ok := openProvedSlot(slot, st.SHA256)
	if ok && id != st.Slot {
		_ = bin.Close()
		return nil, "", false
	}
	return bin, st.SHA256, ok
}

// rememberApplied records that the applied binary was just proved to be the artifact's. identity is
// the one openProvedSlot returned for the file whose hash was checked.
func rememberApplied(dataDir string, manifest []byte, binSHA, identity string) error {
	path, ok := stampPath(dataDir)
	if !ok {
		return fmt.Errorf("the temporary directory %s is relative or is the data directory or inside it", os.TempDir())
	}
	if identity == "" {
		return errors.New("this platform cannot identify the applied binary")
	}
	raw, err := json.Marshal(appliedStamp{Manifest: sha256hex(manifest), Slot: identity, SHA256: binSHA})
	if err != nil {
		return err
	}
	return writeAtomicMode(path, raw, 0o600)
}

// insideDir reports whether file lies inside dir, both made absolute and symlinks resolved, so a
// relative --data-dir cannot hide the applied binary from the check.
func insideDir(file, dir string) bool {
	rel, err := filepath.Rel(resolvePath(dir), resolvePath(file))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolvePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return p
}
