// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/release"
)

// container_licensed_build.go is how a container or a Kubernetes pod runs a licensed edition from the
// public Community image: the licensed build of the image's own version is fetched from the license
// service's entitled download into the data volume (<data-dir>/ota/, appliedbinary.go), and every
// start of the image hands over to it. It is taken when the server is activated, again at the first
// start of a newer image, and by itself while the server runs when it was not there yet. The license,
// its renewal and the server's identity live in the same volume, so they survive a restart, a
// recreate, a `docker compose pull && up -d` and a rollout.

const (
	// envActivationKeyFile names a file holding the activation key: a server whose data directory
	// holds no activation activates with it when it starts (a Compose or Kubernetes secret).
	envActivationKeyFile = "OLIVARES_ACTIVATION_KEY_FILE"
	// envInstanceIDFile names a file holding this server's identity for the license service (64
	// lowercase hex characters), shared by the replicas of one deployment.
	envInstanceIDFile = "OLIVARES_INSTANCE_ID_FILE"
	// envLicensedBuildRecheck is how often a running server looks for the licensed build of its
	// image's version while it is not running it (a Go duration; one hour by default).
	envLicensedBuildRecheck = "OLIVARES_LICENSED_BUILD_RECHECK"
	// envHandedOverFrom and envImageVersion are set by the image's binary for the release it hands
	// over to: its own path and version.
	envHandedOverFrom = "OLIVARES_HANDED_OVER_FROM"
	envImageVersion   = "OLIVARES_IMAGE_VERSION"
	// envActivateAtStart marks the `activate` a start runs for envActivationKeyFile: no server runs yet
	// to hand over.
	envActivateAtStart = "OLIVARES_ACTIVATE_AT_START"
)

// licensedBuildKeys are the keys a licensed build's manifest must verify under: the ones this image
// embeds. A variable so a test can stand its own in.
var licensedBuildKeys = func() (stable, nightly ed25519.PublicKey) {
	return release.EmbeddedKey(), release.EmbeddedNightlyKey()
}

// licensedBuildFetchTimeout bounds the fetch of a licensed build at a start.
const licensedBuildFetchTimeout = 10 * time.Minute

// errLicensedBuildNotInChannel is a channel that does not hold the licensed build of the version
// asked for: older (a release day, before the licensed build is published) or newer.
var errLicensedBuildNotInChannel = errors.New("licensed build not in the channel")

// errLicensedBuildNewer is errLicensedBuildNotInChannel when the channel has moved past this image's
// version: this image never gets its licensed build from it, and a newer image does.
var errLicensedBuildNewer = fmt.Errorf("%w (newer)", errLicensedBuildNotInChannel)

// licensedBuildRefusal is a licensed build that is not to be had now: the license service was not
// reached, or does not offer this image's version (offered is the version it offers, "" when unknown).
type licensedBuildRefusal struct {
	kind    error
	text    string
	offered string
}

func (r *licensedBuildRefusal) Error() string { return r.text }
func (r *licensedBuildRefusal) Unwrap() error { return r.kind }

// licensedBuildNext says what puts the licensed build in the volume after err: a newer image when
// the paid release is past this one, else nothing: the server takes it by itself.
func licensedBuildNext(err error) string {
	var r *licensedBuildRefusal
	if errors.Is(err, errLicensedBuildNewer) && errors.As(err, &r) {
		return "Pull the Olivares AI image " + r.offered + " and start this server on it with the same data volume: it takes the licensed build at that start, no key needed."
	}
	return "The server takes it by itself as soon as the license service offers it."
}

// isLicensedEdition reports a paid edition's name.
func isLicensedEdition(ed string) bool {
	switch strings.ToLower(strings.TrimSpace(ed)) {
	case license.EditionEngineer, license.EditionBusiness, license.EditionEnterprise:
		return true
	}
	return false
}

// liveActivationEdition is the licensed edition the data directory holds a live activation for, or
// "": an activation the license service has not stopped, of a paid edition, with the channel
// credential the entitled download needs.
func liveActivationEdition(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	st, ok, err := activation.ReadRefreshState(dataDir)
	if err != nil || !ok || st == nil || st.State == activation.StateRefused || !isLicensedEdition(st.Edition) {
		return ""
	}
	if !hasV2ChannelCredential(dataDir) {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(st.Edition))
}

