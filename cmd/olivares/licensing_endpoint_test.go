// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license/activation"
)

const imageTestOrigin = "https://licenses-sandbox.example.com"

// useLicensingEndpointFile points the image file at PATH, owned (for the check) by this test's user, as root owns it on
// an image.
func useLicensingEndpointFile(t *testing.T, path string) {
	t.Helper()
	oldPath, oldOwner := licensingEndpointFile, licensingEndpointOwner
	licensingEndpointFile, licensingEndpointOwner = path, os.Getuid()
	t.Cleanup(func() { licensingEndpointFile, licensingEndpointOwner = oldPath, oldOwner })
}

// imageEndpointFile writes CONTENT at a fresh path with MODE and makes it the image file.
func imageEndpointFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "licensing-endpoint")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	useLicensingEndpointFile(t, path)
	return path
}

func TestTheImageLicensingEndpointFileIsTheOneTheImageWrites(t *testing.T) {
	if imageLicensingEndpointFile != "/etc/olivares-appliance/licensing-endpoint" {
		t.Fatalf("the image file is %s", imageLicensingEndpointFile)
	}
	if licensingEndpointOwner != 0 {
		t.Fatalf("the file must be owned by root, not uid %d", licensingEndpointOwner)
	}
}

func TestNoImageLicensingEndpointFileKeepsTheCompiledDefault(t *testing.T) {
	useLicensingEndpointFile(t, filepath.Join(t.TempDir(), "absent"))
	origin, source, err := defaultLicensingEndpoint()
	if err != nil || origin != "https://licenses.olivares.ai" || source != endpointSourceDefault {
		t.Fatalf("no file = %q %q %v, want the production origin from the default", origin, source, err)
	}
}

func TestTheImageLicensingEndpointFileGivesItsOrigin(t *testing.T) {
	for _, content := range []string{imageTestOrigin + "\n", imageTestOrigin, "https://licenses-sandbox.example.com:8443\n",
		"https://[2001:db8::1]:8443\n"} {
		t.Run(strings.TrimSpace(content), func(t *testing.T) {
			imageEndpointFile(t, content, 0o644)
			origin, source, err := defaultLicensingEndpoint()
			if err != nil || origin != strings.TrimSuffix(content, "\n") || source != endpointSourceImage {
				t.Fatalf("%q = %q %q %v", content, origin, source, err)
			}
		})
	}
}

// assertRefusedNaming: a file that is there and not acceptable is an error of one line naming it, never the default.
func assertRefusedNaming(t *testing.T, path, why string) {
	t.Helper()
	origin, _, err := defaultLicensingEndpoint()
	if err == nil {
		t.Fatalf("%s was accepted as %q", why, origin)
	}
	if !strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "\n") || strings.Contains(err.Error(), "licenses.olivares.ai") {
		t.Fatalf("%s: the refusal %q is not one line naming %s", why, err, path)
	}
}

func TestAnImageLicensingEndpointFileThatIsNotOneOriginIsRefused(t *testing.T) {
	for _, content := range []string{"", "\n", "http://licenses-sandbox.example.com\n", "HTTPS://licenses-sandbox.example.com\n",
		imageTestOrigin + "/\n", imageTestOrigin + "/dnf/v1/\n", imageTestOrigin + "?x=1\n", imageTestOrigin + "?\n",
		imageTestOrigin + "#f\n", "https://user@licenses-sandbox.example.com\n", "https://user:pw@licenses-sandbox.example.com\n",
		" " + imageTestOrigin + "\n", imageTestOrigin + " \n", imageTestOrigin + "\t\n", imageTestOrigin + "\r\n",
		imageTestOrigin + "\n\n", imageTestOrigin + "\n" + imageTestOrigin + "\n", "\n" + imageTestOrigin,
		"https://\n", "https://:443\n", imageTestOrigin + ":\n", imageTestOrigin + ":0\n", imageTestOrigin + ":65536\n",
		imageTestOrigin + ":08443\n", imageTestOrigin + ":abc\n", "licenses-sandbox.example.com\n", "https:licenses.example.com\n",
		"https://licenses-sandbox.example.com\x00\n", "https://lic\u00e9nses.example.com\n", strings.Repeat("a", 600)} {
		t.Run(content, func(t *testing.T) {
			assertRefusedNaming(t, imageEndpointFile(t, content, 0o644), "the content "+content)
		})
	}
}

