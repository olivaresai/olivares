// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// slotService is a stand-in license service with one Business key, whose download route offers the
// licensed build of the version offered (none when ""), and which can lose the deactivation.
type slotService struct {
	*activationtest.Service
	channel        *licensedChannel
	downDeactivate atomic.Bool
	activations    atomic.Int32
	deactivations  atomic.Int32
}

func newSlotService(t *testing.T, offered string) *slotService {
	t.Helper()
	s := &slotService{channel: newLicensedChannel(t)}
	s.Service = answersStandIn(t)
	if offered != "" {
		s.channel.publish(offered, []byte("business "+offered), true)
		s.channel.unpin(offered)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/connect/v2/download/"):
			s.channel.server.Config.Handler.ServeHTTP(w, r)
			return
		case r.URL.Path == "/connect/v2/activate":
			s.activations.Add(1)
		case r.URL.Path == "/connect/v2/deactivate":
			s.deactivations.Add(1)
			if s.downDeactivate.Load() {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
		}
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)
	return s
}

// asInstall makes this process a Community build installed as kind, for the CLI and the console. It goes after
// newSlotService, whose stand-in sets the CLI's kind to installUnknown.
func asInstall(t *testing.T, kind string) {
	t.Helper()
	asCommunityEdition(t)
	origCLI, origConsole := activateInstallKind, licenseActivationInstallKind
	t.Cleanup(func() { activateInstallKind, licenseActivationInstallKind = origCLI, origConsole })
	activateInstallKind = func() string { return kind }
	licenseActivationInstallKind = func() string { return kind }
}

// slotPaths are the ways a Community server is activated: the command and the console.
var slotPaths = []struct {
	name     string
	activate func(t *testing.T, dir string) (msg, code string, exit int)
}{
	{"olivares activate", func(t *testing.T, dir string) (string, string, int) {
		out, err := runLicenseCmd(t, false, false, dir, answersKey)
		if err != nil {
			return out + err.Error(), "", exitcode.From(err)
		}
		return out, "", 0
	}},
	{"Settings › Edition", func(t *testing.T, dir string) (string, string, int) {
		holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
		console := newLicenseService(holder, nil, dir, "", osGetenv, "community", discardLogger())
		res, err := console.ActivateLicenseKey(context.Background(), answersKey, false)
		if err != nil {
			t.Fatal(err)
		}
		return res.Message, res.ErrorCode, -1
	}},
}

// anotherServerActivates reports whether a server with another identity can activate the key.
func anotherServerActivates(t *testing.T) error {
	t.Helper()
	base, err := activation.BaseURL(osGetenv)
	if err != nil {
		t.Fatal(err)
	}
	_, err = activation.NewClient(base, version).Activate(context.Background(), activation.ActivateRequest{
		Key: answersKey, Fingerprint: strings.Repeat("b", 64), Hostname: "other", Version: version})
	return err
}

// deactivateFrees runs `olivares deactivate` in dir and requires the slot free afterward.
func deactivateFrees(t *testing.T, dir string) {
	t.Helper()
	if err := anotherServerActivates(t); !errors.Is(err, activation.ErrActivationLimit) {
		t.Fatalf("another server while this one holds the license: %v, want activation_limit", err)
	}
	if out, err := runLicenseCmd(t, true, false, dir, answersKey); err != nil {
		t.Fatalf("deactivate: %v\n%s", err, out)
	}
	if err := anotherServerActivates(t); err != nil {
		t.Fatalf("another server after deactivate: %v", err)
	}
}

