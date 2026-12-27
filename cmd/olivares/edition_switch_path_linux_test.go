// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/activation"
)

const (
	editionSwitchPathInside = "OLIVARES_TEST_EDITION_SWITCH_PATH_INSIDE"
	editionSwitchStarts     = "/run/olivares-edition-switch.starts"
)

// Every ring of the edition-switch doorbells starts olivares-edition-switch.service through the
// packaged olivares-edition-switch.path, under a real systemd: the unit of 1.0.2 to
// 1.0.5 watched two files of one directory, and while one of them was absent systemd lost the event
// of a rename over the other (the directory's own event re-arms the unit's watches first). The test
// binary copies itself into a container whose PID 1 is systemd, installs the packaged path unit
// and a stand-in service that only counts its starts (no start limit, so the count is the
// rings'), and rings each doorbell through the product's own writers there.
// OLIVARES_TEST_SYSTEMD_IMAGE names the image: scripts/test-edition-switch-path.sh builds a clean
// systemd host image from packaging/supported-systems.json for the systems it measures.
func TestEditionSwitchPathUnitStartsOnEveryRing(t *testing.T) {
	if os.Getenv(editionSwitchPathInside) == "1" {
		ringEditionSwitchDoorbells(t)
		return
	}
	image := os.Getenv("OLIVARES_TEST_SYSTEMD_IMAGE")
	if image == "" {
		t.Skip("OLIVARES_TEST_SYSTEMD_IMAGE names no image with systemd as /sbin/init (scripts/test-edition-switch-path.sh)")
	}
	runtime := os.Getenv("OLIVARES_TEST_CONTAINER_RUNTIME")
	if runtime == "" {
		runtime = "docker"
	}
	unit, err := filepath.Abs(filepath.Join("..", "..", "packaging", "systemd", "olivares-edition-switch.path"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unit); err != nil {
		t.Fatalf("the packaged path unit: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(runtime, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", runtime, strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	id := run("run", "-d", "--privileged", "--cgroupns=host", "-v", "/sys/fs/cgroup:/sys/fs/cgroup:rw",
		"--tmpfs", "/run", "--tmpfs", "/run/lock", "--tmpfs", "/tmp", "--network", "none", image)
	t.Cleanup(func() { _ = exec.Command(runtime, "rm", "-f", id).Run() })
	booted := ""
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		out, _ := exec.Command(runtime, "exec", id, "systemctl", "is-system-running").Output()
		if booted = strings.TrimSpace(string(out)); booted == "running" || booted == "degraded" {
			break
		}
	}
	if booted != "running" && booted != "degraded" {
		t.Fatalf("systemd in %s did not finish booting: %q", image, booted)
	}
	run("cp", self, id+":/usr/local/bin/edition-switch-path.test")
	run("cp", unit, id+":/etc/systemd/system/olivares-edition-switch.path")
	service := "[Unit]\nDescription=stand-in for olivares-edition-switch.service: counts its starts\nStartLimitIntervalSec=0\n" +
		"[Service]\nType=oneshot\nExecStart=/bin/sh -c 'echo started >> " + editionSwitchStarts + "'\n"
	run("exec", id, "sh", "-c", "printf '%s' \"$1\" > /etc/systemd/system/olivares-edition-switch.service && "+
		"install -d -m 0755 /var/lib/olivares /var/lib/olivares/public && systemctl daemon-reload && "+
		"systemctl start olivares-edition-switch.path && systemctl --version | head -1", "sh", service)
	cmd := exec.Command(runtime, "exec", "-e", editionSwitchPathInside+"=1", id, "/usr/local/bin/edition-switch-path.test",
		"-test.run", "^TestEditionSwitchPathUnitStartsOnEveryRing$", "-test.v")
	out, err := cmd.CombinedOutput()
	t.Logf("in %s:\n%s", image, out)
	if err != nil {
		t.Fatalf("a ring did not start olivares-edition-switch.service in %s: %v", image, err)
	}
}

// ringEditionSwitchDoorbells runs inside the container, as root, beside PID 1.
func ringEditionSwitchDoorbells(t *testing.T) {
	const dataDir = "/var/lib/olivares"
	starts := func() int {
		raw, err := os.ReadFile(editionSwitchStarts)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Count(string(raw), "started\n")
	}
	show := func(unit, prop string) string {
		out, _ := exec.Command("systemctl", "show", "-p", prop, "--value", unit).Output()
		return strings.TrimSpace(string(out))
	}
	// One ring: the service started once, then the path unit waits again.
	ring := func(what string, fn func() error) bool {
		t.Helper()
		before := starts()
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		started := false
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if starts() > before {
				started = true
				break
			}
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if show("olivares-edition-switch.service", "ActiveState") == "inactive" &&
				show("olivares-edition-switch.path", "SubState") == "waiting" {
				break
			}
		}
		return started
	}
	licenseChanged := func() error { return notifyLicenseChanged(dataDir) }
	renewal := func() error { return activation.TouchLicenseChanged(dataDir, time.Now()) }
	if state := show("olivares-edition-switch.path", "SubState"); state != "waiting" {
		t.Fatalf("olivares-edition-switch.path is %q, not waiting", state)
	}
	var missed []string
	const rounds = 6
	measure := func(layout, what string, fn func() error) {
		got := 0
		for i := 0; i < rounds; i++ {
			if ring(what, fn) {
				got++
			}
		}
		t.Logf("%s; %s: %d of %d rings over the existing file started the service", layout, what, got, rounds)
		if got != rounds {
			missed = append(missed, fmt.Sprintf("%s; %s: %d of %d", layout, what, got, rounds))
		}
	}
	once := func(what string, fn func() error) {
		if !ring(what, fn) {
			missed = append(missed, what)
		}
	}
	// Every ring uses license.changed: the command line, a renewal and the console's switch request.
	once("the first license ring creates license.changed", licenseChanged)
	only := "license.changed there"
	measure(only, "olivares activate, license install and uninstall, the console's switch request", licenseChanged)
	measure(only, "the engine's license renewal", renewal)
	// Upgrade from <=1.0.5: license.changed starts at 0644.
	// On systemd 255 (Ubuntu 24.04), the first ring changes 0644 -> 0600 (emitting IN_ATTRIB on the
	// parent directory) and must still start olivares-edition-switch.service every single time (6/6).
	modeChangeGot := 0
	for i := 0; i < rounds; i++ {
		_ = exec.Command("systemctl", "stop", "olivares-edition-switch.path").Run()
		licChanged := filepath.Join(dataDir, activation.PublicSubdir, activation.LicenseChangedFile)
		if err := os.WriteFile(licChanged, []byte("2026-01-01T00:00:00Z\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(licChanged, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("systemctl", "start", "olivares-edition-switch.path").Run(); err != nil {
			t.Fatalf("restart path unit for 0644 round %d: %v", i+1, err)
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if show("olivares-edition-switch.path", "SubState") == "waiting" {
				break
			}
		}
		if ring("0644->0600 license.changed ring", licenseChanged) {
			modeChangeGot++
		}
	}
	t.Logf("0644->0600 transition: %d of %d rings started the service", modeChangeGot, rounds)
	if modeChangeGot != rounds {
		missed = append(missed, fmt.Sprintf("0644->0600 transition: %d of %d", modeChangeGot, rounds))
	}
	if len(missed) > 0 {
		t.Fatalf("rings that did not start olivares-edition-switch.service: %s", strings.Join(missed, "; "))
	}
}
