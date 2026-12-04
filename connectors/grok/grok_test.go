// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type captureSink struct{ obs []model.Observation }

func (s *captureSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func (s *captureSink) findings() []model.FindingReport {
	var out []model.FindingReport
	for _, o := range s.obs {
		if f, ok := o.(model.FindingReport); ok {
			out = append(out, f)
		}
	}
	return out
}

// gather runs the connector with the given configuration and returns what was emitted.
func gather(t *testing.T, cfg map[string]string) []model.FindingReport {
	t.Helper()
	// ⛔ EVERY DEFAULT PATH OF THIS CONNECTOR POINTS OUTSIDE THE TEMP DIR —`~/.grok/config.toml`,
	//    `/etc/grok/requirements.toml`, `~/.grok/disabled-hooks`— and a cell that does not pin them
	//    answers for the box it runs on. Here none of the three exists, so the green
	//    is true **by accident**: on a laptop with Grok Build installed, the same cells
	//    would say something else without anyone touching the code.
	//
	//    They are pinned in the HELPER and not case by case on purpose: a new cell that forgets
	//    one inherits hermeticity instead of inheriting the failure. A case that wants to measure a
	//    real file overrides it, which is what the ones below do.
	//
	//    Use nonexistent paths for every input so a test never reads installed configuration.
	untouchedDir := t.TempDir()
	base := map[string]string{
		"config_path":         filepath.Join(untouchedDir, "config-nonexistent.toml"),
		"requirements_path":   filepath.Join(untouchedDir, "requirements-nonexistent.toml"),
		"disabled_hooks_path": filepath.Join(untouchedDir, "disabled-hooks-nonexistent"),
	}
	for k, v := range cfg {
		base[k] = v
	}
	cfg = base
	s := New()
	s.now = func() time.Time { return time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: cfg}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	return sink.findings()
}

// withConfig writes a temporary config.toml and returns its path.
func withConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("could not write the config: %v", err)
	}
	return cfgPath
}

func hasTitle(fs []model.FindingReport, sub string) bool {
	for _, f := range fs {
		if strings.Contains(f.Title, sub) {
			return true
		}
	}
	return false
}

// ⛔ THE CELL THAT HOLDS THE CONNECTOR UP, and the reason it exists in this form.
//
// ⛔ THIS CELL PINNED THE WRONG BEHAVIOR, and that is why it is rewritten whole instead of
// adjusting its string. It demanded that the connector ALWAYS say «OBSERVED, not enforced», with the
// reasoning that the documentation described no way to enforce it. The public source says
// there is one —root's `/etc/grok/requirements.toml`, plus macOS MDM, the layer that CLAMPS
// above everything—, so the cell protected a false claim. A test that pins an error
// makes it permanent: anyone who corrected it saw red and reverted it.
//
// What is pinned now is the MEASUREMENT, in its four states. And each case pins its own
// `requirements_path`: the default is a SYSTEM path, so a box that
// had it set would flip the cell's result without anyone noticing.
func TestProfileEnforcementIsMeasuredInItsFourStates(t *testing.T) {
	t.Parallel()

	// ── absent: it can be enforced and is NOT set. With ANY profile, including `strict`:
	//    the user's profile enforces nothing, which was the true half of the old finding.
	for _, profile := range append(perfilesConocidos(), "") {
		content := "[sandbox]\n"
		if profile != "" {
			content += "profile = \"" + profile + "\"\n"
		}
		fs := gather(t, map[string]string{
			"config_path":       withConfig(t, content),
			"requirements_path": filepath.Join(t.TempDir(), "does-not-exist.toml"),
		})
		if !hasTitle(fs, "NOT enforced and CAN be enforced") {
			t.Fatalf("profile %q: without requirements.toml the finding has to say it can be enforced and is not: %+v", profile, fs)
		}
	}

	// ── set and pinning the profile: ENFORCED, and it drops to informational.
	enforced := gather(t, map[string]string{
		"config_path":       withConfig(t, "[sandbox]\nprofile = \"off\"\n"),
		"requirements_path": withConfig(t, "[sandbox]\nprofile = \"strict\"\n"),
	})
	if !hasTitle(enforced, "is ENFORCED") {
		t.Fatalf("with requirements pinning the profile, the finding has to say ENFORCED: %+v", enforced)
	}
	// And the direction that matters: with the profile enforced it is NO LONGER claimed that it is not.
	if hasTitle(enforced, "NOT enforced") {
		t.Fatal("it cannot assert both things at once")
	}

	// ── set but WITHOUT a profile: the file exists and does not clamp this.
	withoutProfile := gather(t, map[string]string{
		"config_path":       withConfig(t, "[sandbox]\nprofile = \"strict\"\n"),
		"requirements_path": withConfig(t, "[other]\nkey = 1\n"),
	})
	if !hasTitle(withoutProfile, "does NOT set [sandbox] profile") {
		t.Fatalf("a requirements.toml that does not pin the profile enforces nothing: %+v", withoutProfile)
	}

	// ── UNREADABLE is not absent, here just as in the config: the agent will read it.
	unreadable := gather(t, map[string]string{
		"config_path":       withConfig(t, "[sandbox]\nprofile = \"strict\"\n"),
		"requirements_path": withConfig(t, "this is not toml = = [[["),
	})
	if !hasTitle(unreadable, "this is not \"not enforced\"; it is \"not measured\"") {
		t.Fatalf("an unreadable requirements.toml cannot be read as «not enforced»: %+v", unreadable)
	}
}