// A container or a pod whose image has no licensed build to switch to keeps the activation it made:
// the message says so and never that nothing was changed, `olivares deactivate` frees the license,
// and the server takes the licensed build by itself later. An image older than the paid release
// names the image to pull.
func TestAnActivationWithoutALicensedBuildKeepsTheLicenseItTook(t *testing.T) {
	isolateTemp(t)
	for _, kind := range []string{installContainer, installKubernetes} {
		for _, tc := range []struct {
			name, offered string
			says          []string
		}{
			{"the paid release is older than the image", "1.7.0", []string{"an older release (1.7.0)", "by itself"}},
			{"the paid release is newer than the image", "1.9.0", []string{"a newer release (1.9.0)", "image 1.9.0"}},
			{"the service offers none", "", []string{"by itself"}},
		} {
			for _, p := range slotPaths {
				t.Run(kind+", "+tc.name+", "+p.name, func(t *testing.T) {
					asVersion(t, "1.8.0")
					newSlotService(t, tc.offered)
					asInstall(t, kind)
					dir := answersDataDir(t)
					msg, code, exit := p.activate(t, dir)
					if exit > 0 && exit != exitcode.Server {
						t.Fatalf("exit %d, want %d as before", exit, exitcode.Server)
					}
					if exit < 0 && code != "licensed_build_unavailable" {
						t.Fatalf("console code %q, want licensed_build_unavailable", code)
					}
					if strings.Contains(msg, "Nothing was changed") {
						t.Fatalf("the license service holds the license for this server, and the message says %q", msg)
					}
					for _, want := range append(tc.says, "license is activated", "olivares deactivate") {
						if !strings.Contains(msg, want) {
							t.Fatalf("%q does not say %q", msg, want)
						}
					}
					if tc.offered == "1.9.0" && strings.Contains(msg, "by itself") {
						t.Fatalf("this image never gets that build by itself: %q", msg)
					}
					sw := activation.ReadEditionSwitchStatus(dir)
					if sw == nil || sw.ErrorCode != "licensed_build_pending" {
						t.Fatalf("edition state %+v, want licensed_build_pending", sw)
					}
					deactivateFrees(t, dir)
				})
			}
		}
	}
}

// An answer this server could not store leaves no license held by a server that does not know it:
// the activation is released at the service, and when that does not complete either, the message
// says the license is held and how to free it. Activating again then works.
func TestAnActivationThatCannotBeStoredIsReleased(t *testing.T) {
	for _, lost := range []bool{false, true} {
		for _, p := range slotPaths {
			t.Run(fmt.Sprintf("%s, release lost %v", p.name, lost), func(t *testing.T) {
				s := newSlotService(t, "")
				asInstall(t, installUnknown)
				s.downDeactivate.Store(lost)
				dir := answersDataDir(t)
				readOnlyFrom(t, dir, "answered")
				msg, _, exit := p.activate(t, dir)
				_ = os.Chmod(dir, 0o755)
				if exit > 0 && exit != exitcode.Server {
					t.Fatalf("exit %d, want %d", exit, exitcode.Server)
				}
				if s.deactivations.Load() != 1 {
					t.Fatalf("the service saw %d deactivations, want 1", s.deactivations.Load())
				}
				err := anotherServerActivates(t)
				if !lost {
					if err != nil || !strings.Contains(msg, "released") {
						t.Fatalf("another server: %v; message %q", err, msg)
					}
					return
				}
				if !errors.Is(err, activation.ErrActivationLimit) {
					t.Fatalf("another server: %v, want activation_limit", err)
				}
				for _, want := range []string{"still active for this server", "/portal"} {
					if !strings.Contains(msg, want) {
						t.Fatalf("%q does not say %q", msg, want)
					}
				}
				// The way out the message names: the same activation again, then deactivate.
				s.downDeactivate.Store(false)
				if msg, _, _ := p.activate(t, dir); !holdsAnyActivation(dir) {
					t.Fatalf("activating again stored nothing: %s", msg)
				}
				deactivateFrees(t, dir)
			})
		}
	}
}

// A license that does not verify under this build's key is not stored on a server with no activation,
// so the activation is released and the message does not say that nothing was changed at the service.
func TestAnActivationWhoseLicenseDoesNotVerifyIsReleased(t *testing.T) {
	for _, p := range slotPaths {
		t.Run(p.name, func(t *testing.T) {
			s := newSlotService(t, "")
			asInstall(t, installUnknown)
			untrustedLicenses(t, s.Service)
			dir := answersDataDir(t)
			msg, _, exit := p.activate(t, dir)
			if exit > 0 && exit != exitcode.Server {
				t.Fatalf("exit %d, want %d", exit, exitcode.Server)
			}
			if !strings.Contains(msg, "failed signature verification") || !strings.Contains(msg, "released") {
				t.Fatalf("message %q", msg)
			}
			if err := anotherServerActivates(t); err != nil {
				t.Fatalf("another server: %v", err)
			}
		})
	}
}