// keepsLicensedBuild says whether the hand-over of the command args keeps a licensed release
// applied in dataDir when the image is newer: on a live activation, for every command but those that
// install a build, which must run as the image to know the version they install.
func keepsLicensedBuild(args []string, dataDir string) bool {
	if len(args) > 1 {
		switch args[1] {
		case "activate", "upgrade":
			return false
		}
	}
	return liveActivationEdition(dataDir) != ""
}

// instanceIDFromEnv is the identity envInstanceIDFile gives the server of dataDir, set in this
// process's environment or in the packaged service's; ok is false when neither sets it.
func instanceIDFromEnv(dataDir string) (fp string, ok bool, err error) {
	path := strings.TrimSpace(osGetenv(envInstanceIDFile))
	if path == "" {
		path = packagedServiceSetting(dataDir, envInstanceIDFile)
	}
	if path == "" {
		return "", false, nil
	}
	raw, err := readMountedSecret(path, 4<<10)
	if err != nil {
		return "", true, fmt.Errorf("read the server identity in %s (%s): %w", path, envInstanceIDFile, err)
	}
	id := strings.ToLower(strings.TrimSpace(string(raw)))
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", true, fmt.Errorf("the server identity in %s (%s) must be 64 hexadecimal characters", path, envInstanceIDFile)
	}
	return id, true, nil
}

// readMountedSecret reads a file the deployment mounts for this server (a Kubernetes Secret, a
// Compose secret) of at most limit bytes. Unlike a file of the data volume it is the operator's own
// and is followed through links: Kubernetes mounts every item of a Secret as a link into a
// timestamped directory, so it can be updated atomically. Opening with O_NONBLOCK ensures a FIFO
// never blocks before f.Stat() verifies it is a regular file.
func readMountedSecret(path string, limit int64) ([]byte, error) {
	// #nosec G304 -- the deployment names the mounted secret file in the environment
	f, err := openMountedSecret(path)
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
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return raw, nil
}

