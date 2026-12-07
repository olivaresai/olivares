// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The container route's backup and restore: one-off containers of the server's image on its
// data volume, as the image's own user. These tests read the commands the documents give.

// containerDRDocs are the documents that give the container's backup and restore: the
// how-to in every locale and INSTALL.md.
func containerDRDocs(t *testing.T) []string {
	t.Helper()
	docs, err := filepath.Glob("../../docs-site/src/content/docs/*/how-to/backup-and-restore.md")
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{"../../docs-site/src/content/docs/how-to/backup-and-restore.md", "../../INSTALL.md"}, docs...)
}

// containerDRCommands is every command of the fenced bash blocks of path that runs the
// image's olivares (`--entrypoint olivares "$img"`) or prepares for it, in order, each as
// the words a shell would give it.
func containerDRCommands(t *testing.T, path string) [][]string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	inSection := false
	for _, block := range regexp.MustCompile("(?s)```bash\n(.*?)```").FindAllStringSubmatch(string(body), -1) {
		text := block[1]
		// The section's blocks: the first prepares the directories the image's user owns, the
		// others run the image or put files where that user reads them.
		if strings.Contains(text, "/srv/olivares-dr") {
			inSection = true
		}
		if !inSection || !strings.Contains(text, "/srv/olivares-") {
			continue
		}
		for _, line := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
			if words := containerShellWords(line); len(words) > 0 {
				out = append(out, words)
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s gives no container backup or restore", path)
	}
	return out
}

// containerShellWords splits one command line as a shell would: blanks separate words,
// single and double quotes group them.
func containerShellWords(line string) []string {
	var words []string
	var cur strings.Builder
	var quote rune
	inWord := false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}

// TestContainerBackupAndRestoreAreDocumentedAndRunAsWritten: every document gives the same
// commands; each olivares command they run parses with this build's flags and names what
// it needs; the restore runs between `docker stop` and `docker start` with what replacing
// the new server takes; and the files are the image user's.
func TestContainerBackupAndRestoreAreDocumentedAndRunAsWritten(t *testing.T) {
	docs := containerDRDocs(t)
	want := containerDRCommands(t, docs[0])
	join := func(cmds [][]string) string {
		var lines []string
		for _, c := range cmds {
			lines = append(lines, strings.Join(c, " "))
		}
		return strings.Join(lines, "\n")
	}
	for _, doc := range docs[1:] {
		if got := containerDRCommands(t, doc); join(got) != join(want) {
			t.Errorf("%s gives other container commands than the English how-to:\n%s\nwant:\n%s", doc, join(got), join(want))
		}
	}

	ran := map[string][]string{}
	stopped, started := -1, -1
	for i, words := range want {
		switch strings.Join(words, " ") {
		case "docker stop olivares":
			stopped = i
		case "docker start olivares":
			started = i
		}
		at := slices.Index(words, "$img")
		if len(words) < 2 || words[0] != "docker" || words[1] != "run" || at < 0 {
			continue
		}
		if !slices.Contains(words, "--rm") || !slices.Contains(words, "--entrypoint") {
			t.Errorf("a one-off container is run without --rm or the olivares entrypoint: %q", words)
		}
		args := words[at+1:]
		if len(args) < 2 || args[0] != "dr" {
			t.Errorf("the image runs something other than olivares dr: %q", args)
			continue
		}
		sub := newDRCmd()
		cmd, rest, err := sub.Find(args[1:])
		if err != nil || cmd == sub {
			t.Errorf("olivares dr %s is no command of this build: %v", args[1], err)
			continue
		}
		if err := cmd.ParseFlags(rest); err != nil {
			t.Errorf("olivares dr %s does not take the documented flags: %v (%q)", args[1], err, rest)
		}
		ran[args[1]] = rest
		if args[1] == "restore" && (stopped < 0 || stopped > i) {
			t.Errorf("the restore runs before `docker stop olivares`")
		}
	}
	for _, sub := range []string{"backup", "verify", "restore"} {
		if ran[sub] == nil {
			t.Errorf("the documents run no olivares dr %s in a container", sub)
		}
	}
	for _, flag := range []string{"--force", "--operator", "--reason", "--in", "--data-dir", "--passphrase-file"} {
		if !slices.Contains(ran["restore"], flag) {
			t.Errorf("the container restore lacks %s, which restoring over the new server takes", flag)
		}
	}
	if started < 0 || started < stopped {
		t.Errorf("the container restore does not start the server again after it")
	}

	// The directories and files belong to the user the image runs as, and the volume is the
	// one INSTALL.md's docker run mounts.
	for _, name := range []string{"../../Dockerfile", "../../packaging/container/Dockerfile.release"} {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "\nUSER 65532:65532\n") {
			t.Errorf("%s no longer runs as 65532:65532; the documents give the files to that user", name)
		}
	}
	installDoc, err := os.ReadFile("../../INSTALL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(installDoc), "-v olivares-data:/var/lib/olivares") {
		t.Errorf("INSTALL.md's docker run no longer mounts olivares-data at /var/lib/olivares, the volume the documents back up")
	}
	owned := 0
	for _, words := range want {
		if len(words) > 1 && words[0] == "sudo" && words[1] == "install" {
			if !strings.Contains(strings.Join(words, " "), "-o 65532 -g 65532") {
				t.Errorf("%q does not give the image's user what it reads", words)
			}
			owned++
		}
	}
	if owned == 0 {
		t.Errorf("the documents give no directory or file to the image's user")
	}
}
