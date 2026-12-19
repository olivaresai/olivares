// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/release"
)

// licensedChannel is a stand-in of the license service's entitled download: releases by version
// at /connect/v2/download/<version>/biz/, and the channel's newest at /connect/v2/download/stable/biz/.
type licensedChannel struct {
	t      *testing.T
	priv   ed25519.PrivateKey
	mu     sync.Mutex
	files  map[string][]byte // path -> body
	down   bool
	server *httptest.Server
	asked  []string
}

func newLicensedChannel(t *testing.T) *licensedChannel {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(nil)
	c := &licensedChannel{t: t, priv: priv, files: map[string][]byte{}}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.asked = append(c.asked, r.URL.Path)
		if user, pass, ok := r.BasicAuth(); !ok || user != "license" || !strings.HasPrefix(pass, activation.ChannelTokenPrefix) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if c.down {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		body, ok := c.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(c.server.Close)
	pub := priv.Public().(ed25519.PublicKey)
	old := licensedBuildKeys
	licensedBuildKeys = func() (ed25519.PublicKey, ed25519.PublicKey) { return pub, nil }
	t.Cleanup(func() { licensedBuildKeys = old })
	t.Setenv(activation.EnvBaseURL, c.server.URL)
	return c
}

// publish puts the licensed build ver (a binary holding bin) in the channel: under its version, and
// as the channel's newest when stable is true.
func (c *licensedChannel) publish(ver string, bin []byte, stable bool) {
	c.t.Helper()
	art := tarGzBinary(c.t, bin)
	name := "olivares_" + ver + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	sum := sha256.Sum256(art)
	m := release.Manifest{
		SchemaVersion: release.ManifestSchemaVersion, Channel: release.ChannelStable, Version: ver,
		ReleasedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Artifacts:  []release.Artifact{{OS: runtime.GOOS, Arch: runtime.GOARCH, Filename: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(art))}},
	}
	mb, err := json.Marshal(m)
	if err != nil {
		c.t.Fatal(err)
	}
	sig := []byte(base64.StdEncoding.EncodeToString(release.SignManifest(mb, c.priv)))
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files["/connect/v2/download/"+ver+"/biz/"+name] = art
	c.files["/connect/v2/download/"+ver+"/biz/manifest.json"] = mb
	c.files["/connect/v2/download/"+ver+"/biz/manifest.json.sig"] = sig
	if stable {
		c.files["/connect/v2/download/stable/biz/manifest.json"] = mb
		c.files["/connect/v2/download/stable/biz/manifest.json.sig"] = sig
	}
}

// unpin removes the by-version manifest of ver, as a service that keeps only the channel's newest.
func (c *licensedChannel) unpin(ver string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.files, "/connect/v2/download/"+ver+"/biz/manifest.json")
	delete(c.files, "/connect/v2/download/"+ver+"/biz/manifest.json.sig")
}