// activatedUnderVolumeIdentity reports a data directory holding a live activation made before an
// identity was given in OLIVARES_INSTANCE_ID_FILE: it holds an activation the license service has
// not refused and the identity it was made under (path).
func activatedUnderVolumeIdentity(dataDir, path string) bool {
	if activationInForce(dataDir) == nil {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && len(strings.TrimSpace(string(b))) == 64
}

// verifyChannelManifest verifies a release manifest under this binary's embedded keys, stable and
// nightly kept apart as the hand-over keeps them.
func verifyChannelManifest(manifest, sig []byte, stablePub, nightlyPub ed25519.PublicKey) (release.Manifest, error) {
	if stablePub == nil && nightlyPub == nil {
		return release.Manifest{}, errors.New("this build embeds no OTA key to verify the licensed build with")
	}
	if stablePub != nil {
		if m, err := release.VerifyManifest(manifest, sig, stablePub); err == nil && m.Channel != release.ChannelNightly {
			return m, nil
		}
	}
	if nightlyPub != nil {
		if m, err := release.VerifyManifest(manifest, sig, nightlyPub); err == nil && m.Channel == release.ChannelNightly {
			return m, nil
		}
	}
	return release.Manifest{}, release.ErrBadSignature
}

// licensedBuildSource is the entitled download for edition with the data directory's channel
// credential, asking for release want first. A variable so a test can stand a source in.
var licensedBuildSource = func(dataDir, edition, want string) (updateSource, error) {
	client := newUpgradeClient(2 * time.Minute)
	client.CheckRedirect = refuseGatedRedirect
	src, err := buildV2DownloadSource(dataDir, "", edition, "", license.Verified{}, client)
	if err != nil {
		return nil, err
	}
	src.pin = want
	return src, nil
}

// licensedManifest fetches and verifies the manifest of the licensed build of version want. It
// refuses a channel that offers another version: errLicensedBuildNotInChannel, saying which.
// The manifest's freshness bound is not applied: it guards the question «what is the newest
// release», and this asks for one exact version.
func licensedManifest(ctx context.Context, src updateSource, want string) (release.Manifest, []byte, []byte, error) {
	wantV, err := release.ParseBuildVersion(want)
	if err != nil || release.IsUnstamped(want) {
		return release.Manifest{}, nil, nil, fmt.Errorf("this image carries no release version (%q) to fetch the licensed build of", want)
	}
	mb, sig, err := src.fetchManifest(ctx)
	if err != nil {
		return release.Manifest{}, nil, nil, err
	}
	stable, nightly := licensedBuildKeys()
	m, err := verifyChannelManifest(mb, sig, stable, nightly)
	if err != nil {
		return release.Manifest{}, nil, nil, fmt.Errorf("the licensed build's manifest does not verify under this image's key: %w", err)
	}
	got, err := release.ParseBuildVersion(m.Version)
	if err != nil {
		return release.Manifest{}, nil, nil, fmt.Errorf("the licensed build's manifest names version %q: %w", m.Version, err)
	}
	if c := release.Compare(got, wantV); c != 0 {
		rel, kind := "an older", errLicensedBuildNotInChannel
		if c > 0 {
			rel, kind = "a newer", errLicensedBuildNewer
		}
		return release.Manifest{}, nil, nil, &licensedBuildRefusal{kind: kind, offered: m.Version,
			text: fmt.Sprintf("the license service offers %s release (%s) than this image (%s)", rel, m.Version, want)}
	}
	return m, mb, sig, nil
}

// fetchLicensedBuild puts the licensed build of edition at version want into the data volume, where
// the next start of the image hands over to it. It reads and writes only <dataDir>/ota: the store is
// never opened, so a newer image never touches the stored data before the hand-over. A failure leaves
// the release applied before it in place.
func fetchLicensedBuild(ctx context.Context, dataDir, edition, want string, out io.Writer) (release.Manifest, error) {
	src, err := licensedBuildSource(dataDir, edition, want)
	if err != nil {
		return release.Manifest{}, err
	}
	m, mb, sig, err := licensedManifest(ctx, src, want)
	if err != nil {
		var r *licensedBuildRefusal
		if !errors.As(err, &r) {
			err = &licensedBuildRefusal{kind: err, text: err.Error()}
		}
		return release.Manifest{}, err
	}
	stable, nightly := licensedBuildKeys()
	if applied, ev, aerr := readAppliedEvidenceWithKeys(dataDir, stable, nightly); aerr == nil &&
		bytes.Equal(ev.Manifest, mb) && ev.Edition == edition && applied.Version == m.Version {
		if _, _, verr := verifyAppliedReleaseWithKeys(dataDir, stable, nightly); verr == nil {
			return m, nil // already there
		}
	}
	art, ok := m.ArtifactFor(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return release.Manifest{}, fmt.Errorf("the licensed build %s has no %s/%s artifact", m.Version, runtime.GOOS, runtime.GOARCH)
	}
	if err := probeVolumeExec(dataDir); err != nil {
		return release.Manifest{}, err
	}
	slot := appliedBinaryPath(dataDir)
	if err := ensureAppliedDir(filepath.Dir(slot)); err != nil {
		return release.Manifest{}, err
	}
	stage := newUpgradeStage(slot)
	defer stage.discard()
	fmt.Fprintf(out, "downloading %s %s %s/%s ...\n", editionTitle(edition), m.Version, runtime.GOOS, runtime.GOARCH)
	if err := stage.download(func(w io.Writer) error { return src.fetchArtifact(ctx, m, art, w) }); err != nil {
		return release.Manifest{}, fmt.Errorf("download the licensed build: %w", err)
	}
	if err := release.VerifySHA256Hex(stage.artifactSHA, art.SHA256); err != nil {
		return release.Manifest{}, fmt.Errorf("REFUSING the licensed build: %w", err)
	}
	binSHA, err := stage.extract(binaryName, art.SHA256)
	if err != nil {
		return release.Manifest{}, fmt.Errorf("extract the licensed build: %w", err)
	}
	// The binary first, then the evidence that names it: a failure between the two leaves evidence
	// for the previous release, and the next start heals the slot from that release's artifact.
	if err := os.Rename(stage.takeBinary(), slot); err != nil {
		return release.Manifest{}, err
	}
	if err := recordAppliedArtifactAs(dataDir, mb, sig, stage, binSHA, edition); err != nil {
		return release.Manifest{}, fmt.Errorf("record the licensed build in the data volume: %w", err)
	}
	if _, _, err := verifyAppliedReleaseWithKeys(dataDir, stable, nightly); err != nil {
		return release.Manifest{}, fmt.Errorf("the licensed build in the data volume does not verify: %w", err)
	}
	pruneAppliedBackups(slot)
	return m, nil
}

// appliedLicensedVersion is the version of the licensed release the data volume holds and verifies
// by its manifest, or "".
func appliedLicensedVersion(dataDir string) string {
	stable, nightly := licensedBuildKeys()
	m, ev, err := readAppliedEvidenceWithKeys(dataDir, stable, nightly)
	if err != nil || !isLicensedEdition(ev.Edition) {
		return ""
	}
	return m.Version
}

// writeLicensedBuildStatus records the edition state the console and `license status` show.
func writeLicensedBuildStatus(dataDir, phase, edition, message, code string) {
	_ = os.Mkdir(filepath.Join(dataDir, activation.PublicSubdir), 0o755)
	_ = activation.WriteEditionSwitchStatus(dataDir, activation.EditionSwitchStatus{
		Phase: phase, Edition: edition, UpdatedAt: time.Now().UTC(), Message: message, ErrorCode: code,
	})
}

// licensedBuildPendingMessage is the edition state while the licensed build of the image's version
// is not in the volume.
func licensedBuildPendingMessage(edition, image, running string, why error) string {
	msg := fmt.Sprintf("The licensed build of this image's version (%s) is not in the data volume yet: %v.", image, why)
	if running != "" {
		msg += fmt.Sprintf(" %s %s keeps running until it is.", editionTitle(edition), running)
	} else {
		msg += " This server runs Olivares AI Community until it is."
	}
	return msg + " " + licensedBuildNext(why)
}

// prepareLicensedBuild runs at each start of the image's binary as a server, before the hand-over:
// it activates with envActivationKeyFile when the data directory holds no activation, and on a live
// activation from a Community image it fetches the licensed build of the image's version when the
// volume does not hold it. What it cannot do is said on stderr and in the edition state; the start
// goes on.
func prepareLicensedBuild(ctx context.Context, dataDir, self string, stderr io.Writer) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	activateAtStart(ctx, dataDir, self, stderr)
	if thisEdition.name != "community" {
		return
	}
	ed := liveActivationEdition(dataDir)
	if ed == "" || appliedLicensedVersion(dataDir) == version {
		return
	}
	fctx, cancel := context.WithTimeout(ctx, licensedBuildFetchTimeout)
	defer cancel()
	m, err := fetchLicensedBuild(fctx, dataDir, ed, version, stderr)
	if err != nil {
		running := appliedLicensedVersion(dataDir)
		fmt.Fprintf(stderr, "olivares: %s\n", licensedBuildPendingMessage(ed, version, running, err))
		writeLicensedBuildStatus(dataDir, activation.SwitchPhaseChecking, ed, licensedBuildPendingMessage(ed, version, running, err), otaVolumeCode(err, "licensed_build_pending"))
		return
	}
	fmt.Fprintf(stderr, "olivares: %s %s is in the data volume\n", editionTitle(ed), m.Version)
	writeLicensedBuildStatus(dataDir, activation.SwitchPhaseRestarting, ed, "Starting "+editionTitle(ed)+" "+m.Version+"...", "")
}

