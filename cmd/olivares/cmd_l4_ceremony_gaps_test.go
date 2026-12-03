// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/release"
)

// VER-06 lot L4 — the four places the lot's own witnesses left open, each one
// found by a mutant that survived the whole L4 suite AND a broad re-run of every
// Upgrade/Security/Release/RulePack test in this package.
//
// They are together in one file because they are one class: a contract that is
// STATED in a comment and asserted only on the value where it cannot be wrong.
//
//   - the INSTALLED text pane was checked with three `strings.Contains`, so its
//     last two lines and its whole --enterprise arm had no witness at all;
//   - the --quiet exemption was witnessed on ONE of the two indeterminate arms,
//     and both arms carry the same written decision;
//   - `max_freshness_window` was pinned only at the DEFAULT, which is the one
//     value it reports correctly even when it ignores the operator entirely;
//   - `warnings` said it collected EVERY warning and dropped the last one a run
//     can print (fixed in the commit before this file landed).
//
// THE COUNT: SIX mutants, not five. The commit that introduced this file said
// five, and the number was one measurement short of its own claim — the two
// --quiet mutants (silence both panes; silence only the document) are two, and so
// are the two install-pane ones. Both --quiet mutants and the `warnings` one were
// re-measured against the tree WITHOUT this file afterwards, and all three passed
// green there, which is what makes "survived" a reading rather than an inference.
// Six survivors, six kills, each on the assertion that names its guard.

// l4gBackup normalises the rollback path's `<unix>-<random>` suffix, which is the
// only part of the installed pane that cannot be constant between two runs.
var l4gBackup = regexp.MustCompile(`\.bak-\d+-\d+`)

// l4gSHA normalises the 12 hex characters of the artifact digest line. The digest
// is over a gzip stream, so it is a fixture value and not a contract; the LINE is
// the contract, and it is compared raw around this one substitution.
var l4gSHA = regexp.MustCompile(`sha256 [0-9a-f]{12}`)

// TestL4UpgradeInstalledTextPaneIsPinned compares the whole stdout of the one
// desenlace that MUTATES the box to a constant. This is the Community arm, through
// the static mirror; the air-gap bundle and `--enterprise` arms are Business
// behavior (cmd_l4_ceremony_installed_enterprise_test.go), and the `--enterprise`
// line has its own untagged witness, TestL4UpgradeEnterpriseFlagAddsItsLine.
//
// WHY A CONSTANT AND NOT `Contains`: the lot's own witness asserts three
// substrings, and two mutants walked straight through it — one deleting the
// `next: restart the service …` pair, one deleting the entire `--enterprise`
// line. Both survived the L4 suite and a broad re-run. Those lines are the whole
// operator instruction after a swap: the first says the new binary is not running
// yet, the second says the add-ons are still off. An upgrade that silently stops
// saying so is exactly the "no cambies el texto" break this lot promised not to
// commit, and `Contains` cannot see a deletion.
//
// The refactor that added the JSON pane is what makes this worth pinning now: the
// three lines moved from a flat sequence of Fprintln into a closure with an
// error-returning branch, so a wrong early return there deletes them silently.
func TestL4UpgradeInstalledTextPaneIsPinned(t *testing.T) {
	publicChannelOnly(t)
	t.Run("community", func(t *testing.T) {
		got, errOut, artifact, err := l4InstalledPane(t, false, false)
		wantRC(t, "upgrade (installed, text)", err, 0)
		if errOut != "" {
			t.Fatalf("upgrade wrote to stderr on the text pane: %q", errOut)
		}
		wantText(t, "upgrade (installed)", got,
			l4InstalledHead("public channel stable (<MIRROR>)")+"artifact: "+artifact+" verified (sha256 <SHA12>…)\n"+l4InstalledTail)
	})
}

// TestL4UpgradeEnterpriseFlagAddsItsLine pins, on the licensed route a Community build
// keeps, the last line of an --enterprise install: the add-ons are still off. The
// contrafactual is the constant above, which ends without it on the same swap.
func TestL4UpgradeEnterpriseFlagAddsItsLine(t *testing.T) {
	dataDir := t.TempDir()
	installDevLicense(t, dataDir)
	f := newUpdFixture(t, "1.8.0", "1.6.0", buildStub(t, "1.8.0"))
	target := writeTarget(t, buildStub(t, "1.7.0"))
	out, err := runUpgradeCmd(t, "--enterprise", "--download-protocol", "legacy", "--token", "tkn",
		"--endpoint", f.server.URL, "--pubkey", f.pubB64, "--data-dir", dataDir, "--target", target,
		"--os", "linux", "--arch", "amd64", "--yes")
	wantRC(t, "upgrade (installed, --enterprise, licensed route)", err, 0)
	if got := runsVersion(t, target); !strings.Contains(got, "1.8.0") {
		t.Fatalf("the target was not swapped: %s still reports %q", target, got)
	}
	const want = "      handover (single node) or a rolling restart (HA); see docs/UPGRADE-AND-ROLLBACK.md.\n" +
		"      then `olivares enterprise enable <preset>` to activate the add-ons.\n"
	if !strings.HasSuffix(out, want) {
		t.Fatalf("the --enterprise install no longer ends with the add-on instruction:\n%s", out)
	}
}

