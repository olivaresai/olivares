// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func doctorFixture(t *testing.T) (*doctorOptions, doctorDeps) {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "olivares")
	config := filepath.Join(root, "olivares.env")
	unit := filepath.Join(root, "olivares.service")
	if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("OLIVARES_TOKEN=never-print-this\nOLIVARES_EXTRA_ARGS=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unitBody := "[Service]\nExecStart=" + binary + " serve --data-dir=" + data +
		" --listen=127.0.0.1:8443\nEnvironmentFile=-" + config + "\n"
	if err := os.WriteFile(unit, []byte(unitBody), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schema": "olivares.ai/local-install/v2", "mode": "user", "init": "systemd",
		"data_dir": data, "config": config,
		"files": []map[string]string{
			{"path": binary, "mode": "0755"},
			{"path": config, "mode": "0600"},
			{"path": unit, "mode": "0644"},
		},
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "install-manifest.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}

	o := &doctorOptions{
		mode: "user", init: "systemd", dataDir: data, config: config, unit: unit,
		binary: binary, server: "https://127.0.0.1:8443", timeout: time.Second,
	}
	deps := defaultDoctorDeps()
	// No exec seam on the test host: the image answer is not what these tests measure.
	deps.containerImage = nil
	deps.automaticUpdates = nil       // nor how that host takes updates
	deps.userBusUnhideable = nil      // the user manager of the test host is not what these tests measure
	deps.processViewUnavailable = nil // nor its namespaces
	deps.truncateUnprotected = nil    // nor whether it keeps read-only paths from truncation
	deps.tempDirNoExec = nil          // nor how it mounts its temporary directory (noexec on some build hosts)
	deps.reposDir = ""                // nor are its repository files
	deps.confinement = func() confine.State { return confine.State{Mode: confine.ModeLandlock, ABI: 3} }
	deps.euid = os.Geteuid
	deps.lookupUID = func(string) (int, error) { return os.Geteuid(), nil }
	deps.homeDir = func() (string, error) { return root, nil }
	deps.getenv = func(string) string { return "" }
	deps.goos = "linux"
	deps.run = func(context.Context, string, ...string) (int, error) { return 0, nil }
	// The test host's service manager is not what these tests measure: to them the olivares
	// unit is not loaded, and nothing else runs.
	deps.runOutput = func(_ context.Context, name string, args ...string) (int, []byte, error) {
		if name == "systemctl" && strings.Contains(" "+strings.Join(args, " ")+" ", " show olivares ") {
			return 0, []byte("LoadState=not-found\nSystemCallFilter=\nSystemCallErrorNumber=0\n"), nil
		}
		return -1, nil, errors.New("the doctor fixture runs no " + name)
	}
	deps.httpGet = func(_ context.Context, rawURL, _ string, _ time.Duration) (int, []byte, error) {
		if strings.HasSuffix(rawURL, "/status") {
			return 200, []byte(`{"status":"operational","components":[{"name":"store","status":"operational"}]}`), nil
		}
		return 200, []byte("ok"), nil
	}
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	return o, deps
}

func TestDoctorHealthyAndNeverEmitsConfigValues(t *testing.T) {
	o, deps := doctorFixture(t)
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.OK || report.Overall != "healthy" {
		t.Fatalf("doctor = code %d overall %q checks=%+v", code, report.Overall, report.Checks)
	}
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("never-print-this")) {
		t.Fatal("doctor JSON disclosed a configuration value")
	}
	found := map[string]string{}
	for _, check := range report.Checks {
		found[check.Name] = check.Status
	}
	for _, name := range []string{"binary", "configuration", "service-unit", "install-manifest", "init-state", "livez", "readyz", "store"} {
		if found[name] != "pass" {
			t.Errorf("check %s = %q, want pass", name, found[name])
		}
	}

	cmd := &cobra.Command{}
	cmd.Flags().String("output", "json", "")
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := renderDoctor(cmd, report); err != nil {
		t.Fatal(err)
	}
	var decoded doctorReport
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("doctor JSON output is invalid: %v\n%s", err, out.String())
	}
	if decoded.Schema != doctorSchema || decoded.Overall != "healthy" {
		t.Fatalf("decoded report = %+v", decoded)
	}
}