// The Claude compatibility route is an inventory fact and is always emitted: whoever already
// governs Claude Code through its managed-settings.json is also governing this agent, and an
// operator who does not know that thinks they have two ungoverned surfaces when they have one.
func TestItIsReportedThatGrokReadsClaudeManagedSettings(t *testing.T) {
	t.Parallel()

	fs := gather(t, map[string]string{
		"config_path":       withConfig(t, "[sandbox]\nprofile = \"strict\"\n"),
		"requirements_path": filepath.Join(t.TempDir(), "does-not-exist.toml"),
	})
	if !hasTitle(fs, "Claude Code's managed-settings.json") {
		t.Fatalf("the Claude compatibility fact is missing: %+v", fs)
	}
}

// ⛔ UNREADABLE IS NOT ABSENT, and they are two different findings on purpose: the agent WILL read
// that file and we have not been able to. Collapsing them would give a green over something not looked at.
func TestUnreadableConfigIsNotReportedAsAbsent(t *testing.T) {
	t.Parallel()

	absent := gather(t, map[string]string{"config_path": filepath.Join(t.TempDir(), "does-not-exist.toml")})
	if !hasTitle(absent, "No Grok Build config.toml exists at the configured path") {
		t.Fatalf("a file that does not exist must be reported as absent: %+v", absent)
	}
	if hasTitle(absent, "could NOT be read") {
		t.Fatal("an absent file cannot also be reported as unreadable")
	}

	broken := gather(t, map[string]string{"config_path": withConfig(t, "this is not toml = = [[[")})
	if !hasTitle(broken, "could NOT be read") {
		t.Fatalf("a corrupt TOML must be reported as unreadable: %+v", broken)
	}
	if hasTitle(broken, "No Grok Build config.toml exists at the configured path") {
		t.Fatal("a file that is present but corrupt is NOT «there is no config»")
	}
}

// A profile the documentation does not declare is not interpreted: it says it is not known what
// it grants, instead of assuming.
func TestUnknownProfileIsNotInterpreted(t *testing.T) {
	t.Parallel()

	fs := gather(t, map[string]string{"config_path": withConfig(t, "[sandbox]\nprofile = \"turbo\"\n")})
	if !hasTitle(fs, "Unrecognized Grok Build sandbox profile") {
		t.Fatalf("an invented profile must come out as unrecognized: %+v", fs)
	}
	if !hasTitle(fs, "no claim is made about what it grants") {
		t.Fatal("it must say explicitly that nothing is claimed about what it grants")
	}
	// And the documented ones ARE interpreted — the other direction, without which the above is
	// satisfied by a connector that recognizes NONE.
	ok := gather(t, map[string]string{"config_path": withConfig(t, "[sandbox]\nprofile = \"strict\"\n")})
	if hasTitle(ok, "Unrecognized Grok Build sandbox profile") {
		t.Fatal("strict is documented and came out as unrecognized")
	}
}