// activatedVolume is a data volume with a live Business activation and a store file.
func activatedVolume(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, activation.ChannelCredentialFile), []byte(activation.ChannelTokenPrefix+"test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{InstanceID: "inst_1", RefreshToken: "rt", Edition: "business",
		State: activation.StateActive, ActivatedAt: time.Now().UTC(), RefreshAfter: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, coreStoreFile), []byte("the store"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// snapshot is every file of dir outside ota/ and public/ with its bytes and modification time.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			if rel == appliedDirName || rel == activation.PublicSubdir {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fi, _ := d.Info()
		out[rel] = string(b) + "@" + fi.ModTime().String()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func asVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

func asCommunityEdition(t *testing.T) {
	t.Helper()
	old := thisEdition.name
	thisEdition.name = "community"
	t.Cleanup(func() { thisEdition.name = old })
}

// The licensed build of the image's own version goes into the volume, recorded as the edition it is,
// and nothing outside ota/ changes: the store is not opened.
func TestFetchLicensedBuildTakesTheImageVersionIntoTheVolumeOnly(t *testing.T) {
	isolateTemp(t)
	ch := newLicensedChannel(t)
	ch.publish("1.8.0", []byte("business 1.8.0"), false)
	ch.publish("1.9.0", []byte("business 1.9.0"), true)
	asVersion(t, "1.8.0")
	dir := activatedVolume(t)
	before := snapshot(t, dir)

	m, err := fetchLicensedBuild(context.Background(), dir, "business", "1.8.0", io.Discard)
	if err != nil || m.Version != "1.8.0" {
		t.Fatalf("fetch = %v, %v", m.Version, err)
	}
	if got, _ := os.ReadFile(appliedBinaryPath(dir)); string(got) != "business 1.8.0" {
		t.Fatalf("the slot holds %q", got)
	}
	if v := appliedLicensedVersion(dir); v != "1.8.0" {
		t.Fatalf("applied licensed version = %q", v)
	}
	if after := snapshot(t, dir); !mapsEqual(before, after) {
		t.Fatalf("files outside ota/ changed:\nbefore %v\nafter  %v", before, after)
	}
}

// A service that keeps only the channel's newest is asked for it, and its release is taken only when
// it is the image's version; an older or a newer one is refused with nothing changed.
func TestFetchLicensedBuildFallsBackToTheChannelOnlyForTheSameVersion(t *testing.T) {
	isolateTemp(t)
	for _, tc := range []struct {
		name, channel string
		ok            bool
		says          string
	}{
		{"the channel holds this version", "1.8.0", true, ""},
		{"the channel is older (a release day)", "1.7.0", false, "an older release (1.7.0)"},
		{"the channel is newer", "1.9.0", false, "a newer release (1.9.0)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := newLicensedChannel(t)
			ch.publish(tc.channel, []byte("business "+tc.channel), true)
			ch.unpin(tc.channel)
			asVersion(t, "1.8.0")
			dir := activatedVolume(t)
			_, err := fetchLicensedBuild(context.Background(), dir, "business", "1.8.0", io.Discard)
			if tc.ok {
				if err != nil || appliedLicensedVersion(dir) != "1.8.0" {
					t.Fatalf("fetch = %v, applied %q", err, appliedLicensedVersion(dir))
				}
				return
			}
			if !errors.Is(err, errLicensedBuildNotInChannel) || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("fetch = %v, want a refusal saying %q", err, tc.says)
			}
			if _, serr := os.Stat(filepath.Join(dir, appliedDirName, appliedReleaseName)); !errors.Is(serr, fs.ErrNotExist) {
				t.Fatalf("a refusal left evidence in the volume: %v", serr)
			}
		})
	}
}