func TestDoctorUnsafeDataModeIsMeasuredDefect(t *testing.T) {
	o, deps := doctorFixture(t)
	if err := os.Chmod(o.dataDir, 0o777); err != nil {
		t.Fatal(err)
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.Err || report.Overall != "unhealthy" {
		t.Fatalf("doctor mutant = code %d overall %q", code, report.Overall)
	}
	for _, check := range report.Checks {
		if check.Name == "data-directory" && check.Status == "fail" {
			return
		}
	}
	t.Fatal("unsafe data-directory mutant was not observed")
}

func TestDoctorRequiredRuntimeCheckUnmeasurableUsesRC2(t *testing.T) {
	o, deps := doctorFixture(t)
	deps.run = func(context.Context, string, ...string) (int, error) {
		return -1, errors.New("exec unavailable")
	}
	deps.httpGet = func(context.Context, string, string, time.Duration) (int, []byte, error) {
		return 0, nil, errors.New("probe unavailable")
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.Usage || report.Overall != "unmeasurable" {
		t.Fatalf("doctor = code %d overall %q, want 2/unmeasurable", code, report.Overall)
	}
	for _, check := range report.Checks {
		if check.Name == "init-state" && check.Status == "unknown" {
			return
		}
	}
	t.Fatal("unexecutable init check was not reported unknown")
}

func TestDoctorConfigUnknownKeyMutantIsRed(t *testing.T) {
	o, deps := doctorFixture(t)
	if err := os.WriteFile(o.config, []byte("OLIVARES_NOT_A_REAL_KEY=value-that-must-not-leak-7f3a\n"), fs.FileMode(0o600)); err != nil {
		t.Fatal(err)
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.Err || report.Overall != "unhealthy" {
		t.Fatalf("unknown-key mutant = code %d overall %q", code, report.Overall)
	}
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("value-that-must-not-leak-7f3a")) {
		t.Fatal("unknown-key refusal disclosed its value")
	}
}

func TestDoctorUnitDriftMutantIsRed(t *testing.T) {
	o, deps := doctorFixture(t)
	if err := os.WriteFile(o.unit, []byte("[Service]\nExecStart=/tmp/wrong serve\n"), fs.FileMode(0o644)); err != nil {
		t.Fatal(err)
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.Err || report.Overall != "unhealthy" {
		t.Fatalf("unit-drift mutant = code %d overall %q", code, report.Overall)
	}
	for _, check := range report.Checks {
		if check.Name == "service-unit" && check.Status == "fail" {
			return
		}
	}
	t.Fatal("service-unit drift mutant was not observed")
}

func TestDoctorRefusesPlaintextServer(t *testing.T) {
	o, deps := doctorFixture(t)
	o.server = "http://127.0.0.1:8443"
	_, _, err := runDoctor(context.Background(), o, deps)
	if err == nil || exitcode.From(err) != exitcode.Usage {
		t.Fatalf("plaintext server error = %v (code %d), want usage", err, exitcode.From(err))
	}
}

func TestDoctorSignedChannelReportsVersionDifference(t *testing.T) {
	o, deps := doctorFixture(t)
	o.checkUpdates = true
	deps.runOutput = func(context.Context, string, ...string) (int, []byte, error) {
		return 0, []byte(`{"status":"upgrade-available","current":"1.8.0","available":"1.9.0"}`), nil
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.OK {
		t.Fatalf("doctor = code %d overall %q", code, report.Overall)
	}
	for _, check := range report.Checks {
		if check.Name == "update-channel" {
			if check.Status != "pass" || check.Detail != "current=1.8.0 available=1.9.0 status=upgrade-available" {
				t.Fatalf("channel check = %+v", check)
			}
			return
		}
	}
	t.Fatal("update-channel check was omitted")
}

func TestDoctorMalformedChannelResultIsRed(t *testing.T) {
	o, deps := doctorFixture(t)
	o.checkUpdates = true
	deps.runOutput = func(context.Context, string, ...string) (int, []byte, error) {
		return 0, []byte(`{"status":"up-to-date","current":"1.8.0"}`), nil
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.Err || report.Overall != "unhealthy" {
		t.Fatalf("malformed channel mutant = code %d overall %q", code, report.Overall)
	}
}

func TestDoctorBadInvocationIsUsage(t *testing.T) {
	o, deps := doctorFixture(t)
	o.mode = "tenant"
	_, _, err := runDoctor(context.Background(), o, deps)
	if err == nil || exitcode.From(err) != exitcode.Usage {
		t.Fatalf("bad mode error = %v (code %d), want usage", err, exitcode.From(err))
	}
}

func doctorCheckByName(report doctorReport, name string) doctorCheck {
	for _, check := range report.Checks {
		if check.Name == name {
			return check
		}
	}
	return doctorCheck{}
}

func TestDoctorManifestClaimingAnotherDataDirIsDrift(t *testing.T) {
	o, deps := doctorFixture(t)
	manifest := filepath.Join(o.dataDir, "install-manifest.json")
	body, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	mutant := strings.Replace(string(body), `"data_dir":"`+o.dataDir+`"`, `"data_dir":"/srv/elsewhere"`, 1)
	if mutant == string(body) {
		t.Fatal("fixture lacks the data_dir anchor")
	}
	if err := os.WriteFile(manifest, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil || code != exitcode.Err {
		t.Fatalf("manifest data_dir drift = code %d err=%v", code, err)
	}
	if check := doctorCheckByName(report, "install-manifest"); check.Status != "fail" {
		t.Fatalf("install-manifest = %+v, want fail", check)
	}
}

func TestDoctorReportsRetainedAgentOpsOverrideWithoutReadingItsValues(t *testing.T) {
	o, deps := doctorFixture(t)
	path := o.unit + ".d/agentops.conf"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[Service]\nProtectHome=tmpfs\nEnvironment=SECRET=never-print-this-override\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := deps.readFile
	deps.readFile = func(name string) ([]byte, error) {
		if name == path {
			t.Fatal("doctor must not read unrecorded override values")
		}
		return read(name)
	}
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil || code != exitcode.OK {
		t.Fatalf("doctor with a custom override: code=%d err=%v", code, err)
	}
	c := doctorCheckByName(report, "service-overrides")
	if c.Status != "warn" || c.Required || !strings.Contains(c.Detail, path) || !strings.Contains(c.Detail, "overrides the base service unit") {
		t.Fatalf("retained drop-in diagnostic = %+v", c)
	}
	body, err := json.Marshal(report)
	if err != nil || bytes.Contains(body, []byte("never-print-this-override")) {
		t.Fatal("doctor disclosed an override value")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if c := doctorServiceOverridesCheck(deps, *o); c.Status != "not_applicable" {
		t.Fatalf("absent override: %+v", c)
	}
}

func TestDoctorAgentOpsLayoutIsNotApplicableWithoutRecordedFiles(t *testing.T) {
	o, deps := doctorFixture(t)
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil || code != exitcode.OK {
		t.Fatalf("doctor = code %d err=%v", code, err)
	}
	check := doctorCheckByName(report, "agentops-layout")
	if check.Status != "not_applicable" || check.Required {
		t.Fatalf("agentops-layout without AgentOps files = %+v", check)
	}
}

// doctorAgentOpsFixture records a managed drop-in, runtime env and external
// workspace in the fixture manifest and lays the files down coherently.
func doctorAgentOpsFixture(t *testing.T) (*doctorOptions, doctorDeps, string, string) {
	t.Helper()
	o, deps := doctorFixture(t)
	root := filepath.Dir(o.dataDir)
	dropin := filepath.Join(root, "olivares.service.d", "agentops.conf")
	runtimeEnv := filepath.Join(root, "agentops.env")
	workspace := filepath.Join(root, "workspaces")
	if err := os.MkdirAll(filepath.Dir(dropin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(workspace, 0o750); err != nil {
		t.Fatal(err)
	}
	dropinBody := "[Service]\nEnvironment=HOME=" + o.dataDir + "/claude-home\n" +
		"ExecStartPre=/usr/bin/install -d -m 0700 " + o.dataDir + "/run\nReadWritePaths=" + workspace + "\n"
	if err := os.WriteFile(dropin, []byte(dropinBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimeEnv, []byte("OLIVARES_SESSION_RUNTIME_TOKEN_FILE=never-print-this\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(o.dataDir, "install-manifest.json")
	value := map[string]any{
		"schema": "olivares.ai/local-install/v2", "mode": "user", "init": "systemd", "layout": "custom",
		"data_dir": o.dataDir, "config": o.config, "workspace_dir": workspace,
		"files": []map[string]any{
			{"path": o.binary, "role": "binary", "mode": "0755", "managed": true},
			{"path": o.config, "role": "config", "mode": "0600", "managed": true},
			{"path": o.unit, "role": "unit", "mode": "0644", "managed": true},
			{"path": dropin, "role": "dropin", "mode": "0644", "managed": true},
			{"path": runtimeEnv, "role": "runtime-env", "mode": "0600", "managed": true},
		},
	}
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return o, deps, dropin, workspace
}

func TestDoctorAgentOpsLayoutPassesAndNeverReadsRuntimeEnvValues(t *testing.T) {
	o, deps, _, workspace := doctorAgentOpsFixture(t)
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil || code != exitcode.OK {
		t.Fatalf("doctor = code %d err=%v checks=%+v", code, err, report.Checks)
	}
	check := doctorCheckByName(report, "agentops-layout")
	if check.Status != "pass" || !check.Required || !strings.Contains(check.Detail, workspace) {
		t.Fatalf("agentops-layout = %+v", check)
	}
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("never-print-this")) {
		t.Fatal("doctor disclosed a runtime env value")
	}
}

func TestDoctorAgentOpsDropinDriftAndAbsentWorkspaceAreMeasuredDefects(t *testing.T) {
	o, deps, dropin, _ := doctorAgentOpsFixture(t)
	if err := os.WriteFile(dropin, []byte("[Service]\nEnvironment=HOME=/var/lib/olivares/claude-home\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, code, _ := runDoctor(context.Background(), o, deps)
	if check := doctorCheckByName(report, "agentops-layout"); code != exitcode.Err || check.Status != "fail" || !strings.Contains(check.Detail, "does not reference") {
		t.Fatalf("drop-in drift = code %d check %+v", code, check)
	}

	o, deps, _, workspace := doctorAgentOpsFixture(t)
	if err := os.Remove(workspace); err != nil {
		t.Fatal(err)
	}
	report, code, _ = runDoctor(context.Background(), o, deps)
	if check := doctorCheckByName(report, "agentops-layout"); code != exitcode.Err || check.Status != "fail" || !strings.Contains(check.Detail, "absent") {
		t.Fatalf("absent workspace = code %d check %+v", code, check)
	}
}

// A container runs on its host's kernel, so "use a Linux engine host" is advice nobody in Docker
// Desktop can follow: the kernel is the Linux VM's, which Docker owns. Doctor says whose kernel decides
// and what keeps working; on a plain host the advice is unchanged.
func TestDoctorSessionConfinementInContainerNamesTheHostKernel(t *testing.T) {
	none := func() confine.State { return confine.State{Mode: confine.ModeNone, Reason: "no Landlock"} }
	for _, tc := range []struct {
		name        string
		inContainer bool
		want, deny  string
	}{
		{"container", true, "Docker Desktop", "use a Linux engine host"},
		{"host", false, "use a Linux engine host", "Docker Desktop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "containerenv")
			if tc.inContainer {
				if err := os.WriteFile(marker, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			saved := containerMarkers
			containerMarkers = []string{marker}
			t.Cleanup(func() { containerMarkers = saved })
			t.Setenv("KUBERNETES_SERVICE_HOST", "")
			o, deps := doctorFixture(t)
			deps.goos, deps.confinement = "linux", none
			report, _, err := runDoctor(t.Context(), o, deps)
			if err != nil {
				t.Fatal(err)
			}
			check := doctorCheckByName(report, "session-confinement")
			if check.Status != "fail" || !strings.Contains(check.Remediation, tc.want) || strings.Contains(check.Remediation, tc.deny) {
				t.Fatalf("session-confinement remediation = %q, want it to contain %q and not %q", check.Remediation, tc.want, tc.deny)
			}
		})
	}
}

// Landlock is a Linux kernel feature. Without it a Linux host still fails doctor;
// on another OS its absence is a named limit (warn) and leaves the verdict alone.
func TestDoctorSessionConfinementWithoutLandlockFailsOnlyOnLinux(t *testing.T) {
	landlock := func() confine.State { return confine.State{Mode: confine.ModeLandlock, ABI: 3} }
	none := func() confine.State { return confine.State{Mode: confine.ModeNone, Reason: "no Landlock"} }
	for _, tc := range []struct{ goos, init, status string }{
		{"linux", "systemd", "fail"},
		{"darwin", "launchd", "warn"},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			run := func(probe func() confine.State) (doctorReport, int) {
				o, deps := doctorFixture(t)
				if tc.init == "launchd" {
					doctorLaunchdFixture(t, o)
				}
				deps.goos, deps.confinement = tc.goos, probe
				report, code, err := runDoctor(t.Context(), o, deps)
				if err != nil {
					t.Fatal(err)
				}
				return report, code
			}
			base, baseCode := run(landlock)
			for _, c := range base.Checks {
				if c.Status == "fail" {
					t.Fatalf("fixture already fails with Landlock on %s: %+v", tc.goos, c)
				}
			}
			report, code := run(none)
			check := doctorCheckByName(report, "session-confinement")
			if check.Status != tc.status || !strings.Contains(check.Detail, "cannot start here") ||
				!strings.Contains(check.Remediation, "Landlock") {
				t.Fatalf("session-confinement on %s = %+v, want %s naming the limit", tc.goos, check, tc.status)
			}
			if tc.status == "fail" {
				if code != exitcode.Err || report.Overall != "unhealthy" {
					t.Fatalf("linux without Landlock: overall %q code %d, want unhealthy %d", report.Overall, code, exitcode.Err)
				}
				return
			}
			if !strings.Contains(check.Detail, "not confined by Landlock on "+tc.goos) {
				t.Fatalf("detail does not name the OS limit: %q", check.Detail)
			}
			if code != baseCode || report.Overall != base.Overall {
				t.Fatalf("%s without Landlock: overall %q code %d, want %q %d as with Landlock",
					tc.goos, report.Overall, code, base.Overall, baseCode)
			}
		})
	}
	t.Run("noexec tool-tmp", func(t *testing.T) {
		got := doctorSessionConfinement(doctorDeps{
			confinement:   landlock,
			goos:          "linux",
			tempDirNoExec: func(string) (bool, error) { return true, nil },
		}, t.TempDir())
		if got.Status != "warn" || !strings.Contains(got.Detail, "noexec") || !strings.Contains(got.Detail, "Antigravity") {
			t.Fatalf("session-confinement with noexec tool-tmp = %+v, want warn naming noexec and Antigravity", got)
		}
	})
}

// doctorLaunchdFixture turns doctorFixture's install into the launchd layout the
// installer writes on macOS: a plist that runs the data directory's wrapper.
func doctorLaunchdFixture(t *testing.T, o *doctorOptions) {
	t.Helper()
	wrapper := filepath.Join(o.dataDir, "launchd-run.sh")
	script := "#!/bin/sh\nexec " + o.binary + " serve --data-dir=" + o.dataDir + " --listen=127.0.0.1:8443 --config=" + o.config + "\n"
	plist := "<?xml version=\"1.0\"?>\n<plist version=\"1.0\">\n<dict>\n  <key>ProgramArguments</key>\n  <array>\n    <string>" +
		wrapper + "</string>\n  </array>\n</dict>\n</plist>\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.unit, []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schema": "olivares.ai/local-install/v2", "mode": o.mode, "init": "launchd",
		"data_dir": o.dataDir, "config": o.config,
		"files": []map[string]string{
			{"path": o.binary, "mode": "0755"},
			{"path": o.config, "mode": "0600"},
			{"path": o.unit, "mode": "0644"},
			{"path": wrapper, "mode": "0755"},
		},
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.dataDir, "install-manifest.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	o.init = "launchd"
}

func TestDoctorAuditEditionRefusalIsNotIntegrityFailure(t *testing.T) {
	for _, tc := range []struct {
		rc       int
		status   string
		required bool
	}{
		{exitcode.OK, "pass", true}, {exitcode.Edition, "not_applicable", false}, {exitcode.Err, "fail", true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			o, deps := doctorFixture(t)
			o.auditTenant = "22222222-2222-7222-8222-222222222222"
			deps.run = func(context.Context, string, ...string) (int, error) { return tc.rc, nil }
			c := doctorAuditCheck(t.Context(), deps, *o)
			if c.Status != tc.status || c.Required != tc.required {
				t.Fatalf("audit check = %+v, want %s required=%v", c, tc.status, tc.required)
			}
		})
	}
}

// TestEveryDoctorFailOrUnknownNamesARemediation reads every file of this package that
// builds a doctorCheck: each "fail" or "unknown" status is set together with a
// remediation, in the same composite literal or in the same statement list (an
// assignment anywhere in it, a switch that sets it included), so no failing or
// unmeasured check leaves the operator without a next step.
func TestEveryDoctorFailOrUnknownNamesARemediation(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	failing := func(e ast.Expr) bool {
		b, ok := e.(*ast.BasicLit)
		if !ok || b.Kind != token.STRING {
			return false
		}
		s, _ := strconv.Unquote(b.Value)
		return s == "fail" || s == "unknown"
	}
	setsRemediation := func(n ast.Node) (found bool) {
		ast.Inspect(n, func(m ast.Node) bool {
			if as, ok := m.(*ast.AssignStmt); ok {
				for _, l := range as.Lhs {
					if se, ok := l.(*ast.SelectorExpr); ok && se.Sel.Name == "Remediation" {
						found = true
					}
				}
			}
			return !found
		})
		return found
	}
	fset := token.NewFileSet()
	checked := 0
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(path, "_test.go") || !bytes.Contains(src, []byte("doctorCheck")) {
			continue
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var list []ast.Stmt
			switch x := n.(type) {
			case *ast.CompositeLit:
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "doctorCheck" {
					status, remedy := false, false
					for _, el := range x.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok {
							key, _ := kv.Key.(*ast.Ident)
							status = status || (key != nil && key.Name == "Status" && failing(kv.Value))
							remedy = remedy || (key != nil && key.Name == "Remediation")
						}
					}
					if status {
						checked++
						if !remedy {
							t.Errorf("%s: a fail or unknown doctorCheck without a Remediation", fset.Position(x.Pos()))
						}
					}
				}
				return true
			case *ast.BlockStmt:
				list = x.List
			case *ast.CaseClause:
				list = x.Body
			case *ast.CommClause:
				list = x.Body
			default:
				return true
			}
			for _, s := range list {
				as, ok := s.(*ast.AssignStmt)
				if !ok {
					continue
				}
				for i, l := range as.Lhs {
					if se, ok := l.(*ast.SelectorExpr); ok && se.Sel.Name == "Status" && i < len(as.Rhs) && failing(as.Rhs[i]) {
						checked++
						remedied := false
						for _, other := range list {
							remedied = remedied || setsRemediation(other)
						}
						if !remedied {
							t.Errorf("%s: a fail or unknown status set without a Remediation", fset.Position(as.Pos()))
						}
					}
				}
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("found no fail or unknown doctor status: the scan is reading the wrong files")
	}
}

// A host that cannot give a confined child a private view of processes warns: one person
// still runs sessions there, and with more than one they are refused (B1 step 3).
func TestDoctorSessionConfinementNamesAMissingPrivateViewOfProcesses(t *testing.T) {
	o, deps := doctorFixture(t)
	deps.processViewUnavailable = func() error {
		return fmt.Errorf("%w: user namespaces refused", confine.ErrProcessViewUnavailable)
	}
	report, _, err := runDoctor(t.Context(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	check := doctorCheckByName(report, "session-confinement")
	if check.Status != "warn" || !strings.Contains(check.Detail, "private view of processes") ||
		!strings.Contains(check.Detail, "from two people on") || !strings.Contains(check.Remediation, "PID namespaces") {
		t.Fatalf("session-confinement without a private view of processes = %+v, want a warning naming it", check)
	}
	// A server with a single person keeps the host's view of processes either way: doctor says so.
	if !strings.Contains(check.Detail, "with a single person on this server") {
		t.Fatalf("session-confinement without a private view of processes = %+v, want it to say what a single person's server does", check)
	}
	// With the view, as the engine itself recorded it: this command's own attempt does not
	// answer for the engine.
	deps.processViewUnavailable = func() error { return nil }
	writeEngineProcessViewCheck(t, o.dataDir, `{"checked_at":"2026-11-13T09:00:00Z","available":true,"deployment":"systemd unit"}`)
	if report, _, err = runDoctor(t.Context(), o, deps); err != nil {
		t.Fatal(err)
	}
	if check := doctorCheckByName(report, "session-confinement"); check.Status != "pass" ||
		!strings.Contains(check.Detail, "with a single person on this server") || !strings.Contains(check.Detail, "from two people on") {
		t.Fatalf("session-confinement with a private view of processes = %+v, want pass, saying when it applies", check)
	}
}

// doctor checks what a session's launch needs: on Landlock ABI 1 and 2 its read-only paths (every
// session with skills has them) are kept from truncation only by a read-only bind in its own mount
// namespace. Where the host gives none, no such session starts, and doctor fails naming the step
// instead of reporting confinement as ok.
func TestDoctorSessionConfinementFailsWhereNothingKeepsReadOnlyPathsFromTruncation(t *testing.T) {
	o, deps := doctorFixture(t)
	deps.confinement = func() confine.State { return confine.State{Mode: confine.ModeLandlock, ABI: 2} }
	deps.truncateUnprotected = func() error {
		return &confine.HostLimitError{Msg: "this host's Landlock (ABI 2) cannot keep a session's read-only paths (its skills, a read-only folder) from truncation"}
	}
	report, _, err := runDoctor(t.Context(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	check := doctorCheckByName(report, "session-confinement")
	if check.Status != "fail" || !strings.Contains(check.Detail, "from truncation") ||
		!strings.Contains(check.Remediation, "Landlock ABI 3") || !strings.Contains(check.Remediation, "mount namespaces") {
		t.Fatalf("session-confinement where nothing keeps read-only paths from truncation = %+v, want a failure naming the step", check)
	}
	// Where the session's own mount namespace binds them read-only, ABI 2 runs every session.
	deps.truncateUnprotected = func() error { return nil }
	if report, _, err = runDoctor(t.Context(), o, deps); err != nil {
		t.Fatal(err)
	}
	if check := doctorCheckByName(report, "session-confinement"); check.Status == "fail" || !strings.Contains(check.Detail, "bound read-only") {
		t.Fatalf("session-confinement on ABI 2 with read-only binds = %+v, want no failure, saying how the paths are kept", check)
	}
}

// writeEngineProcessViewCheck leaves in the data directory the record an engine writes of its
// own check of the private view of processes.
func writeEngineProcessViewCheck(t *testing.T, dataDir, record string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dataDir, "process-view.json"), []byte(record), 0o640); err != nil {
		t.Fatal(err)
	}
}

// TestDoctorReportsTheEnginesOwnCheckOfThePrivateView: `olivares doctor` runs from a shell,
// outside the unit, the container profile or the policy that confines the engine, so what it
// can build itself does not say what the engine can. It reports the check the engine recorded
// in its own context, with the engine's remedy; without a record it does not say that
// sessions get the view.
func TestDoctorReportsTheEnginesOwnCheckOfThePrivateView(t *testing.T) {
	o, deps := doctorFixture(t)
	deps.processViewUnavailable = func() error { return nil } // this shell can build the view
	report, _, err := runDoctor(t.Context(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if check := doctorCheckByName(report, "session-confinement"); strings.Contains(check.Detail, "sees only its own processes") ||
		!strings.Contains(check.Detail, "the engine has recorded no check") {
		t.Errorf("session-confinement without a record of the engine = %+v, want it to say the engine's answer is not known, not that sessions get the view", check)
	}
	writeEngineProcessViewCheck(t, o.dataDir, `{"checked_at":"2026-11-13T09:00:00Z","available":false,"deployment":"systemd unit",`+
		`"refusal":"fork/exec /usr/bin/olivares: operation not permitted","remedy":"set RestrictNamespaces=user net mnt pid ipc in the engine's systemd unit"}`)
	if report, _, err = runDoctor(t.Context(), o, deps); err != nil {
		t.Fatal(err)
	}
	check := doctorCheckByName(report, "session-confinement")
	if check.Status != "warn" || strings.Contains(check.Detail, "sees only its own processes") ||
		!strings.Contains(check.Detail, "the engine checked it in its own context (systemd unit") || !strings.Contains(check.Detail, "are refused") ||
		!strings.Contains(check.Detail, "operation not permitted") {
		t.Errorf("session-confinement where the engine cannot give the view and this shell can = %+v, want the engine's refusal reported", check)
	}
	if !strings.Contains(check.Remediation, "RestrictNamespaces=user net mnt pid ipc") {
		t.Errorf("remediation %q, want the engine's own: the setting of its deployment", check.Remediation)
	}
}

// The engine asks, when it starts, whether its host gives a session read-only mounts. Doctor reports
// the answer: refused, sessions start and doctor warns with the setting that allows the mounts; not
// answered, no session starts and doctor fails; given, it says nothing.
func TestDoctorReportsTheEnginesOwnCheckOfTheReadOnlyMounts(t *testing.T) {
	o, deps := doctorFixture(t)
	deps.processViewUnavailable = func() error { return nil }
	record := `{"checked_at":"2026-12-22T09:00:00Z","available":true,"deployment":"container","session_mounts":`
	for _, c := range []struct{ mounts, status, detail, remedy string }{
		{`{"state":"refused","cause":"make the mount namespace private: permission denied","remedy":"load the profile"}`, "warn", "refuses the read-only mounts of a session (make the mount namespace private: permission denied): with one person on the server sessions start, and Landlock alone keeps them from what they may not write; from two people on they are refused", "load the profile"},
		{`{"state":"unanswered","cause":"fork/exec: no space left on device","remedy":"raise the limit"}`, "fail", "no session starts until a launch can", "raise the limit"},
		{`{"state":"given"}`, "pass", "", ""},
	} {
		writeEngineProcessViewCheck(t, o.dataDir, record+c.mounts+`}`)
		report, _, err := runDoctor(t.Context(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		check := doctorCheckByName(report, "session-confinement")
		if check.Status != c.status || !strings.Contains(check.Detail, c.detail) || !strings.Contains(check.Remediation, c.remedy) {
			t.Errorf("session-confinement with session_mounts %s = %+v, want %s, %q and %q", c.mounts, check, c.status, c.detail, c.remedy)
		}
		if c.status == "pass" && strings.Contains(check.Detail, "read-only mounts") {
			t.Errorf("a host that gives the mounts = %q, want nothing said of them", check.Detail)
		}
	}
}

// TestDoctorWarnsWhenTheEnginesContainerLeavesDockersMaskedPathsReadable: a container gives a
// session its own view of processes only with systempaths=unconfined, and then only the image's
// session AppArmor profile refuses the paths Docker used to mask. When the engine recorded that
// it runs without that profile, doctor warns with what a session reads and names the profile.
func TestDoctorWarnsWhenTheEnginesContainerLeavesDockersMaskedPathsReadable(t *testing.T) {
	o, deps := doctorFixture(t)
	deps.processViewUnavailable = func() error { return nil }
	writeEngineProcessViewCheck(t, o.dataDir, `{"checked_at":"2026-11-14T09:00:00Z","available":true,"deployment":"container",`+
		`"exposure":"this container runs without the image's session AppArmor profile (label: unconfined): a session reads /proc/interrupts"}`)
	report, _, err := runDoctor(t.Context(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	check := doctorCheckByName(report, "session-confinement")
	if check.Status != "warn" || !strings.Contains(check.Detail, "/proc/interrupts") || !strings.Contains(check.Remediation, "apparmor=olivares-sessions") {
		t.Fatalf("session-confinement in a container without the session profile = %+v, want a warning with what a session reads and the profile to select", check)
	}
	// The same container under the profile: the view, and nothing more to say.
	writeEngineProcessViewCheck(t, o.dataDir, `{"checked_at":"2026-11-14T09:00:00Z","available":true,"deployment":"container"}`)
	if report, _, err = runDoctor(t.Context(), o, deps); err != nil {
		t.Fatal(err)
	}
	if check := doctorCheckByName(report, "session-confinement"); check.Status != "pass" {
		t.Fatalf("session-confinement in a container under the session profile = %+v, want pass", check)
	}
}
