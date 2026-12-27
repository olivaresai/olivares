// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// channeloff.go holds the one rule for an entitled channel that no longer answers: the operating system's updates never
// fail because of it, and its file says why. A license that is over turns the channel off (TurnChannelOff); a channel
// that was only not renewed stays on and is one dnf may skip (LetDNFSkipChannel). Both change the options of the file
// that is there and leave its addresses, its credential, its mode and its other lines as they are; the next successful
// refresh or activation writes the file whole, which turns the channel on again.

// channelOffNote starts the comment line that says why a channel is off. It is the file's first line, so a person who
// opens the file reads it before anything else.
const channelOffNote = "# This channel is off: "

// TurnChannelOff turns off every repository in the channel file at path (APTSources, DNFRepo or ZypperRepo) for its
// package manager and writes reason, on one line and without a channel context, as the file's first line. The reason ends
// with what turns the channel on again, which only the caller knows: a renewal, an activation or a new license. It
// reports whether it changed the file. A file that is not there, or that declares no repository, is nothing to turn off;
// a file already off for the same reason is not rewritten.
func TurnChannelOff(manager, path, reason string) (bool, error) {
	var off func([]byte) []byte
	switch manager {
	case ManagerDNF, ManagerZypper:
		off = func(data []byte) []byte { return setRepoOption(data, "enabled", "0") }
	case ManagerAPT:
		off = disableSources
	default:
		return false, fmt.Errorf("entitledrepo: no private channel for the package manager %q", manager)
	}
	return editChannelFile(path, func(data []byte) []byte {
		if first, rest, _ := bytes.Cut(data, []byte("\n")); bytes.HasPrefix(first, []byte(channelOffNote)) {
			data = rest
		}
		next := off(data)
		if next == nil {
			return nil
		}
		return append([]byte(channelOffNote+channelOffReason(reason)+"\n"), next...)
	})
}

// channelOffReason is reason on one line, without a channel context or a control character. A long one loses its middle:
// it starts with why the channel is off and ends with what turns it on again.
func channelOffReason(reason string) string {
	line := redactedLine(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, reason))
	if len(line) <= reasonLimit {
		return line
	}
	const end = reasonLimit / 2
	return strings.ToValidUTF8(line[:reasonLimit-end], "") + "…" + strings.ToValidUTF8(line[len(line)-end:], "")
}

// LetDNFSkipChannel makes every repository in the dnf channel file at path one that dnf skips while it cannot read it
// (skip_if_unavailable=1), and reports whether it changed the file. Every file this package renders says so already; the
// one Server 1.0.0 wrote does not, and with it every dnf command fails once its credential lapses.
func LetDNFSkipChannel(path string) (bool, error) {
	return editChannelFile(path, func(data []byte) []byte { return setRepoOption(data, "skip_if_unavailable", "1") })
}

// editChannelFile replaces the file at path with what edit returns for it, keeping its mode. edit returns nil for a file
// that declares no repository.
func editChannelFile(path string, edit func([]byte) []byte) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("entitledrepo: inspect the channel file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("entitledrepo: %s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("entitledrepo: read the channel file: %w", err)
	}
	next := edit(data)
	if next == nil || bytes.Equal(next, data) {
		return false, nil
	}
	if err := Replace(filepath.Dir(path), filepath.Base(path), next, info.Mode().Perm(), -1, -1); err != nil {
		return false, err
	}
	return true, nil
}

// repoSection is a section header of a dnf or zypper repository file.
var repoSection = regexp.MustCompile(`^\[[^\]]+\]`)

// setRepoOption sets key to value in every section of a dnf or zypper repository file: each line that sets it is
// rewritten, and a section without one gets it below its header. A file with no section returns nil.
func setRepoOption(data []byte, key, value string) []byte {
	option := regexp.MustCompile(`^` + regexp.QuoteMeta(key) + `[ \t]*=`)
	line := key + "=" + value + "\n"
	var out strings.Builder
	var section strings.Builder // the current section below its header
	sections, set := 0, false
	flush := func() {
		if sections > 0 && !set {
			out.WriteString(line)
		}
		out.WriteString(section.String())
		section.Reset()
		set = false
	}
	for _, l := range strings.SplitAfter(string(data), "\n") {
		switch {
		case repoSection.MatchString(l):
			flush()
			sections++
			out.WriteString(strings.TrimRight(l, "\r\n") + "\n")
		case sections > 0 && option.MatchString(l):
			section.WriteString(line)
			set = true
		default:
			section.WriteString(l)
		}
	}
	flush()
	if sections == 0 {
		return nil
	}
	return []byte(out.String())
}

// aptEnabled is the deb822 field that turns a source on or off; field names are read in any case.
var aptEnabled = regexp.MustCompile(`(?i)^enabled[ \t]*:`)

// disableSources sets `Enabled: no` in every stanza of a deb822 sources file. A file with no stanza returns nil.
func disableSources(data []byte) []byte {
	const line = "Enabled: no\n"
	var out strings.Builder
	stanzas, inside := 0, false
	for _, l := range strings.SplitAfter(string(data), "\n") {
		switch {
		case strings.TrimSpace(l) == "":
			inside = false
		case strings.HasPrefix(l, "#"):
		case !inside:
			inside = true
			stanzas++
			out.WriteString(line)
		}
		if inside && aptEnabled.MatchString(l) {
			continue
		}
		out.WriteString(l)
	}
	if stanzas == 0 {
		return nil
	}
	return []byte(out.String())
}