// l4InstalledHead is the narration before the download, for the source line the route prints.
func l4InstalledHead(source string) string {
	return "OTA key: --pubkey (fingerprint <FP>)\n" +
		"source: " + source + "\n" +
		"channel:   stable\n" +
		"current:   1.0.0\n" +
		"available: 1.8.0 (released <DATE>)\n" +
		"status:    upgrade available\n" +
		"downloading 1.8.0 linux/amd64 ...\n"
}

// l4InstalledTail is the operator instruction after the swap, which is what a deletion
// of the `next:` pair would silently remove.
const l4InstalledTail = "\ninstalled: <TARGET> is now olivares 1.8.0 (commit t, built t, L4 witness)\n" +
	"rollback: the previous binary is backed up at <TARGET>.bak-<EPOCH>-<RAND>; it does not open a store this release\n" +
	"      has migrated, so take a DR bundle (olivares dr backup) before the restart and restore it\n" +
	"      with that binary to revert (see docs/UPGRADE-AND-ROLLBACK.md, section 5).\n" +
	"next: restart the service to run the new binary — for zero downtime use a drain +\n" +
	"      handover (single node) or a rolling restart (HA); see docs/UPGRADE-AND-ROLLBACK.md.\n"

// l4InstalledPane runs the one desenlace that MUTATES the box and returns its text pane,
// normalised. The static mirror is the install route Community keeps; viaBundle is the
// offline air-gap install, a Business capability that only the Business build runs.
func l4InstalledPane(t *testing.T, viaBundle, enterprise bool) (pane, errOut, artifact string, err error) {
	t.Helper()
	target := writeTarget(t, l4Script("1.0.0"))
	dataDir := t.TempDir()
	b := l4Bundle(t, "1.8.0", nil, l4Script("1.8.0"))
	args := []string{"upgrade", "--pubkey", b.pubB64, "--target", target,
		"--data-dir", dataDir, "--os", "linux", "--arch", "amd64", "--yes"}
	subs := [][2]string{{target, "<TARGET>"}, {b.dir, "<BUNDLE>"}}
	if viaBundle {
		installDevLicense(t, dataDir)
		args = append(args, "--bundle", b.dir)
	} else {
		mirror := b.mirror(t)
		args = append(args, "--endpoint", mirror)
		subs = append(subs, [2]string{mirror, "<MIRROR>"})
	}
	if enterprise {
		args = append(args, "--enterprise")
	}
	out, errOut, err := runLeafCLI(t, args...)
	// The premise, asserted rather than assumed: the swap really happened, or the
	// desenlace whose text is pinned was never reached.
	if got := runsVersion(t, target); !strings.Contains(got, "1.8.0") {
		t.Fatalf("the target was not swapped: %s still reports %q (err %v, stderr %q)", target, got, err, errOut)
	}
	// Order matters: the backup path CONTAINS the target path, so the target is
	// substituted first and the suffix regexp runs on what is left.
	norm := l4Norm(out, subs...)
	norm = l4gBackup.ReplaceAllString(norm, ".bak-<EPOCH>-<RAND>")
	norm = l4gSHA.ReplaceAllString(norm, "sha256 <SHA12>")
	return norm, errOut, b.artifact, err
}