func TestAnImageLicensingEndpointFileOthersCanWriteOrRootDoesNotOwnIsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o664, 0o646, 0o666, 0o620} {
		t.Run(mode.String(), func(t *testing.T) {
			assertRefusedNaming(t, imageEndpointFile(t, imageTestOrigin+"\n", mode), "mode "+mode.String())
		})
	}
	t.Run("another owner", func(t *testing.T) {
		path := imageEndpointFile(t, imageTestOrigin+"\n", 0o644)
		licensingEndpointOwner = os.Getuid() + 1
		assertRefusedNaming(t, path, "a file root does not own")
	})
	t.Run("read-only for everyone is accepted", func(t *testing.T) {
		imageEndpointFile(t, imageTestOrigin+"\n", 0o444)
		if _, _, err := defaultLicensingEndpoint(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestAnImageLicensingEndpointThatIsNotARegularFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte(imageTestOrigin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "licensing-endpoint")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	useLicensingEndpointFile(t, link)
	assertRefusedNaming(t, link, "a symlink to a good file")

	sub := filepath.Join(dir, "a-directory")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	useLicensingEndpointFile(t, sub)
	assertRefusedNaming(t, sub, "a directory")

	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "nothing"), dangling); err != nil {
		t.Fatal(err)
	}
	useLicensingEndpointFile(t, dangling)
	assertRefusedNaming(t, dangling, "a dangling symlink")
}

// openFirstConnect opens a fresh data directory the way `license connect start` does, with ENDPOINT as --endpoint.
func openFirstConnect(t *testing.T, endpoint string) (*connectRun, error) {
	t.Helper()
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	common := connectCommonFlags{dataDir: t.TempDir(), endpoint: endpoint, timeout: time.Second}
	create := func(origin string, _ *connectState) (*connectState, error) {
		return &connectState{Schema: connectStateSchema, Endpoint: origin}, nil
	}
	run, err := openConnectRun(&common, create, nil)
	if err == nil {
		t.Cleanup(func() { _ = run.store.Close() })
	}
	return run, err
}

func TestAFirstConnectUsesTheImageFileThenTheDefaultAndReportsWhichOne(t *testing.T) {
	t.Run("image file", func(t *testing.T) {
		imageEndpointFile(t, imageTestOrigin+"\n", 0o644)
		run, err := openFirstConnect(t, "")
		if err != nil {
			t.Fatal(err)
		}
		rep := run.report("approval_pending")
		if run.ep.origin != imageTestOrigin || rep["endpoint"] != imageTestOrigin || rep["endpoint_source"] != endpointSourceImage {
			t.Fatalf("origin %q, report %v", run.ep.origin, rep)
		}
	})
	t.Run("no file", func(t *testing.T) {
		useLicensingEndpointFile(t, filepath.Join(t.TempDir(), "absent"))
		run, err := openFirstConnect(t, "")
		if err != nil {
			t.Fatal(err)
		}
		rep := run.report("approval_pending")
		if run.ep.origin != "https://licenses.olivares.ai" || rep["endpoint_source"] != endpointSourceDefault {
			t.Fatalf("origin %q, report %v", run.ep.origin, rep)
		}
	})
	t.Run("OLIVARES_LICENSE_SERVICE outranks the file, as for activate", func(t *testing.T) {
		imageEndpointFile(t, imageTestOrigin+"\n", 0o644)
		t.Setenv(activation.EnvBaseURL, "https://sandbox.example.net")
		run, err := openFirstConnect(t, "")
		if err != nil {
			t.Fatal(err)
		}
		if rep := run.report("approval_pending"); run.ep.origin != "https://sandbox.example.net" || rep["endpoint_source"] != endpointSourceEnv {
			t.Fatalf("origin %q, report %v", run.ep.origin, rep)
		}
	})
	t.Run("--endpoint outranks OLIVARES_LICENSE_SERVICE", func(t *testing.T) {
		t.Setenv(activation.EnvBaseURL, "https://sandbox.example.net")
		run, err := openFirstConnect(t, "https://licenses.example.net")
		if err != nil {
			t.Fatal(err)
		}
		if run.ep.origin != "https://licenses.example.net" {
			t.Fatalf("origin %q", run.ep.origin)
		}
	})
	t.Run("a bad OLIVARES_LICENSE_SERVICE is an error, never production", func(t *testing.T) {
		t.Setenv(activation.EnvBaseURL, "http://sandbox.example.net")
		if origin, _, err := defaultLicensingEndpoint(); err == nil || !strings.Contains(err.Error(), activation.EnvBaseURL) {
			t.Fatalf("origin %q, err %v", origin, err)
		}
	})
	t.Run("--endpoint outranks a file it never reads", func(t *testing.T) {
		imageEndpointFile(t, "not an origin\n", 0o666)
		run, err := openFirstConnect(t, "https://licenses.example.net")
		if err != nil {
			t.Fatal(err)
		}
		if rep := run.report("approval_pending"); run.ep.origin != "https://licenses.example.net" || rep["endpoint_source"] != endpointSourceFlag {
			t.Fatalf("origin %q, report %v", run.ep.origin, rep)
		}
	})
	t.Run("a bad file stops the first connect", func(t *testing.T) {
		path := imageEndpointFile(t, imageTestOrigin+"/path\n", 0o644)
		_, err := openFirstConnect(t, "")
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("a bad image file = %v, want a refusal naming %s", err, path)
		}
	})
}

