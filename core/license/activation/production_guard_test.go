// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A test never reaches the production license service: the client refuses it before any
// connection, whether the address is the default or named, and says how a test sets its own.
func TestATestNeverReachesTheProductionLicenseService(t *testing.T) {
	t.Setenv(EnvBaseURL, "")
	base, err := BaseURL(os.Getenv)
	if err != nil || base != DefaultBaseURL {
		t.Fatalf("the default address is %q (%v)", base, err)
	}
	for _, b := range []string{base, "https://LICENSES.olivares.ai/", "https://licenses.olivares.ai:443", "https://licenses.olivares.ai."} {
		_, err := NewClient(b, "test").Refresh(context.Background(), RefreshRequest{RefreshToken: "ort_x", InstanceID: "inst_x", Fingerprint: "fp"})
		if !errors.Is(err, ErrProductionInTest) || Sent(err) {
			t.Fatalf("%s: %v (sent %v), want ErrProductionInTest before any connection", b, err, Sent(err))
		}
		if !strings.Contains(err.Error(), "t.Setenv(\""+EnvBaseURL+"\"") {
			t.Fatalf("the refusal does not say how a test sets its address: %v", err)
		}
	}
	if ProductionRefused("http://127.0.0.1:8080") || ProductionRefused("https://sandbox.example") {
		t.Fatal("the guard refuses a service that is not production")
	}
}

// Outside a test binary the guard is off: a program built as the olivares binary is built (no
// test flags registered) reports the production default as not refused. It asks nothing.
func TestTheGuardIsOffOutsideATestBinary(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool to build the probe")
	}
	exe := filepath.Join(t.TempDir(), "guardprobe")
	build := exec.Command(gobin, "build", "-o", exe, "./testdata/guardprobe")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the probe: %v\n%s", err, out)
	}
	out, err := exec.Command(exe).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "false" {
		t.Fatalf("outside a test binary the guard says %q (%v), want false", out, err)
	}
}