// Network semantics travel with their limit: the block is documented only for Linux, and a
// client on macOS has a different promise from the same profile.
func TestNetworkSemanticsTravelWithTheirLimit(t *testing.T) {
	t.Parallel()

	blocking := []string{"read-only", "strict"}
	allowing := []string{"off", "workspace", "devbox"}
	for _, p := range blocking {
		fs := gather(t, map[string]string{"config_path": withConfig(t, "[sandbox]\nprofile = \""+p+"\"\n")})
		if !hasTitle(fs, "network BLOCKED") {
			t.Fatalf("%s blocks the network according to x.ai: %+v", p, fs)
		}
		if !hasTitle(fs, "enforced on Linux only") {
			t.Fatalf("%s: the network block is documented only for Linux and that must travel in the finding", p)
		}
	}
	for _, p := range allowing {
		fs := gather(t, map[string]string{"config_path": withConfig(t, "[sandbox]\nprofile = \""+p+"\"\n")})
		if !hasTitle(fs, "network ALLOWED") {
			t.Fatalf("%s allows the network according to x.ai: %+v", p, fs)
		}
	}
}

// The set of profiles is closed and complete against what is documented.
func TestTheFiveDocumentedProfiles(t *testing.T) {
	t.Parallel()

	want := []string{"devbox", "off", "read-only", "strict", "workspace"}
	got := perfilesConocidos()
	if len(got) != len(want) {
		t.Fatalf("x.ai documents %d profiles and the connector knows %d: %v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("profile %d: want %q, got %q", i, want[i], got[i])
		}
	}
}

// ⛔ THE SWITCH THAT TURNS OFF A GOVERNED HOOK, and no administrator layer bounds it.
//
// Verified in the public source: `trust.rs:127-129` builds `~/.grok/disabled-hooks`,
// `trust.rs:42-57` compares by NAME without looking at which layer the hook came from, and `dispatcher.rs:27`
// applies that filter AT DISPATCH. It is the asymmetry an operator needs to see: the sandbox
// profile can be enforced, and the hook's execution cannot.
//
// THE MUTATION this cell kills: reporting a NUMBER instead of the names. «3 hooks
// disabled» forces going to find out which, and the name is precisely what decides whether the switch-off is
// ours.
func TestDisabledHooksAreReportedByName(t *testing.T) {
	t.Parallel()

	fs := gather(t, map[string]string{
		"disabled_hooks_path": withConfig(t, "# comment\n\nolivares-governed\n  other-hook  \n"),
	})
	if !hasTitle(fs, "olivares-governed, other-hook") {
		t.Fatalf("disabled hooks have to come out by NAME and sorted: %+v", fs)
	}
	if !hasTitle(fs, "without checking which layer") {
		t.Fatalf("it must say that the switch-off reaches the administrator's hooks: %+v", fs)
	}
	// Comment lines and empty ones are not names: the source skips them and so does this.
	if hasTitle(fs, "# comment") {
		t.Fatal("a comment line is not a disabled hook")
	}
}

// And the other two states, because «there is no file» and «there is a file and it could not be read» are
// different facts. Collapsing them would give a green over something not looked at.
func TestDisabledHooksFileDistinguishesAbsentFromUnreadable(t *testing.T) {
	t.Parallel()

	absent := gather(t, nil)
	if !hasTitle(absent, "no hook is disabled by name") {
		t.Fatalf("without a file, no hook disabled: %+v", absent)
	}
	if hasTitle(absent, "this is not \"none\"; it is \"not measured\"") {
		t.Fatal("an absent file is not an unreadable file")
	}

	// A directory where a file is expected: it exists and cannot be read as one.
	dir := t.TempDir()
	unreadable := gather(t, map[string]string{"disabled_hooks_path": dir})
	if !hasTitle(unreadable, "this is not \"none\"; it is \"not measured\"") {
		t.Fatalf("an unreadable disabled-hooks file cannot be read as «none»: %+v", unreadable)
	}

	// And the empty file: it exists, disables nothing, and still the operator has to know that it
	// remains writable by the user.
	empty := gather(t, map[string]string{"disabled_hooks_path": withConfig(t, "")})
	if !hasTitle(empty, "disables no hooks") {
		t.Fatalf("an empty file exists and disables nothing: %+v", empty)
	}
}