// Through the command: the origin a data directory recorded at its first connect outranks any image file later, and
// --endpoint is reported as the flag's.
func TestConnectReportsTheFlagThenTheStoredOriginWhateverTheImageFileSays(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	imageEndpointFile(t, imageTestOrigin+"\n", 0o644)
	code, rep := c.start()
	if code != exitcode.OK || rep["endpoint"] != stub.srv.URL || rep["endpoint_source"] != endpointSourceFlag {
		t.Fatalf("start --endpoint = %d %v", code, rep)
	}
	imageEndpointFile(t, "not an origin\n", 0o666)
	code, rep = c.run("start")
	if code != exitcode.OK || rep["endpoint"] != stub.srv.URL || rep["endpoint_source"] != endpointSourceStored {
		t.Fatalf("a repeat with no --endpoint = %d %v (%s)", code, rep, c.lastError)
	}
	if c.state().Endpoint != stub.srv.URL {
		t.Fatalf("the recorded origin moved to %q", c.state().Endpoint)
	}
}

func TestAFirstConnectRefusedOnABadImageFileRecordsNothingAndSendsNothing(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	path := imageEndpointFile(t, imageTestOrigin+"\n", 0o646)
	code, _ := c.run("start", "--business-id", "bus_1", "--holder-id", "sub_1", "--license-id", "lic_1")
	if code == exitcode.OK || !strings.Contains(c.lastError, path) {
		t.Fatalf("start with a bad image file = %d %q", code, c.lastError)
	}
	if _, err := os.Stat(filepath.Join(c.dir, connectDirName, connectStateFileName)); err == nil {
		t.Fatal("a refused first connect recorded a state")
	}
	if seen, _ := stub.snapshot(); len(seen) != 0 {
		t.Fatalf("a refused first connect sent %d requests", len(seen))
	}
}

// enterpriseSource builds the licensed update source as `upgrade --enterprise` does, with a live license and a token.
func enterpriseSource(t *testing.T, endpoint string) (*upgradeOptions, error) {
	t.Helper()
	hermeticUpgradeEnv(t)
	t.Setenv("OLIVARES_UPGRADE_TOKEN", "test-download-token")
	dataDir := t.TempDir()
	installDevLicense(t, dataDir)
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	o := &upgradeOptions{enterprise: true, dataDir: dataDir, endpoint: endpoint, timeout: time.Second}
	_, cleanup, err := buildUpdateSource(o, pub)
	if cleanup != nil {
		cleanup()
	}
	return o, err
}

func TestTheLicensedDownloadFollowsTheImageFileWhenNoEndpointIsGiven(t *testing.T) {
	t.Run("image file", func(t *testing.T) {
		imageEndpointFile(t, imageTestOrigin+"\n", 0o644)
		if o, err := enterpriseSource(t, ""); err != nil || o.endpoint != imageTestOrigin {
			t.Fatalf("endpoint %q, %v", o.endpoint, err)
		}
	})
	t.Run("no file", func(t *testing.T) {
		useLicensingEndpointFile(t, filepath.Join(t.TempDir(), "absent"))
		if o, err := enterpriseSource(t, ""); err != nil || o.endpoint != "https://licenses.olivares.ai" {
			t.Fatalf("endpoint %q, %v", o.endpoint, err)
		}
	})
	t.Run("--endpoint", func(t *testing.T) {
		imageEndpointFile(t, "not an origin\n", 0o666)
		if o, err := enterpriseSource(t, "https://licenses.example.net"); err != nil || o.endpoint != "https://licenses.example.net" {
			t.Fatalf("endpoint %q, %v", o.endpoint, err)
		}
	})
	t.Run("a bad file", func(t *testing.T) {
		path := imageEndpointFile(t, "https://u@licenses-sandbox.example.com\n", 0o644)
		if o, err := enterpriseSource(t, ""); err == nil || !strings.Contains(err.Error(), path) || o.endpoint != "" {
			t.Fatalf("endpoint %q, %v: want a refusal naming %s", o.endpoint, err, path)
		}
	})
}