// activateAtStart activates this server with the key in envActivationKeyFile when its data directory
// holds no activation. It runs `olivares activate` as the image's binary, so the activation is the
// one a person runs, and the key never reaches argv, the environment of the server or the disk.
func activateAtStart(ctx context.Context, dataDir, self string, stderr io.Writer) {
	keyFile := strings.TrimSpace(osGetenv(envActivationKeyFile))
	if keyFile == "" {
		return
	}
	if !activationPendingAtStart(dataDir) {
		return // activated before: the activation renews itself, the key is not used again
	}
	actx, cancel := context.WithTimeout(ctx, licensedBuildFetchTimeout)
	defer cancel()
	fmt.Fprintf(stderr, "olivares: activating this server with the activation key in %s\n", keyFile)
	// #nosec G204 -- this binary, the fixed activate subcommand, the configured key file and data directory
	c := exec.CommandContext(actx, self, "activate", "--key-file", keyFile, "--data-dir", dataDir)
	c.Env = append(os.Environ(), envActivateAtStart+"=1")
	c.Stdout, c.Stderr = stderr, stderr
	if err := c.Run(); err != nil {
		fmt.Fprintf(stderr, "olivares: the activation at start did not complete (%v); the server starts without it and tries again in a minute, then less often\n", err)
	}
}

// activationRetryInterval is how long a server whose activation at start did not complete waits before
// it first tries again; each failure doubles the wait, up to licensedBuildRecheck.
var activationRetryInterval = time.Minute

