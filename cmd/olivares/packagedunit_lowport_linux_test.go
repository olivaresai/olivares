// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// The deb and rpm unit (packaging/systemd/olivares.service) lets the engine listen on a port
// below 1024, 443 the one people ask for, and lets nothing it starts do so. These tests read
// the unit's account, NoNewPrivileges and capability lines and start a process the way systemd
// starts the engine under them: an account that is not root, holding the unit's ambient
// capabilities and no others, in its own user and network namespace, so no port of the host
// is touched.
const unitLowPortStage = "OLIVARES_TEST_UNIT_LOW_PORT_STAGE"

const packageUnitPath = "../../packaging/systemd/olivares.service"

// unitCapabilityNumbers are the capabilities these tests can give; a unit that names another fails them.
var unitCapabilityNumbers = map[string]uintptr{"CAP_NET_BIND_SERVICE": unix.CAP_NET_BIND_SERVICE}

// The engine under the unit passes the probe the port route makes before it saves 443.
func TestPackagedUnitServesAPortBelow1024(t *testing.T) {
	if os.Getenv(unitLowPortStage) == "bind" {
		if err := probeListenPort(defaultHTTPListen, 443); err != nil {
			fmt.Println("FAIL the engine cannot listen on 443 under the unit:", err)
			os.Exit(1)
		}
		fmt.Println("PASS the engine listens on 443 under the unit")
		os.Exit(0)
	}
	runUnderPackagedUnit(t, "^TestPackagedUnitServesAPortBelow1024$", "bind")
}

// What the engine starts holds no capability: serve runs keepCapabilitiesToSelf, after which
// the engine still listens on 443 (a saved port applies at a self-restart, in the same
// process) and a program it starts holds nothing and cannot listen on 443.
func TestPackagedUnitKeepsTheCapabilityToTheEngine(t *testing.T) {
	switch os.Getenv(unitLowPortStage) {
	case "engine":
		os.Exit(unitLowPortEngine())
	case "program":
		os.Exit(unitLowPortProgram())
	}
	out := runUnderPackagedUnit(t, "^TestPackagedUnitKeepsTheCapabilityToTheEngine$", "engine")
	if strings.Contains(out, "SKIP") {
		t.Skip("this test binary links cgo, which cannot change every thread's capabilities; the engine's release is built with CGO_ENABLED=0, and so must this test be")
	}
	for _, want := range []string{"PASS engine", "PASS program"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the report", want)
		}
	}
}

// runUnderPackagedUnit runs this test binary's test run at stage, under the unit's account
// and capabilities, and returns what it printed.
func runUnderPackagedUnit(t *testing.T, run, stage string) string {
	t.Helper()
	raw, err := os.ReadFile(packageUnitPath)
	if err != nil {
		t.Fatal(err)
	}
	unit := string(raw)
	if user := unitSetting(unit, "User"); user == "" || user == "root" || user == "0" {
		t.Fatalf("User=%q: this test models an engine that is not root", user)
	}
	if nnp := unitSetting(unit, "NoNewPrivileges"); nnp != "true" {
		t.Fatalf("NoNewPrivileges=%q, want true", nnp)
	}
	bounding, err := unitCapabilities(unit, "CapabilityBoundingSet")
	if err != nil {
		t.Fatal(err)
	}
	ambient, err := unitCapabilities(unit, "AmbientCapabilities")
	if err != nil {
		t.Fatal(err)
	}
	var caps []uintptr
	for _, name := range ambient {
		number, ok := unitCapabilityNumbers[name]
		switch {
		case !ok:
			t.Fatalf("AmbientCapabilities= names %s: the engine needs CAP_NET_BIND_SERVICE alone", name)
		case !slices.Contains(bounding, name):
			// systemd gives no ambient capability the bounding set leaves out.
			t.Fatalf("AmbientCapabilities= names %s, which CapabilityBoundingSet= %v leaves out", name, bounding)
		}
		caps = append(caps, number)
	}
	for _, name := range bounding {
		if _, ok := unitCapabilityNumbers[name]; !ok {
			t.Errorf("CapabilityBoundingSet= holds %s: the engine needs CAP_NET_BIND_SERVICE alone", name)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run="+run)
	cmd.Env = append(os.Environ(), unitLowPortStage+"="+stage)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		// The engine's account, not root, inside the namespace: an exec keeps only the ambient set.
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 1000, HostID: os.Getuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 1000, HostID: os.Getgid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
		AmbientCaps:                caps,
	}
	out, err := cmd.CombinedOutput()
	t.Logf("the engine under the unit's capabilities %v:\n%s", ambient, out)
	if err != nil {
		t.Fatalf("the engine under the unit: %v", err)
	}
	return string(out)
}

// unitLowPortEngine is the engine's side, under the unit's capabilities.
func unitLowPortEngine() int {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil { // NoNewPrivileges=true
		fmt.Println("FAIL no_new_privs:", err)
		return 1
	}
	if err := keepCapabilitiesToSelf(); errors.Is(err, errCapabilitiesNeedStaticBuild) {
		fmt.Println("SKIP", err)
		return 0
	} else if err != nil {
		fmt.Println("FAIL keepCapabilitiesToSelf:", err)
		return 1
	}
	if err := probeListenPort(defaultHTTPListen, 443); err != nil {
		fmt.Println("FAIL the engine cannot listen on 443 after keepCapabilitiesToSelf:", err)
		return 1
	}
	program := exec.Command(os.Args[0], "-test.run=^TestPackagedUnitKeepsTheCapabilityToTheEngine$")
	program.Env = append(os.Environ(), unitLowPortStage+"=program")
	out, err := program.CombinedOutput()
	fmt.Print(string(out))
	if err != nil {
		fmt.Println("FAIL a program the engine starts:", err)
		return 1
	}
	fmt.Println("PASS engine: listens on 443 after keeping its capabilities to itself")
	return 0
}

// unitLowPortProgram is a program the engine starts: a person's shell, a tool, git.
func unitLowPortProgram() int {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		fmt.Println("FAIL", err)
		return 1
	}
	failed := false
	for _, line := range strings.Split(string(status), "\n") {
		name, value, _ := strings.Cut(line, ":")
		switch name {
		case "CapInh", "CapPrm", "CapEff", "CapAmb":
			if value = strings.TrimSpace(value); value != "0000000000000000" {
				fmt.Printf("FAIL a program the engine starts holds %s %s\n", name, value)
				failed = true
			}
		}
	}
	if err := probeListenPort(defaultHTTPListen, 443); !errors.Is(err, syscall.EACCES) {
		fmt.Println("FAIL a program the engine starts listens on 443:", err)
		failed = true
	}
	if failed {
		return 1
	}
	fmt.Println("PASS program: no capability, and 443 is refused")
	return 0
}

// unitSetting is a key's last value in the unit's own lines.
func unitSetting(unit, key string) string {
	value := ""
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			value = v
		}
	}
	return value
}

// unitCapabilities reads a capability list as systemd does: lines add to it, an empty one
// empties it. An inverted list (~) is refused: the unit names what it gives.
func unitCapabilities(unit, key string) ([]string, error) {
	var names []string
	for _, line := range strings.Split(unit, "\n") {
		value, ok := strings.CutPrefix(line, key+"=")
		if !ok {
			continue
		}
		if strings.HasPrefix(value, "~") {
			return nil, fmt.Errorf("%s=%s: this test reads the capabilities a unit names, not the ones it takes away", key, value)
		}
		if value == "" {
			names = nil
		}
		for _, name := range strings.Fields(value) {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names, nil
}