// TestL4SecurityCheckQuietDoesNotSilenceTheFeedArm is the missing HALF of the
// --quiet exemption.
//
// `security check` has TWO indeterminate arms and one written decision covering
// both (cmd_security.go:118-127): --quiet means "say nothing when UNAFFECTED",
// and an abstention is not that — an operator who redirects stdout into a ticket
// must not receive an empty file, because an empty file reads as clean. Only the
// UNSTAMPED-BUILD arm had a witness. A mutant that returns early on --quiet in
// the FEED arm — the one an air-gapped fleet actually hits, because it fires on a
// feed carrying a range this build cannot order — passed the whole suite green.
//
// Both panes, because the exemption has to survive the pane that was added: a
// flag honored on one and ignored on the other is worse than either rule.
func TestL4SecurityCheckQuietDoesNotSilenceTheFeedArm(t *testing.T) {
	// "26.5.0.1" has four numeric components, so the advisory is unevaluable and the
	// catalog is incomplete: no findings, no verdict, exit 8.
	feed, pub := l4SignedFeed(t, l4Advisory("26.5.0.1"))
	args := []string{"security", "check", "--feed", feed, "--pubkey", pub,
		"--product-version", "1.6.0", "--quiet"}

	out, _, err := runLeafCLI(t, args...)
	wantRC(t, "security check (quiet+unevaluable, text)", err, 8)
	wantText(t, "security check (quiet+unevaluable)", l4Norm(out),
		"olivares 1.6.0: CANNOT DETERMINE whether any advisory affects this version.\n"+
			"  cause:   1 of the 1 advisory(ies) in this feed could not be evaluated, so\n"+
			"           \"not affected\" would be a claim about advisories this build never\n"+
			"           read:\n"+
			"             - OLIVARES-L4-0001: \"introduced\":\"26.5.0.1\" is not a version this build can order: "+
			"release: version \"26.5.0.1\" must be MAJOR.MINOR.PATCH\n"+
			"  way out: this is a FEED problem, not a key problem — the signature verified.\n"+
			"           Take it to the advisory publisher, or upgrade to a build that\n"+
			"           understands these ranges.\n")

	jout, _, jerr := runLeafCLI(t, append([]string{"-o", "json"}, args...)...)
	wantRC(t, "security check (quiet+unevaluable, json)", jerr, 8)
	if jout == "" {
		t.Fatal("--quiet silenced the indeterminate verdict on the -o json pane: stdout was empty, " +
			"and an empty document is what a sweep reads as clean")
	}
	doc, keys := leafJSONKeys(t, jout)
	wantKeys(t, "security check (quiet+unevaluable)", keys,
		[]string{"affected", "cause", "determined", "feed_advisories", "findings", "unevaluable", "version"})
	wantBool(t, "security check (quiet+unevaluable)", "determined", doc, false)
	wantNull(t, "security check (quiet+unevaluable)", "affected", doc)
	if u, _ := doc["unevaluable"].([]any); len(u) != 1 {
		t.Fatalf("security check --quiet -o json unevaluable = %#v, want the advisory nobody could order — "+
			"it is the CAUSE, and a document without it explains nothing", doc["unevaluable"])
	}

	// The contrafactual, so the assertions above cannot be satisfied by a --quiet
	// that does nothing at all: on the UNAFFECTED desenlace of the same command,
	// --quiet still silences BOTH panes.
	clean, cleanPub := l4SignedFeed(t, l4Advisory("1.5.0"))
	silent, _, serr := runLeafCLI(t, "security", "check", "--feed", clean, "--pubkey", cleanPub,
		"--product-version", "1.7.1", "--quiet")
	wantRC(t, "security check (quiet+clean, text)", serr, 0)
	wantText(t, "security check (quiet+clean)", silent, "")
}

// TestL4VerifyManifestReportsTheBoundItActuallyUsed pins `max_freshness_window`
// at a value the operator CHOSE.
//
// The field's own comment says why it is in the document: "a gate that reported
// the verdict without the bound it used would let a relaxed run read as a strict
// one". The lot asserted it only against release.DefaultMaxFreshnessWindow — the
// one value a hard-wired default still reports correctly — so a mutant that
// replaced the bound actually used with the package default survived green.
//
// Asserted on BOTH panes and in BOTH directions: the default run (witnessed in
// cmd_l4_ceremony_json_test.go) and this overridden one must not report the same
// string, which is what makes either assertion mean anything.
func TestL4VerifyManifestReportsTheBoundItActuallyUsed(t *testing.T) {
	f := l4Manifest(t, "", "")
	// The fixture's freshness window is 2160h, so any bound above it still passes
	// the policy check: this measures what the document REPORTS, not whether a
	// stricter bound refuses.
	const override = "3000h"
	const overrideText = "3000h0m0s"
	if overrideText == release.DefaultMaxFreshnessWindow.String() {
		t.Fatalf("fixture premise broken: the override %s is the default, so this witness measures nothing", overrideText)
	}
	args := []string{"release", "verify-manifest", "--manifest", f.manifest,
		"--checksums", f.checksums, "--max-expires-in", override}

	out, _, err := runLeafCLI(t, args...)
	wantRC(t, "release verify-manifest (--max-expires-in, text)", err, 0)
	// Compared WITHOUT l4Norm's duration substitution on purpose: normalising the
	// duration here would erase the only value under test.
	if !strings.Contains(out, "policy:    within plausibility bounds (max freshness window "+overrideText+")\n") {
		t.Fatalf("the text pane did not report the bound it ran under; stdout was:\n%s", out)
	}
	if strings.Contains(out, release.DefaultMaxFreshnessWindow.String()) {
		t.Fatalf("the text pane reported the DEFAULT bound while running under --max-expires-in %s:\n%s", override, out)
	}

	jout, _, jerr := runLeafCLI(t, append([]string{"-o", "json"}, args...)...)
	wantRC(t, "release verify-manifest (--max-expires-in, json)", jerr, 0)
	doc, _ := leafJSONKeys(t, jout)
	wantString(t, "release verify-manifest (--max-expires-in)", "max_freshness_window", doc, overrideText)
}