// runActivateAtStart invokes activateAtStart; a variable so unit tests can stand it in.
var runActivateAtStart = activateAtStart

// runningLicensedImage reports a container or pod process running a licensed container image
// directly (outside <dataDir>/ota/), as opposed to the Community image or an applied release
// handed over from <dataDir>/ota/. Its contract is registry-only: it never fetches into ota/ and
// never restarts onto ota/.
func runningLicensedImage(dataDir, self string) bool {
	return thisEdition.name != "community" && !insideDir(self, filepath.Join(dataDir, appliedDirName))
}

// activationPendingAtStart reports a server given an activation key (envActivationKeyFile) whose data
// directory holds no activation yet.
func activationPendingAtStart(dataDir string) bool {
	if strings.TrimSpace(osGetenv(envActivationKeyFile)) == "" {
		return false
	}
	_, ok, err := activation.ReadRefreshState(dataDir)
	return err != nil || !ok
}

// licensedBuildRecheck is how often a running server looks for the licensed build it should run.
func licensedBuildRecheck() time.Duration {
	if d, err := time.ParseDuration(strings.TrimSpace(osGetenv(envLicensedBuildRecheck))); err == nil && d >= time.Second {
		return d
	}
	return time.Hour
}

// imageVersionForHandOver is the version of the image this process belongs to: its own, or the one
// the image's binary named when it handed over.
func imageVersionForHandOver(self string, dataDir string) string {
	if insideDir(self, filepath.Join(dataDir, appliedDirName)) {
		return strings.TrimSpace(os.Getenv(envImageVersion))
	}
	return version
}

// licensedBuildDue says whether this running server should restart onto the licensed build the
// volume now holds: a live activation, the licensed build of the image's version in the volume, and
// this process is not it. A licensed container image running directly (outside <dataDir>/ota/) is
// never due for an ota/ handover restart.
func licensedBuildDue(dataDir, self, image string) bool {
	if runningLicensedImage(dataDir, self) {
		return false
	}
	if liveActivationEdition(dataDir) == "" || image == "" || appliedLicensedVersion(dataDir) != image {
		return false
	}
	running := insideDir(self, filepath.Join(dataDir, appliedDirName))
	return !running || version != image || thisEdition.name == "community"
}

// watchLicensedBuild runs inside `olivares serve` in a container or a pod. On SIGHUP (what `olivares
// activate` sends once it has put the licensed build in the volume, or an operator recheck signal)
// and every licensedBuildRecheck it fetches the licensed build of the image's version if missing and
// restarts the server in place when the volume holds it and this process is not it. A licensed
// container image running outside <dataDir>/ota/ never fetches into ota/ and never restarts onto
// ota/; it only retries a pending start activation and reloads the license when that completes.
func watchLicensedBuild(ctx context.Context, dataDir string, restart *selfRestart, log *slog.Logger) {
	watchLicensedBuildWithReload(ctx, dataDir, restart, nil, log)
}

