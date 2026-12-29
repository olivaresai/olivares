// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// stoppedEngineBackups are the pages whose `sudo olivares dr backup` runs with the engine
// stopped: the CLI then writes the ledger entry itself and needs no sign-in.
var stoppedEngineBackups = map[string]bool{
	"explanation/the-server-for-the-sysadmin.md": true,
	"how-to/replace-the-keys-of-a-server.md":     true,
}

var (
	docsLocale = regexp.MustCompile(`^(de|es|fr|ja|ru|zh)/`)
	// What lets a backup be recorded on the running engine's ledger.
	backupSignIn = regexp.MustCompile("olivares login|sudo -u olivares olivares dr backup|--token-file|OLIVARES_TOKEN")
	// Content classification of a folder, and the line that says which editions have it.
	classifiedFolder = regexp.MustCompile("--dlp (?:label|deny)")
	classifiedIn     = regexp.MustCompile("(?m)^.*Olivares AI Engineer.*Olivares AI Business.*Olivares AI Community.*`--dlp off`")
	// A folder registration as an operator types it, with its continued lines.
	typedWorkspaceAdd = regexp.MustCompile(`(?m)^[ \t]*(?:sudo (?:-u \S+ )?)?olivares agent workspace add (?:[^\n\\]|\\\n)+`)
)

// guideCommandGaps names what an operator who types page as written would be refused for:
// a backup under sudo with no sign-in before it, a folder registered with the CLI's default
// content classification, which Community does not have, or one registered with a
// classification the page does not say the edition of.
func guideCommandGaps(name, page string) []string {
	var gaps []string
	if at := strings.Index(page, "sudo olivares dr backup"); at >= 0 && !stoppedEngineBackups[docsLocale.ReplaceAllString(name, "")] && !backupSignIn.MatchString(page[:at]) {
		gaps = append(gaps, "shows `sudo olivares dr backup` with no sign-in (`sudo olivares login`, a token or `-u olivares`) before it")
	}
	for _, command := range typedWorkspaceAdd.FindAllString(page, -1) {
		if !strings.Contains(command, "--dlp ") {
			gaps = append(gaps, fmt.Sprintf("registers a folder without saying its --dlp: %q", command))
		}
	}
	if classifiedFolder.MatchString(page) && !classifiedIn.MatchString(page) {
		gaps = append(gaps, "uses --dlp label or --dlp deny without the sentence that says they are part of Engineer and Business, and that Community uses `--dlp off`")
	}
	return gaps
}

// TestGuideCommandsRunAsWritten: no public page, in any language, shows a backup or a
// folder registration that Community refuses as written.
func TestGuideCommandsRunAsWritten(t *testing.T) {
	for _, c := range []struct {
		name, page string
		gaps       int
	}{
		{"how-to/a.md", "```sh\nsudo olivares dr backup --out x\n```", 1},
		{"de/how-to/a.md", "`sudo olivares dr backup`, then `sudo olivares login`", 1},
		{"how-to/a.md", "```sh\nsudo olivares login\nsudo olivares dr backup --out x\n```", 0},
		{"how-to/a.md", "sudo -u olivares olivares dr backup --out x", 0},
		{"ja/explanation/the-server-for-the-sysadmin.md", "sudo olivares dr backup --out x", 0},
		{"how-to/a.md", "sudo -u olivares olivares agent workspace add /srv/a --name a\n", 1},
		{"how-to/a.md", "olivares agent workspace add /srv/a \\\n  --name a \\\n  --dlp off\n", 0},
		{"how-to/a.md", "olivares agent workspace add /srv/a --dlp deny\n", 1},
		{"how-to/a.md", "olivares agent workspace add /srv/a --dlp deny\n\nPart of Olivares AI Engineer and Olivares AI Business. On Olivares AI Community, use `--dlp off`.\n", 0},
	} {
		if got := guideCommandGaps(c.name, c.page); len(got) != c.gaps {
			t.Errorf("%s %q: gaps %q, want %d", c.name, c.page, got, c.gaps)
		}
	}

	const root = "../../docs-site/src/content/docs"
	backups, folders := 0, 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(filepath.Ext(path), ".md") {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if strings.HasSuffix(name, "reference/cli.md") {
			return nil // generated: it gives each command's usage line, not a command to type
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		page := string(body)
		if strings.Contains(page, "sudo olivares dr backup") {
			backups++
		}
		folders += len(typedWorkspaceAdd.FindAllString(page, -1))
		for _, gap := range guideCommandGaps(name, page) {
			t.Errorf("%s %s", name, gap)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if backups == 0 || folders == 0 {
		t.Fatalf("found %d pages with a backup and %d folder registrations: the guides moved, or the test looks for the wrong words", backups, folders)
	}
}