// Another activation this server already held is never released by one whose answer is not stored.
func TestAnActivationNotStoredKeepsTheOneThisServerHeld(t *testing.T) {
	for _, p := range slotPaths {
		t.Run(p.name, func(t *testing.T) {
			s := newSlotService(t, "")
			asInstall(t, installUnknown)
			dir := answersDataDir(t)
			if msg, _, _ := p.activate(t, dir); !holdsAnyActivation(dir) {
				t.Fatalf("first activation: %s", msg)
			}
			readOnlyFrom(t, dir, "answered")
			p.activate(t, dir)
			_ = os.Chmod(dir, 0o755)
			if n := s.deactivations.Load(); n != 0 {
				t.Fatalf("the activation this server holds was released (%d)", n)
			}
			if !holdsAnyActivation(dir) {
				t.Fatal("the activation this server held is gone")
			}
		})
	}
}

// The replicas of a deployment are one server to the license service, by the identity in
// OLIVARES_INSTANCE_ID_FILE, and each can keep a data directory of its own. One that cannot store the
// answer does not release the activation the others run on: it says who holds the license.
func TestAReplicaThatCannotStoreItsActivationKeepsTheOneTheOthersHold(t *testing.T) {
	for _, p := range slotPaths {
		t.Run(p.name, func(t *testing.T) {
			s := newSlotService(t, "")
			asInstall(t, installUnknown)
			oneIdentity(t)
			onMachine(t, firstMachine)
			first := answersDataDir(t)
			if msg, _, _ := p.activate(t, first); !holdsAnyActivation(first) {
				t.Fatalf("the first replica's activation: %s", msg)
			}

			onMachine(t, secondMachine)
			second := answersDataDir(t)
			readOnlyFrom(t, second, "answered")
			msg, _, exit := p.activate(t, second)
			_ = os.Chmod(second, 0o755)
			if exit > 0 && exit != exitcode.Server {
				t.Fatalf("exit %d, want %d", exit, exitcode.Server)
			}
			if n := s.deactivations.Load(); n != 0 {
				t.Fatalf("the activation the first replica runs on was released (%d): %s", n, msg)
			}
			if err := anotherServerActivates(t); !errors.Is(err, activation.ErrActivationLimit) {
				t.Fatalf("a server that is not of this deployment: %v, want activation_limit", err)
			}
			for _, want := range []string{"stays active", envInstanceIDFile, "/portal"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("%q does not say %q", msg, want)
				}
			}
		})
	}
}

// An archive install whose data directory cannot run the licensed build refuses before the license
// service is asked, as a container does.
func TestABinaryInstallRefusesItsVolumeBeforeTheServiceIsAsked(t *testing.T) {
	origProbe := probeVolumeExec
	t.Cleanup(func() { probeVolumeExec = origProbe })
	probeVolumeExec = func(string) error {
		return otaVolumeRefusal{errOTAVolumeNoexec, "the data directory is mounted noexec"}
	}
	s := newSlotService(t, "")
	asInstall(t, installBinary)
	for _, p := range slotPaths {
		t.Run(p.name, func(t *testing.T) {
			dir := answersDataDir(t)
			msg, _, exit := p.activate(t, dir)
			if exit > 0 && exit != exitcode.Err {
				t.Fatalf("exit %d, want %d as before", exit, exitcode.Err)
			}
			if !strings.Contains(msg, "noexec") || !strings.Contains(msg, "Nothing was sent") {
				t.Fatalf("message %q", msg)
			}
			if n := s.activations.Load(); n != 0 {
				t.Fatalf("the license service was asked %d times", n)
			}
		})
	}
}

func holdsAnyActivation(dir string) bool {
	st, ok, err := activation.ReadRefreshState(dir)
	return err == nil && ok && st.State == activation.StateActive
}

// readOnlyFrom makes dir take no new file from that step of the next activation on, once.
func readOnlyFrom(t *testing.T, dir, from string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory: this test needs an account that cannot")
	}
	orig := activateStep
	t.Cleanup(func() { activateStep = orig; _ = os.Chmod(dir, 0o755) })
	done := false
	activateStep = func(_ context.Context, step string) {
		if step == from && !done {
			done = true
			_ = os.Chmod(dir, 0o555)
		}
	}
}

// untrustedLicenses makes the service sign with a key this build does not trust.
func untrustedLicenses(t *testing.T, s *activationtest.Service) {
	t.Helper()
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s.Set(func(s *activationtest.Service) { s.Signer = other })
}
