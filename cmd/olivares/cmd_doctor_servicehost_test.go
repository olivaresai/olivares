// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// doctorPackageHostFixture is a Debian/RPM package host as an account other than root
// sees it: the packaged unit at /usr/lib/systemd/system is readable, the service is
// active, and /var/lib/olivares (0750 olivares:olivares) and the env file (0640
// root:olivares) are not. The account has no installation of its own and no sign-in.
func doctorPackageHostFixture(t *testing.T) (*doctorOptions, doctorDeps) {
	t.Helper()
	o, deps := doctorFixture(t)
	root := filepath.Dir(o.dataDir)
	unit := filepath.Join(root, "package.service")
	body := "[Service]\nEnvironmentFile=-/etc/olivares/olivares.env\nExecStart=" + o.binary +
		" serve --data-dir=/var/lib/olivares --listen=:8443 --grpc-listen=:8444\n"
	if err := os.WriteFile(unit, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	denied := func(op, path string) error { return &fs.PathError{Op: op, Path: path, Err: fs.ErrPermission} }
	dataDir, config := o.dataDir, o.config // the options are cleared below; the host keeps them
	deps.stat = func(path string) (fs.FileInfo, error) {
		switch {
		case path == "/var/lib/olivares":
			return os.Stat(dataDir)
		case strings.HasPrefix(path, "/var/lib/olivares/"):
			return nil, denied("stat", path)
		case path == doctorSystemdPackageUnit:
			return os.Stat(unit)
		case path == "/etc/olivares/olivares.env":
			return os.Stat(config)
		case path == doctorSystemdAdminUnit:
			return nil, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
		}
		return os.Stat(path)
	}
	deps.readFile = func(path string) ([]byte, error) {
		switch {
		case strings.HasPrefix(path, "/var/lib/olivares/"), path == "/etc/olivares/olivares.env":
			return nil, denied("open", path)
		case path == doctorSystemdPackageUnit:
			return os.ReadFile(unit)
		}
		return os.ReadFile(path)
	}
	deps.euid = func() int { return 1000 }
	stubPackageHostPaths(t, filepath.Join(root, "absent.env"), filepath.Join(root, "absent-var-lib"), nil)
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "missing-config.yaml"))
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_TOKEN", "")
	o.mode, o.dataDir, o.config, o.unit = "auto", "", "", ""
	return o, deps
}

// Measured on Community 1.0.0 (Debian 13 package, healthy server):
// `olivares doctor` without sudo entered «MODE user», failed the per-user data
// directory nobody had made and said «OVERALL unhealthy», exit 1. It now measures the
// system service, runs what this account can (binary, unit, service state), and names
// `sudo olivares doctor` for the checks that read root's files: not measured (exit 2),
// never a healthy server called unhealthy.
func TestDoctorWithoutSudoOnAPackageHostMeasuresTheSystemService(t *testing.T) {
	healthy := func(t *testing.T, o *doctorOptions, deps doctorDeps, wantNext string) doctorReport {
		t.Helper()
		report, code, err := runDoctor(context.Background(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		if report.Mode != "system" {
			t.Fatalf("mode = %q, want system (the host's only installation)", report.Mode)
		}
		if code != exitcode.Usage || report.Overall != "unmeasurable" {
			t.Fatalf("doctor = code %d overall %q, want %d unmeasurable; checks=%+v", code, report.Overall, exitcode.Usage, report.Checks)
		}
		for _, c := range report.Checks {
			if c.Status == "fail" {
				t.Errorf("check %s failed on a healthy server: %+v", c.Name, c)
			}
		}
		rest := doctorCheckByName(report, "root-checks")
		if rest.Status != "unknown" || !rest.Required || !strings.Contains(rest.Detail, "/var/lib/olivares") {
			t.Errorf("root-checks = %+v, want a required unmeasured check naming the data directory", rest)
		}
		if next := doctorNextCommand(report); next != wantNext {
			t.Errorf("next command = %q, want %q", next, wantNext)
		}
		return report
	}
	measured := func(t *testing.T, report doctorReport) {
		t.Helper()
		for _, name := range []string{"binary", "service-unit", "init-state"} {
			if c := doctorCheckByName(report, name); c.Status != "pass" {
				t.Errorf("%s = %+v, want pass: this account can read it", name, c)
			}
		}
	}

	t.Run("auto", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		measured(t, healthy(t, o, deps, "sudo olivares doctor"))
	})
	// The same run when the person names the system service: not a false exit 1 either.
	t.Run("--mode system", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		o.mode = "system"
		measured(t, healthy(t, o, deps, "sudo olivares doctor"))
	})
	// A data directory the person named is the one root's run must measure too.
	t.Run("--mode system --data-dir", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		o.mode, o.dataDir = "system", "/var/lib/olivares"
		measured(t, healthy(t, o, deps, "sudo olivares doctor --data-dir /var/lib/olivares"))
	})
	// With no service manager detected the unit is unmeasured as in root's run, and root's
	// run is still the next command.
	t.Run("no init adapter", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		o.init = "unknown"
		report := healthy(t, o, deps, "sudo olivares doctor")
		for _, name := range []string{"service-unit", "init-state"} {
			if c := doctorCheckByName(report, name); c.Status != "unknown" || !c.Required {
				t.Errorf("%s = %+v, want a required unmeasured check", name, c)
			}
		}
	})
	// A stopped service is unhealthy whoever runs doctor (exit 1).
	t.Run("a stopped service", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		deps.run = func(_ context.Context, name string, args ...string) (int, error) {
			if name == "systemctl" && strings.Join(args, " ") == "is-active olivares" {
				return 3, nil
			}
			return 0, nil
		}
		report, code, err := runDoctor(context.Background(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		if code != exitcode.Err || report.Overall != "unhealthy" {
			t.Fatalf("doctor = code %d overall %q, want %d unhealthy; checks=%+v", code, report.Overall, exitcode.Err, report.Checks)
		}
		if c := doctorCheckByName(report, "init-state"); c.Status != "fail" {
			t.Errorf("init-state = %+v, want fail", c)
		}
		if c := doctorCheckByName(report, "root-checks"); c.Status != "unknown" {
			t.Errorf("root-checks = %+v, want unknown", c)
		}
	})
	t.Run("--mode auto by host", func(t *testing.T) { checkDoctorAutoModeForAnotherAccount(t) })
	t.Run("a named path as one shell word", func(t *testing.T) { checkDoctorShellWord(t) })
}