func watchLicensedBuildWithReload(ctx context.Context, dataDir string, restart *selfRestart, onActivated func(context.Context), log *slog.Logger) {
	if !canReexec || restart == nil || dataDir == "" || !holdsAppliedRelease() {
		return
	}
	self, err := runningBinary()
	if err != nil {
		return
	}
	if runningLicensedImage(dataDir, self) {
		if !activationPendingAtStart(dataDir) {
			return
		}
		retryWait := activationRetryInterval
		timer := time.NewTimer(retryWait)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if !activationPendingAtStart(dataDir) {
					return
				}
				runActivateAtStart(ctx, dataDir, self, os.Stderr)
				if activationPendingAtStart(dataDir) {
					retryWait = min(2*retryWait, max(licensedBuildRecheck(), activationRetryInterval))
					timer.Reset(retryWait)
					continue
				}
				if onActivated != nil {
					rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					onActivated(rctx)
					cancel()
				}
				return
			}
		}
	}
	image := imageVersionForHandOver(self, dataDir)
	finalizeLicensedBuildStatus(dataDir, self, image)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	tick := time.NewTicker(licensedBuildRecheck())
	defer tick.Stop()
	// A server given its activation key whose activation at start did not complete (the license
	// service out of reach for a moment) tries again after a minute, then less often, up to the
	// recheck interval, not only at its next start.
	// So does one that holds its activation and not yet the licensed build of its image's version.
	var retry <-chan time.Time
	retryWait := activationRetryInterval
	again := func() {
		retryWait = min(2*retryWait, max(licensedBuildRecheck(), activationRetryInterval))
		retry = time.After(retryWait)
	}
	if activationPendingAtStart(dataDir) || (liveActivationEdition(dataDir) != "" && appliedLicensedVersion(dataDir) != image) {
		retry = time.After(retryWait)
	}
	for {
		fetch := false
		select {
		case <-ctx.Done():
			return
		case <-hup:
			fetch = true
		case <-licensedBuildWake:
			fetch = true
		case <-tick.C:
			fetch = true
		case <-retry:
			retry = nil
			if activationPendingAtStart(dataDir) {
				runActivateAtStart(ctx, dataDir, self, os.Stderr)
				if activationPendingAtStart(dataDir) {
					again()
					continue
				}
			}
			fetch = true
		}
		ed := liveActivationEdition(dataDir)
		if ed == "" {
			continue
		}
		if fetch && appliedLicensedVersion(dataDir) != image {
			fctx, cancel := context.WithTimeout(ctx, licensedBuildFetchTimeout)
			_, ferr := fetchLicensedBuild(fctx, dataDir, ed, image, io.Discard)
			cancel()
			if ferr != nil {
				if log != nil {
					log.Info("licensed build of this image's version not available yet", "edition", ed, "image", image, "err", ferr)
				}
				again()
				continue
			}
		}
		if licensedBuildDue(dataDir, self, image) {
			writeLicensedBuildStatus(dataDir, activation.SwitchPhaseRestarting, ed, "Starting "+editionTitle(ed)+" "+image+"...", "")
			if err := restart.Request("licensed build " + image + " is in the data volume"); err != nil && log != nil {
				log.Warn("could not restart onto the licensed build", "err", err)
			}
			return
		}
	}
}

// finalizeLicensedBuildStatus records, once a server is up, what it runs: done when it is the
// licensed build of the image's version, pending (with the reason kept) otherwise.
func finalizeLicensedBuildStatus(dataDir, self, image string) {
	ed := liveActivationEdition(dataDir)
	if ed == "" {
		return
	}
	running := insideDir(self, filepath.Join(dataDir, appliedDirName)) && thisEdition.name != "community"
	switch {
	case running && version == image:
		writeLicensedBuildStatus(dataDir, activation.SwitchPhaseDone, ed, editionTitle(ed)+" "+version+" is active on this server.", "")
	case running:
		if sw := activation.ReadEditionSwitchStatus(dataDir); sw == nil || sw.ErrorCode == "" {
			writeLicensedBuildStatus(dataDir, activation.SwitchPhaseChecking, ed,
				licensedBuildPendingMessage(ed, image, version, errLicensedBuildNotInChannel), "licensed_build_pending")
		}
	}
}