// TestL4UpgradeForcedRollbackAuditFailureReachesBothPanes covers the ONE WARNING
// a run can print after its document has been built.
//
// `upgradeResult.Warnings` says it collects every WARNING: line the run printed.
// It did not: the audit line for a forced downgrade is emitted after the swap,
// past the point where the document is assembled, so a `--force-rollback` that
// went through with NO audit record handed a machine consumer `warnings: []` —
// the same answer as a clean run. The record exists to prove the downgrade was
// deliberate; a run that failed to write it is the last run whose document should
// read clean.
//
// Both directions, because a warnings list that is always non-empty proves as
// little as one that is always empty: the audit sink is broken in the first case
// and writable in the second, and only the first may report a warning.
func TestL4UpgradeForcedRollbackAuditFailureReachesBothPanes(t *testing.T) {
	publicChannelOnly(t)
	const warning = "rollback done but audit record failed: "

	run := func(t *testing.T, breakAudit bool) (string, string, error) {
		t.Helper()
		target := writeTarget(t, l4Script("1.9.0"))
		dataDir := t.TempDir()
		if breakAudit {
			// A DIRECTORY where the append-only log belongs: os.OpenFile refuses it with
			// EISDIR, which is a real filesystem answer and not a stubbed error.
			if err := os.MkdirAll(filepath.Join(dataDir, "upgrade-audit.log"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		b := l4Bundle(t, "1.0.100", nil, l4Script("1.0.100"))
		out, errOut, err := runLeafCLI(t, "-o", "json", "upgrade", "--endpoint", b.mirror(t),
			"--pubkey", b.pubB64, "--target", target, "--data-dir", dataDir,
			"--os", "linux", "--arch", "amd64", "--yes", "--force-rollback")
		// The premise, asserted rather than assumed: the DOWNGRADE really happened, or
		// the audit branch under test was never reached.
		if got := runsVersion(t, target); !strings.Contains(got, "1.0.100") {
			t.Fatalf("the target was not rolled back: %s still reports %q", target, got)
		}
		return out, errOut, err
	}

	t.Run("a broken audit sink is reported on BOTH panes", func(t *testing.T) {
		out, errOut, err := run(t, true)
		wantRC(t, "upgrade (forced rollback, audit broken)", err, 0)
		// The stderr line is the pre-existing contract and is not moved by the document.
		if !strings.Contains(errOut, "WARNING: "+warning) {
			t.Fatalf("the audit-failure WARNING left stderr; stderr was:\n%s", errOut)
		}
		doc, keys := leafJSONKeys(t, out)
		wantKeys(t, "upgrade (forced rollback)", keys, l4UpgradeKeys)
		wantString(t, "upgrade (forced rollback)", "status", doc, upgradeStatusDowngrade)
		wantString(t, "upgrade (forced rollback)", "action", doc, upgradeActionInstalled)
		warnings, _ := doc["warnings"].([]any)
		found := false
		for _, raw := range warnings {
			if s, _ := raw.(string); strings.HasPrefix(s, warning) {
				found = true
			}
		}
		if !found {
			t.Fatalf("upgrade -o json warnings = %#v, want the audit failure — without it a forced downgrade "+
				"that left NO audit record reports the same warnings list as a clean run", doc["warnings"])
		}
	})

	t.Run("a writable audit sink leaves the list empty", func(t *testing.T) {
		out, errOut, err := run(t, false)
		wantRC(t, "upgrade (forced rollback, audit written)", err, 0)
		if !strings.Contains(errOut, "AUDIT: forced rollback 1.9.0 -> 1.0.100 recorded.") {
			t.Fatalf("the audit record line is missing; stderr was:\n%s", errOut)
		}
		if strings.Contains(errOut, warning) {
			t.Fatalf("a writable sink still reported the audit as failed; stderr was:\n%s", errOut)
		}
		doc, _ := leafJSONKeys(t, out)
		if warnings, _ := doc["warnings"].([]any); len(warnings) != 0 {
			t.Fatalf("upgrade -o json warnings = %#v on a run that warned about nothing", doc["warnings"])
		}
	})
}