// checkDoctorShellWord holds where shellQuote quotes: a word of ASCII letters, digits
// and /._-+,=@%: that does not start with = stays as it is; anything else, and the empty
// word, is single-quoted.
func checkDoctorShellWord(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/", "/"}, {".", "."}, {"_", "_"}, {"-", "-"}, {"+", "+"}, {",", ","}, {"=", "'='"}, {"a=b", "a=b"}, {"@", "@"}, {"%", "%"}, {":", ":"},
		{"a", "a"}, {"Z", "Z"}, {"7", "7"}, {"/var/lib/olivares", "/var/lib/olivares"},
		{"", "''"}, {" ", "' '"}, {"'", `''\'''`}, {`"`, `'"'`}, {"\u00e9", "'\u00e9'"},
		{"/srv/olivares data", "'/srv/olivares data'"}, {"/srv/it's", `'/srv/it'\''s'`},
	} {
		if got := shellQuote(tc.in); got != tc.want {
			t.Errorf("shellQuote(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

// checkDoctorAutoModeForAnotherAccount holds what --mode auto measures for an account
// other than root, by what the host holds.
func checkDoctorAutoModeForAnotherAccount(t *testing.T) {
	t.Run("only the system service", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		if got := doctorAutoMode(deps, *o, false); got != "system" {
			t.Fatalf("mode = %q, want system", got)
		}
	})
	t.Run("root", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		deps.euid = func() int { return 0 }
		if got := doctorAutoMode(deps, *o, false); got != "system" {
			t.Fatalf("mode = %q, want system", got)
		}
	})
	t.Run("a path was named", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		if got := doctorAutoMode(deps, *o, true); got != "user" {
			t.Fatalf("mode = %q, want user", got)
		}
	})
	t.Run("an installation of its own", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		home, err := deps.homeDir()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".local", "share", "olivares"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := doctorAutoMode(deps, *o, false); got != "user" {
			t.Fatalf("mode = %q, want user", got)
		}
	})
	t.Run("a saved sign-in to an engine", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		cfg := filepath.Join(t.TempDir(), "config.yaml")
		body := "current-context: remote\ncontexts:\n- name: remote\n  server: https://olivares.example.com\n  token: not-a-real-token\n"
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(cliConfigOverrideEnv, cfg)
		if got := doctorAutoMode(deps, *o, false); got != "user" {
			t.Fatalf("mode = %q, want user: the client-host checks apply", got)
		}
	})
	t.Run("no system service", func(t *testing.T) {
		o, deps := doctorPackageHostFixture(t)
		deps.stat = func(path string) (fs.FileInfo, error) {
			if strings.HasPrefix(path, "/var/lib/olivares") || strings.HasPrefix(path, "/etc/olivares") ||
				path == doctorSystemdPackageUnit || path == doctorSystemdAdminUnit {
				return nil, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
			}
			return os.Stat(path)
		}
		if got := doctorAutoMode(deps, *o, false); got != "user" {
			t.Fatalf("mode = %q, want user", got)
		}
	})
}