// The release-day window: the image is newer than the licensed build applied and the channel does
// not offer the image's version yet. On a live activation the applied licensed build keeps running,
// saying so; without one, or for `activate` and `upgrade`, the image runs as before.
func TestAnOlderLicensedBuildKeepsRunningOnALiveActivation(t *testing.T) {
	isolateTemp(t)
	asCommunityEdition(t)
	ch := newLicensedChannel(t)
	ch.publish("1.7.0", []byte("business 1.7.0"), true)
	asVersion(t, "1.7.0")
	dir := activatedVolume(t)
	if _, err := fetchLicensedBuild(context.Background(), dir, "business", "1.7.0", io.Discard); err != nil {
		t.Fatal(err)
	}
	asVersion(t, "1.8.0")
	image := filepath.Join(t.TempDir(), "olivares")
	if err := os.WriteFile(image, []byte("community 1.8.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	pub, _ := licensedBuildKeys()
	reader := func(d string) (release.Manifest, appliedEvidence, error) { return readAppliedEvidence(d, pub) }
	run := func(keep bool) (string, string) {
		var execed string
		var warn strings.Builder
		if err := handOverToAppliedKeeping(dir, image, reader, keep, io.Discard, &warn, func(p string) error { execed = execedFile(p); return nil }); err != nil {
			t.Fatal(err)
		}
		return execed, warn.String()
	}
	if got, warn := run(true); got != appliedBinaryPath(dir) || !strings.Contains(warn, "running the licensed build 1.7.0 (Olivares AI Business) from the data volume until 1.8.0 is available") {
		t.Fatalf("on a live activation the hand-over ran %q (%s), want the applied licensed build", got, warn)
	}
	if got, _ := run(false); got != "" {
		t.Fatalf("without a live activation the hand-over ran %q, want the image", got)
	}
	if !keepsLicensedBuild([]string{"olivares", "serve"}, dir) || keepsLicensedBuild([]string{"olivares", "activate"}, dir) ||
		keepsLicensedBuild([]string{"olivares", "upgrade"}, dir) || keepsLicensedBuild([]string{"olivares", "serve"}, t.TempDir()) {
		t.Fatal("keepsLicensedBuild: serve keeps the licensed build on a live activation; activate and upgrade, and a volume with none, do not")
	}
}

// A start of a newer image fetches its licensed build before the hand-over and touches nothing but
// ota/ and the edition state; when the build is not there yet it says so in the edition state.
func TestPrepareLicensedBuildAtStart(t *testing.T) {
	isolateTemp(t)
	asCommunityEdition(t)
	ch := newLicensedChannel(t)
	ch.publish("1.7.0", []byte("business 1.7.0"), true)
	asVersion(t, "1.8.0")
	dir := activatedVolume(t)
	before := snapshot(t, dir)

	var log strings.Builder
	prepareLicensedBuild(context.Background(), dir, "/usr/local/bin/olivares", &log)
	sw := activation.ReadEditionSwitchStatus(dir)
	if sw == nil || sw.ErrorCode != "licensed_build_pending" || !strings.Contains(sw.Message, "1.8.0") || !strings.Contains(log.String(), "not in the data volume yet") {
		t.Fatalf("pending state = %+v, log %q", sw, log.String())
	}
	ch.publish("1.8.0", []byte("business 1.8.0"), true)
	log.Reset()
	prepareLicensedBuild(context.Background(), dir, "/usr/local/bin/olivares", &log)
	if appliedLicensedVersion(dir) != "1.8.0" || !strings.Contains(log.String(), "Olivares AI Business 1.8.0 is in the data volume") {
		t.Fatalf("applied %q, log %q", appliedLicensedVersion(dir), log.String())
	}
	if after := snapshot(t, dir); !mapsEqual(before, after) {
		t.Fatalf("a start changed files outside ota/ and public/ before the hand-over:\nbefore %v\nafter  %v", before, after)
	}
	if !licensedBuildDue(dir, "/usr/local/bin/olivares", "1.8.0") {
		t.Fatal("a Community server with the licensed build of its version in the volume must restart onto it")
	}
}

// The replicas of one deployment present the identity their Secret holds.
func TestTheInstanceIdentityComesFromTheSecretWhenGiven(t *testing.T) {
	dir := t.TempDir()
	id := strings.Repeat("ab", 32)
	idFile := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(idFile, []byte(id+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envInstanceIDFile, idFile)
	if fp, err := instanceFingerprintFile(dir); err != nil || fp != id {
		t.Fatalf("fingerprint = %q, %v; want the Secret's", fp, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "instance-fingerprint")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("with an identity from the Secret, none is written in the volume")
	}
	if err := os.WriteFile(idFile, []byte("not-hex"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := instanceFingerprintFile(dir); err == nil {
		t.Fatal("a malformed identity must be refused, not replaced")
	}
}

// A license given in the environment seeds a server; once the server is activated with its key, the
// license it renews in the data directory is the one in force.
func TestTheRenewedLicenseSupersedesTheEnvironmentOnceActivated(t *testing.T) {
	seedFile := filepath.Join(t.TempDir(), "seed.lic")
	if err := os.WriteFile(seedFile, []byte("file-license\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"OLIVARES_LICENSE", map[string]string{"OLIVARES_LICENSE": "env-license"}, licenseSourceEnvInline},
		{"OLIVARES_LICENSE_PATH", map[string]string{"OLIVARES_LICENSE_PATH": seedFile}, licenseSourceEnvPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			getenv := func(k string) string { return tc.env[k] }
			if src, err := resolveLicense("", dir, getenv); err != nil || src.Kind != tc.want {
				t.Fatalf("not activated: source %+v, %v", src, err)
			}
			dir = activatedVolume(t)
			if err := os.WriteFile(licenseDataDirPath(dir), []byte("renewed-license\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if src, err := resolveLicense("", dir, getenv); err != nil || src.Kind != licenseSourceDataDir || src.Blob != "renewed-license" {
				t.Fatalf("activated: source %+v, %v", src, err)
			}
			if src, _ := resolveLicense(filepath.Join(dir, licenseFileName), dir, getenv); src.Kind != licenseSourceFlag {
				t.Fatalf("an explicit --license keeps its precedence: %+v", src)
			}
		})
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// The activation command a container's own help prints reaches that container whatever its
// name: Compose names it after the project, so the documented name olivares would miss it.
func TestTheActivateHelpInAContainerNamesThisContainer(t *testing.T) {
	origIn, origRef := inContainer, containerRef
	t.Cleanup(func() { inContainer, containerRef = origIn, origRef })
	inContainer = func() bool { return true }
	containerRef = func() (string, bool) { return "3f2a9c41b7de", true }
	for _, sub := range []string{"activate", "deactivate"} {
		out, _, err := execRoot(t, sub, "--help")
		if err != nil {
			t.Fatal(err)
		}
		if want := "docker exec -it 3f2a9c41b7de olivares " + sub; !strings.Contains(out, want) {
			t.Errorf("%s help does not say %q:\n%s", sub, want, out)
		}
		if strings.Contains(out, "docker exec -it olivares ") {
			t.Errorf("%s help still names a container that may not be this one:\n%s", sub, out)
		}
	}
	// Outside a container, or where the ID cannot be read, the documented name stays.
	inContainer = func() bool { return false }
	out, _, err := execRoot(t, "activate", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "docker exec -it olivares olivares activate") {
		t.Errorf("activate help outside a container lost the documented command:\n%s", out)
	}
}

// A server given its activation key stays due for an activation until its data directory holds
// one, so a first start that could not reach the license service is retried while it runs.
func TestAnActivationKeyIsRetriedUntilTheServerIsActivated(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(envActivationKeyFile, "")
	if activationPendingAtStart(dir) {
		t.Fatal("a server given no activation key is due for an activation")
	}
	t.Setenv(envActivationKeyFile, filepath.Join(t.TempDir(), "activation-key"))
	if !activationPendingAtStart(dir) {
		t.Fatal("a server given its key and never activated is not due for an activation")
	}
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{
		InstanceID: strings.Repeat("a", 64), RefreshToken: "r", Edition: "business",
		State: "active", ActivatedAt: time.Now(), RefreshAfter: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if activationPendingAtStart(dir) {
		t.Fatal("an activated server is still due for an activation with its key")
	}
}

// Kubernetes mounts every item of a Secret as a link into a timestamped directory
// (instance-id -> ..data/instance-id, ..data -> ..2026_12_11_03_45_29.1). The identity and the
// activation key are read through those links, as the pod sees them.
func TestTheIdentityAndTheKeyAreReadFromAKubernetesSecretMount(t *testing.T) {
	mount := t.TempDir()
	stamp := filepath.Join(mount, "..2026_12_11_03_45_29.1")
	if err := os.Mkdir(stamp, 0o755); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("cd", 32)
	for name, body := range map[string]string{"instance-id": id, "activation-key": "OLV-KEY-1234"} {
		if err := os.WriteFile(filepath.Join(stamp, name), []byte(body+"\n"), 0o440); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Base(stamp), filepath.Join(mount, "..data")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"instance-id", "activation-key"} {
		if err := os.Symlink(filepath.Join("..data", name), filepath.Join(mount, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(envInstanceIDFile, filepath.Join(mount, "instance-id"))
	t.Setenv(envActivationKeyFile, filepath.Join(mount, "activation-key"))
	if fp, err := instanceFingerprintFile(t.TempDir()); err != nil || fp != id {
		t.Fatalf("fingerprint = %q, %v; want the identity the Secret mount holds", fp, err)
	}
	if key := activationKeyFromFile(); key != "OLV-KEY-1234" {
		t.Fatalf("activation key = %q, want the one the Secret mount holds", key)
	}
	if _, err := readMountedSecret(mount, 4<<10); err == nil {
		t.Fatal("readMountedSecret accepted a directory")
	}
	big := filepath.Join(stamp, "too-big")
	if err := os.WriteFile(big, make([]byte, 17), 0o440); err != nil {
		t.Fatal(err)
	}
	if _, err := readMountedSecret(big, 16); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("readMountedSecret on an oversized file = %v, want a size refusal", err)
	}
	// --key-file uses the same bounded, symlink-following reader as mounted secrets.
	if key, err := readActivationKeySecret(newActivateCmd(), nil, filepath.Join(mount, "activation-key")); err != nil || key != "OLV-KEY-1234" {
		t.Fatalf("readActivationKeySecret(--key-file symlink) = %q, %v; want OLV-KEY-1234", key, err)
	}
	oversized := filepath.Join(stamp, "oversized-key")
	if err := os.WriteFile(oversized, make([]byte, (4<<10)+1), 0o440); err != nil {
		t.Fatal(err)
	}
	if _, err := readActivationKeySecret(newActivateCmd(), nil, oversized); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("readActivationKeySecret(--key-file >4KiB) = %v, want a size refusal", err)
	}
}

// A licensed container image (e.g. olivares-enterprise_<v>-<arch>.tar loaded into a customer's
// registry) keeps the registry-only contract: watchLicensedBuild never fetches into ota/ and never
// requests a self-restart onto ota/, and licensedBuildDue stays false even if ota/ holds a build.
func TestWatchLicensedBuildDoesNotFetchOrRestartOnLicensedImage(t *testing.T) {
	isolateTemp(t)
	ch := newLicensedChannel(t)
	ch.publish("1.8.0", []byte("enterprise 1.8.0"), true)
	asVersion(t, "1.8.0")

	origEd := thisEdition.name
	origIn, origPod, origBin := inContainer, inPod, runningBinary
	t.Cleanup(func() {
		thisEdition.name = origEd
		inContainer, inPod, runningBinary = origIn, origPod, origBin
	})
	thisEdition.name = "enterprise"
	inContainer = func() bool { return true }
	inPod = func() bool { return false }
	runningBinary = func() (string, error) { return "/usr/local/bin/olivares", nil }

	dir := activatedVolume(t)
	t.Setenv(envActivationKeyFile, "")
	t.Setenv(envLicensedBuildRecheck, "1s")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restart := &selfRestart{cancel: cancel}
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchLicensedBuild(ctx, dir, restart, nil)
	}()

	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		cancel()
		<-done
	}

	ch.mu.Lock()
	asked := append([]string(nil), ch.asked...)
	ch.mu.Unlock()
	if len(asked) != 0 {
		t.Fatalf("licensed container image fetched from channel on tick: %v", asked)
	}
	if got := appliedLicensedVersion(dir); got != "" {
		t.Fatalf("licensed container image wrote into ota/: applied version %q", got)
	}
	if reason := restart.requested(); reason != "" {
		t.Fatalf("licensed container image requested self-restart: %q", reason)
	}

	// Even if a volume already carries an applied build of the same version, a licensed image
	// binary running outside ota/ must never treat itself as due for a handover restart.
	if _, err := fetchLicensedBuild(context.Background(), dir, "business", "1.8.0", io.Discard); err != nil {
		t.Fatal(err)
	}
	if licensedBuildDue(dir, "/usr/local/bin/olivares", "1.8.0") {
		t.Fatal("licensedBuildDue returned true for a licensed image binary outside ota/")
	}
}

// A refused activation under a volume-local identity must not pin the server to that identity once
// an operator supplies OLIVARES_INSTANCE_ID_FILE.
func TestActivatedUnderVolumeIdentityIgnoresRefusedActivation(t *testing.T) {
	dir := t.TempDir()
	fpPath := filepath.Join(dir, "instance-fingerprint")
	if err := os.WriteFile(fpPath, []byte(strings.Repeat("12", 32)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{
		InstanceID: "inst_refused", RefreshToken: "rt", Edition: "business",
		State: activation.StateRefused, ActivatedAt: time.Now().UTC(), RefreshAfter: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if activatedUnderVolumeIdentity(dir, fpPath) {
		t.Fatal("activatedUnderVolumeIdentity returned true for a refused activation")
	}
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{
		InstanceID: "inst_live", RefreshToken: "rt", Edition: "business",
		State: activation.StateActive, ActivatedAt: time.Now().UTC(), RefreshAfter: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if !activatedUnderVolumeIdentity(dir, fpPath) {
		t.Fatal("activatedUnderVolumeIdentity returned false for an active volume activation")
	}
}

// On a licensed container image whose start activation failed transiently, watchLicensedBuildWithReload
// retries the activation and triggers license reconciliation once it succeeds, without ever fetching
// into ota/ or requesting a self-restart.
func TestWatchLicensedBuildLicensedImageRetriesActivationAndReconcilesWithoutFetch(t *testing.T) {
	isolateTemp(t)
	ch := newLicensedChannel(t)
	ch.publish("1.8.0", []byte("enterprise 1.8.0"), true)
	asVersion(t, "1.8.0")

	origEd := thisEdition.name
	origIn, origPod, origBin := inContainer, inPod, runningBinary
	origRetry, origActivate := activationRetryInterval, runActivateAtStart
	t.Cleanup(func() {
		thisEdition.name = origEd
		inContainer, inPod, runningBinary = origIn, origPod, origBin
		activationRetryInterval, runActivateAtStart = origRetry, origActivate
	})
	thisEdition.name = "enterprise"
	inContainer = func() bool { return true }
	inPod = func() bool { return false }
	runningBinary = func() (string, error) { return "/usr/local/bin/olivares", nil }
	activationRetryInterval = 20 * time.Millisecond

	dir := t.TempDir()
	keyFile := filepath.Join(t.TempDir(), "activation-key")
	if err := os.WriteFile(keyFile, []byte("OAI-TEST-KEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envActivationKeyFile, keyFile)

	var attempts atomic.Int32
	runActivateAtStart = func(_ context.Context, dataDir, _ string, _ io.Writer) {
		if attempts.Add(1) == 1 {
			return // simulate transient outage on first retry
		}
		_ = os.WriteFile(filepath.Join(dataDir, activation.ChannelCredentialFile), []byte(activation.ChannelTokenPrefix+"test\n"), 0o600)
		_ = activation.WriteRefreshState(dataDir, &activation.RefreshState{
			InstanceID: "inst_1", RefreshToken: "rt", Edition: "business",
			State: activation.StateActive, ActivatedAt: time.Now().UTC(), RefreshAfter: time.Now().Add(time.Hour),
		})
	}

	var reconciled atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	restart := &selfRestart{cancel: cancel}
	watchLicensedBuildWithReload(ctx, dir, restart, func(context.Context) {
		reconciled.Add(1)
	}, nil)

	if attempts.Load() < 2 {
		t.Fatalf("expected at least 2 retry attempts, got %d", attempts.Load())
	}
	if reconciled.Load() != 1 {
		t.Fatalf("expected license reconcile callback once, got %d", reconciled.Load())
	}
	ch.mu.Lock()
	asked := append([]string(nil), ch.asked...)
	ch.mu.Unlock()
	if len(asked) != 0 {
		t.Fatalf("licensed container image fetched after retry activation: %v", asked)
	}
	if reason := restart.requested(); reason != "" {
		t.Fatalf("licensed container image requested restart after retry activation: %q", reason)
	}
}

// A Community container with a noexec data volume fails fast before creating a volume fingerprint
// or contacting the license service, so it never claims a remote slot or burns --transfer.
func TestNoexecContainerFailsFastBeforeContactingLicenseService(t *testing.T) {
	asCommunityEdition(t)
	origKind, origProbe := activateInstallKind, probeVolumeExec
	origLicKind := licenseActivationInstallKind
	t.Cleanup(func() {
		activateInstallKind = origKind
		probeVolumeExec = origProbe
		licenseActivationInstallKind = origLicKind
	})
	activateInstallKind = func() string { return installContainer }
	licenseActivationInstallKind = func() string { return installContainer }
	probeVolumeExec = func(string) error { return fmt.Errorf("%w: mounted noexec", errOTAVolumeNoexec) }

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)

	dir := t.TempDir()
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("OAI-A-B-C-D-E\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := execRoot(t, "activate", "--data-dir", dir, "--key-file", keyFile)
	if err == nil || !strings.Contains(err.Error(), "noexec") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("CLI activate on noexec container = %v, want noexec fast-fail", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("CLI activate contacted license service %d times before noexec check", hits.Load())
	}
	if _, serr := os.Stat(filepath.Join(dir, "instance-fingerprint")); !errors.Is(serr, fs.ErrNotExist) {
		t.Fatalf("CLI activate wrote instance-fingerprint on noexec volume: %v", serr)
	}

	svc := &licenseService{
		dataDir: dir,
		edition: "community",
		getenv: func(k string) string {
			if k == activation.EnvBaseURL {
				return srv.URL
			}
			return ""
		},
	}
	res, err := svc.ActivateLicenseKey(context.Background(), "OAI-A-B-C-D-E", false)
	if err != nil {
		t.Fatalf("console ActivateLicenseKey error = %v", err)
	}
	if res.ErrorCode != errOTAVolumeNoexec.Error() || !strings.Contains(res.Message, "Nothing was changed") {
		t.Fatalf("console ActivateLicenseKey on noexec = %+v, want ota_volume_noexec", res)
	}
	if hits.Load() != 0 {
		t.Fatalf("console ActivateLicenseKey contacted license service %d times before noexec check", hits.Load())
	}
}