// signalServer asks the server running in this container to look at the data volume again (SIGHUP)
// and reports whether one was found. It looks for `olivares serve` processes of this user in this
// container's process namespace, the one `docker exec` and `kubectl exec` share.
func signalServer(dataDir string) (pids []int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(args) < 2 || args[1] != "serve" || filepath.Base(args[0]) != binaryName {
			continue
		}
		if d := dataDirFromArgs(args[1:]); d != "" && resolvePath(d) != resolvePath(dataDir) {
			continue
		}
		if syscall.Kill(pid, syscall.SIGHUP) == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// waitForHandOver waits until every server signaled runs the licensed build from the volume, or
// until the deadline. A process that hands over keeps its PID; its executable becomes the slot.
func waitForHandOver(dataDir string, pids []int, deadline time.Duration) bool {
	slot := resolvePath(appliedBinaryPath(dataDir))
	end := time.Now().Add(deadline)
	for time.Now().Before(end) {
		all := true
		for _, pid := range pids {
			exe, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
			if err != nil || strings.TrimSuffix(exe, " (deleted)") != slot {
				all = false
				break
			}
		}
		if all {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

// containerActivateSwitch is the step of `olivares activate` in a container or a pod running the
// Community image, once the license is verified and written: the licensed build of this image's
// version goes into the data volume, and the server running in this container restarts onto it.
func containerActivateSwitch(ctx context.Context, out, errOut io.Writer, dataDir, edition string) error {
	m, err := fetchLicensedBuild(ctx, dataDir, edition, version, errOut)
	if err != nil {
		return containerSwitchRefusal(dataDir, edition, err)
	}
	if os.Getenv(envActivateAtStart) != "" {
		fmt.Fprintf(out, "%s %s is activated; this server starts on it.\n", editionTitle(edition), m.Version)
		return nil
	}
	pids := signalServer(dataDir)
	if len(pids) == 0 {
		fmt.Fprintf(out, "%s %s is activated and in the data volume; the server starts on it at its next start.\n", editionTitle(edition), m.Version)
		return nil
	}
	fmt.Fprintf(errOut, "Restarting the server in this container on %s %s...\n", editionTitle(edition), m.Version)
	if !waitForHandOver(dataDir, pids, 3*time.Minute) {
		fmt.Fprintf(out, "%s %s is activated and in the data volume; the server restarts on it once the requests in flight finish.\n", editionTitle(edition), m.Version)
		return nil
	}
	fmt.Fprintf(out, "%s %s is running in this container.\n", editionTitle(edition), m.Version)
	return nil
}

// containerSwitchRefusal is what `activate` says when the licensed build could not be put in the
// volume. The license stays written: the server takes the build by itself when it can.
func containerSwitchRefusal(dataDir, edition string, err error) error {
	running := appliedLicensedVersion(dataDir)
	writeLicensedBuildStatus(dataDir, activation.SwitchPhaseChecking, edition, licensedBuildPendingMessage(edition, version, running, err), "licensed_build_pending")
	// The server running here looks for it again now and, while it is not to be had, after a minute and
	// then less often (watchLicensedBuildWithReload), not only at its hourly look.
	if os.Getenv(envActivateAtStart) == "" {
		signalServer(dataDir)
	}
	code := exitcode.Err
	var r *licensedBuildRefusal
	if errors.As(err, &r) || errors.Is(err, errOTAVolumeNoexec) || errors.Is(err, errOTAVolumeUnsafe) || errors.Is(err, errOTAVolumeUnchecked) {
		code = exitcode.Server
	}
	return exitcode.New(code, errors.New(licensedBuildKeptMessage(err)))
}

// licensedBuildKeptMessage is what an activation in a container or a pod says when the licensed build
// is not in the volume: the license is this server's, why the build is not there, what puts it there,
// and how to free the license.
func licensedBuildKeptMessage(err error) string {
	const kept = " To use the license on another server instead, run `olivares deactivate` in this container with the activation key."
	if errors.Is(err, errOTAVolumeNoexec) || errors.Is(err, errOTAVolumeUnsafe) || errors.Is(err, errOTAVolumeUnchecked) {
		return "The license is activated for this server, but " + licensedBuildVolumeRefusal(err).Error() + "." + kept
	}
	return fmt.Sprintf("The license is activated for this server, but the licensed build %s could not be put in the data volume: %v. %s%s", version, err, licensedBuildNext(err), kept)
}

// licensedBuildOffered asks, for the console's activation in a container or a pod, whether the license
// service offers the licensed build of this image's version, with the activation already stored: a
// build that is not offered is said in the answer, and not only as a switch that failed later.
func licensedBuildOffered(ctx context.Context, dataDir, edition string) error {
	src, err := licensedBuildSource(dataDir, edition, version)
	if err != nil {
		return err
	}
	_, _, _, err = licensedManifest(ctx, src, version)
	return err
}

// licensedBuildWake asks the watcher of this server (watchLicensedBuildWithReload) for a look now:
// the console's activation runs in the server itself, which cannot signal itself as the command does.
var licensedBuildWake = make(chan struct{}, 1)

func wakeLicensedBuildWatch() {
	select {
	case licensedBuildWake <- struct{}{}:
	default:
	}
}

// nameThisContainer writes this container's ID into the `docker exec -it olivares` lines of a
// command's help when the help is read in a container whose ID the mount table gives, so the
// command printed there reaches this container whatever it is named (Compose names it after the
// project). Elsewhere the documented name stays.
func nameThisContainer(c *cobra.Command) {
	const documented = "docker exec -it olivares "
	if !strings.Contains(c.Long+c.Example, documented) || !inContainer() {
		return
	}
	ref, read := containerRef()
	if !read {
		return
	}
	c.Long = strings.ReplaceAll(c.Long, documented, "docker exec -it "+ref+" ")
	c.Example = strings.ReplaceAll(c.Example, documented, "docker exec -it "+ref+" ")
}
