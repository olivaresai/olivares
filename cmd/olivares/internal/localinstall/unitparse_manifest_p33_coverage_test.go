// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package localinstall

import (
	"strings"
	"testing"
)

func TestUnitDataDirSystemdEdgeCasesP33(t *testing.T) {
	if _, err := UnitDataDir("systemd", "", ""); err == nil || !strings.Contains(err.Error(), "no expected program") {
		t.Fatalf("empty program error = %v, want no expected program", err)
	}
	if _, err := UnitDataDir("sysv", "", "/usr/bin/olivares"); err == nil || !strings.Contains(err.Error(), "unsupported init adapter") {
		t.Fatalf("unsupported init error = %v, want unsupported init adapter", err)
	}

	// Valid continuation + empty ExecStart= reset before actual command.
	body := "[Unit]\nExecStart=/usr/bin/olivares serve --data-dir=/wrong\n" +
		"[Service]\n" +
		"ExecStart=/usr/bin/olivares serve --data-dir=/stale\n" +
		"ExecStart=\n" +
		"ExecStart=/usr/bin/olivares \\\n" +
		"  serve \"--data-dir=/srv/olivares\"\n"
	dir, err := UnitDataDir("systemd", body, "/usr/bin/olivares")
	if err != nil || dir != "/srv/olivares" {
		t.Fatalf("UnitDataDir(systemd valid) = (%q, %v), want (/srv/olivares, nil)", dir, err)
	}

	badCases := []struct {
		name string
		body string
		want string
	}{
		{"outsideService", "[Unit]\nExecStart=/usr/bin/olivares --data-dir=/srv/olivares\n", "outside [Service]"},
		{"otherProgram", "[Service]\nExecStart=/bin/other --data-dir=/srv/olivares\n", "does not witness"},
		{"spaceSeparatedFlag", "[Service]\nExecStart=/usr/bin/olivares --data-dir /srv/olivares\n", "space-separated"},
		{"escapeSeq", "[Service]\nExecStart=/usr/bin/olivares --data-dir=/srv/a\\ b\n", "escape sequence"},
		{"unbalancedQuote", "[Service]\nExecStart=/usr/bin/olivares \"--data-dir=/srv/olivares\n", "unbalanced quote"},
		{"conflictingDirs", "[Service]\nExecStart=/usr/bin/olivares --data-dir=/srv/a --data-dir=/srv/b\n", "several data directories"},
	}
	for _, tc := range badCases {
		if _, err := UnitDataDir("systemd", tc.body, "/usr/bin/olivares"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

func TestUnitDataDirOpenRCEdgeCasesP33(t *testing.T) {
	valid := "command=\"/usr/bin/olivares\"\n" +
		"command_args_base=\"serve --data-dir=/srv/olivares\"\n" +
		"command_args=\"$command_args_base ${OLIVARES_EXTRA_ARGS:-}\"\n" +
		"command_args=\"${command_args_base}\"\n"
	dir, err := UnitDataDir("openrc", valid, "/usr/bin/olivares")
	if err != nil || dir != "/srv/olivares" {
		t.Fatalf("UnitDataDir(openrc valid) = (%q, %v), want (/srv/olivares, nil)", dir, err)
	}

	badCases := []struct {
		name string
		body string
		want string
	}{
		{"singleQuotedDollar", "command=\"/usr/bin/olivares\"\ncommand_args='$command_args_base'\n", "inside single quotes"},
		{"embeddedExpansion", "command=\"/usr/bin/olivares\"\ncommand_args=\"--data-dir=/srv/$NAME\"\n", "embedded shell expansion"},
		{"missingCommand", "command_args=\"serve --data-dir=/srv/olivares\"\n", "no command="},
		{"wrongCommand", "command=\"/bin/other\"\ncommand_args=\"serve --data-dir=/srv/olivares\"\n", "not /usr/bin/olivares"},
		{"conflictingCommands", "command=\"/usr/bin/olivares\"\ncommand=\"/bin/other\"\ncommand_args=\"--data-dir=/srv/olivares\"\n", "several programs"},
		{"inconsistentArgs", "command=\"/usr/bin/olivares\"\ncommand_args=\"--data-dir=/srv/olivares\"\ncommand_args=\"serve\"\n", "no --data-dir in another"},
	}
	for _, tc := range badCases {
		if _, err := UnitDataDir("openrc", tc.body, "/usr/bin/olivares"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

func TestUnitDataDirLaunchdEdgeCasesP33(t *testing.T) {
	valid := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<!-- <key>ProgramArguments</key><array><string>/ignored/launchd-run.sh</string></array> -->
<key>ProgramArguments</key>
<array>
  <string>/srv/olivares/launchd-run.sh</string>
</array>
</dict></plist>`
	dir, err := UnitDataDir("launchd", valid, "/srv/olivares/launchd-run.sh")
	if err != nil || dir != "/srv/olivares" {
		t.Fatalf("UnitDataDir(launchd valid) = (%q, %v), want (/srv/olivares, nil)", dir, err)
	}

	badCases := []struct {
		name string
		body string
		want string
	}{
		{"duplicateKey", "<key>ProgramArguments</key><key>ProgramArguments</key>", "exactly one ProgramArguments"},
		{"missingArray", "<key>ProgramArguments</key><dict></dict>", "has no array"},
		{"unclosedArray", "<key>ProgramArguments</key><array><string>/srv/olivares/launchd-run.sh</string>", "not closed"},
		{"emptyArray", "<key>ProgramArguments</key><array></array>", "names no program"},
		{"xmlEscape", "<key>ProgramArguments</key><array><string>/srv/a&amp;b/launchd-run.sh</string></array>", "XML escapes"},
		{"notWrapper", "<key>ProgramArguments</key><array><string>/usr/bin/olivares</string></array>", "not the Olivares launchd wrapper"},
		{"wrongProgram", "<key>ProgramArguments</key><array><string>/other/dir/launchd-run.sh</string></array>", "does not witness"},
	}
	for _, tc := range badCases {
		if _, err := UnitDataDir("launchd", tc.body, "/srv/olivares/launchd-run.sh"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

func TestManifestHelpersAndPathPoliciesP33(t *testing.T) {
	var nilM *Manifest
	if nilM.Custom() || nilM.ExecutedProgram() != "" {
		t.Fatal("nil Manifest helpers returned non-zero values")
	}

	m := &Manifest{
		Init:    "systemd",
		Layout:  LayoutCustom,
		DataDir: "/srv/olivares",
		Files: []File{
			{Path: "/usr/bin/olivares", Role: "binary"},
			{Path: "/etc/systemd/system/olivares.service", Role: "unit"},
		},
	}
	if !m.Custom() {
		t.Error("Custom() = false, want true")
	}
	if got := m.Unit(); got != "/etc/systemd/system/olivares.service" {
		t.Errorf("Unit() = %q, want unit path", got)
	}
	if got := m.ExecutedProgram(); got != "/usr/bin/olivares" {
		t.Errorf("ExecutedProgram(systemd) = %q, want /usr/bin/olivares", got)
	}
	m.Init = "launchd"
	if got := m.ExecutedProgram(); got != "/srv/olivares/launchd-run.sh" {
		t.Errorf("ExecutedProgram(launchd) = %q, want /srv/olivares/launchd-run.sh", got)
	}

	if got := DropinPath("/etc/systemd/system/olivares.service"); got != "/etc/systemd/system/olivares.service.d/agentops.conf" {
		t.Errorf("DropinPath = %q", got)
	}
	if got := RuntimeEnvPath("/etc/olivares/olivares.env"); got != "/etc/olivares/agentops.env" {
		t.Errorf("RuntimeEnvPath = %q", got)
	}

	for _, bad := range []string{"relative/path", "/a/../b", "/", "/srv/bad\x00dir", "/srv/bad\x7fdir"} {
		if err := cleanAbsolutePath("data", bad); err == nil {
			t.Errorf("cleanAbsolutePath(%q) = nil, want error", bad)
		}
	}
	if err := customDataDir("/srv"); err == nil {
		t.Error("customDataDir(/srv) = nil, want two-level depth error")
	}
	if err := customDataDir("/srv/olivares"); err != nil {
		t.Errorf("customDataDir(/srv/olivares) = %v, want nil", err)
	}
	if !within("/srv/olivares", "/srv/olivares") || !within("/srv/olivares", "/srv/olivares/db") || within("/srv/olivares", "/srv/olivares2") {
		t.Error("within() returned unexpected result")
	}
}

func TestValidateManifestRejectionPathsP33(t *testing.T) {
	if err := Validate(nil, "/home/tester"); err == nil {
		t.Fatal("Validate(nil) = nil, want error")
	}

	baseValid := func() *Manifest {
		return &Manifest{
			Schema:       ManifestSchema,
			Mode:         "system",
			Init:         "systemd",
			Layout:       LayoutDefault,
			DataDir:      "/var/lib/olivares",
			Config:       "/etc/olivares/olivares.env",
			ManifestPath: "/var/lib/olivares/install-manifest.json",
			Account:      Account{User: "olivares", Group: "olivares"},
			Files: []File{
				{Path: "/usr/bin/olivares", Role: "binary", Managed: true},
				{Path: "/etc/olivares/olivares.env", Role: "config", Managed: true},
				{Path: "/etc/systemd/system/olivares.service", Role: "unit", Managed: true},
			},
		}
	}
	if err := Validate(baseValid(), "/home/tester"); err != nil {
		t.Fatalf("baseValid failed Validate: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Manifest)
		home   string
		want   string
	}{
		{"wrongSchema", func(m *Manifest) { m.Schema = "v1" }, "/home/t", "unsupported local install manifest schema"},
		{"badMode", func(m *Manifest) { m.Mode = "container" }, "/home/t", "unexpected install mode"},
		{"badInit", func(m *Manifest) { m.Init = "runit" }, "/home/t", "unexpected init adapter"},
		{"openrcUser", func(m *Manifest) { m.Mode = "user"; m.Init = "openrc" }, "/home/t", "OpenRC manifest cannot describe a user install"},
		{"badLayout", func(m *Manifest) { m.Layout = "weird" }, "/home/t", "unexpected install layout"},
		{"relativeHome", func(m *Manifest) { m.Mode = "user" }, "relative/home", "absolute HOME"},
		{"duplicateFile", func(m *Manifest) { m.Files = append(m.Files, m.Files[0]) }, "/home/t", "duplicate install path"},
		{"unknownRole", func(m *Manifest) { m.Files = append(m.Files, File{Path: "/etc/olivares/x", Role: "mystery"}) }, "/home/t", "unexpected install file role"},
	}
	for _, tc := range cases {
		m := baseValid()
		tc.mutate(m)
		if err := Validate(m, tc.home); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Validate error = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}