// ⛔ THE LIST OF MCP SERVERS, NOT ITS COUNT. «3 servers» forces another session to go find out
// which, and the name is the only thing that lets you say whether any should not be there.
func TestMCPServersAreReportedByName(t *testing.T) {
	t.Parallel()

	fs := gather(t, map[string]string{
		"config_path": withConfig(t, "[mcp_servers.github]\ncommand = \"x\"\n"+
			"[mcp_servers.filesystem]\ncommand = \"y\"\n"),
	})
	if !hasTitle(fs, "filesystem, github") {
		t.Fatalf("servers have to come out by NAME and sorted: %+v", fs)
	}
	// Truly sorted: a text that changes order between runs gives another digest for the
	// same fact and breaks deduplication.
	if hasTitle(fs, "github, filesystem") {
		t.Fatal("the order is not stable")
	}
}

// The three states of the config, which are different facts.
func TestMCPSurfaceDistinguishesAbsentFromUnreadable(t *testing.T) {
	t.Parallel()

	withoutTable := gather(t, map[string]string{
		"config_path": withConfig(t, "[sandbox]\nprofile = \"strict\"\n"),
	})
	if !hasTitle(withoutTable, "declares no MCP servers") {
		t.Fatalf("a config without the table declares no servers: %+v", withoutTable)
	}

	unreadable := gather(t, map[string]string{"config_path": withConfig(t, "this is not toml = = [[[")})
	if !hasTitle(unreadable, "no claim is made about which MCP servers") {
		t.Fatalf("an unreadable config cannot be read as «none»: %+v", unreadable)
	}
}

// ⛔ AND THE «UNREADABLE» OF THE REQUIREMENTS FILE, which is a DIFFERENT branch from the config's and which
// I did not cover: the mutation that collapsed it SURVIVED the other three cells. A
// requirements.toml that exists and cannot be read is not «nothing is pinned» — it is «I did not
// measure it», and saying the former is a green over something not looked at.
func TestUnreadableRequirementsIsNotAbsenceOfMCPPinning(t *testing.T) {
	t.Parallel()

	fs := gather(t, map[string]string{
		"config_path":       withConfig(t, "[mcp_servers.github]\ncommand = \"x\"\n"),
		"requirements_path": withConfig(t, "this is not toml = = [[["),
	})
	if !hasTitle(fs, "no claim is made about whether MCP servers are pinned") {
		t.Fatalf("an UNREADABLE requirements cannot be read as «not pinned»: %+v", fs)
	}
	if hasTitle(fs, "NOT pinned and CAN be pinned") {
		t.Fatal("«I could not read it» and «they are not pinned» are different facts")
	}
}

// ⛔ THE TWO FACTS OF OPPOSITE SIGN, and BOTH must be given. Without the first, the operator believes
// the list is pinned when it is not; without the second, they spend effort defending a door
// that the agent itself has closed by design — and may conclude that the environment variable is
// a hole and distrust everything else.
func TestBothDirectionsOfTheMCPSurfaceAreStated(t *testing.T) {
	t.Parallel()

	fs := gather(t, map[string]string{
		"config_path": withConfig(t, "[mcp_servers.github]\ncommand = \"x\"\n"),
	})
	// The administrator's lever exists and is NOT set.
	if !hasTitle(fs, "NOT pinned and CAN be pinned") {
		t.Fatalf("it must say that an admin can clamp them and has not: %+v", fs)
	}
	// And the route that is ALREADY closed by xAI's design.
	if !hasTitle(fs, "GROK_CONFIG cannot add an MCP server") {
		t.Fatalf("the overlay's fail-closed fact is missing: %+v", fs)
	}

	// With requirements that DO pin them, the verdict changes and drops to informational.
	pinned := gather(t, map[string]string{
		"config_path":       withConfig(t, "[mcp_servers.github]\ncommand = \"x\"\n"),
		"requirements_path": withConfig(t, "[mcp_servers.only-this]\ncommand = \"z\"\n"),
	})
	if !hasTitle(pinned, "are PINNED in") {
		t.Fatalf("with requirements pinning the table it has to say so: %+v", pinned)
	}
	if hasTitle(pinned, "NOT pinned and CAN be pinned") {
		t.Fatal("it cannot assert both things at once")
	}
}
