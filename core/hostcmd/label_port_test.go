// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// portRecord finds `semanage port …`, and the `port -a …` that `semanage import` reads.
var portRecord = regexp.MustCompile("(?:semanage\\s+port|(?:^|[\\s\"'`])port\\s+-)[^`|;&]*")

var (
	portChange = regexp.MustCompile(`^(?:-[am]\S*|--add|--modify)$`)
	portType   = regexp.MustCompile(`^(?:-[am]?t\S*|--type\S*)$`)
)

// uncheckedPortLabels is each command in line that gives a port a type without the look of LabelPort before it.
func uncheckedPortLabels(line string) []string {
	var found []string
	for _, at := range portRecord.FindAllStringIndex(line, -1) {
		words := strings.Fields(line[at[0]:at[1]])
		after := func(names ...string) string {
			i := slices.IndexFunc(words, func(w string) bool { return slices.Contains(names, w) })
			if i < 0 || i+1 >= len(words) {
				return ""
			}
			return words[i+1]
		}
		// Without both, a list, a deletion, or the name of the command in a sentence.
		if !slices.ContainsFunc(words, portChange.MatchString) || !slices.ContainsFunc(words, portType.MatchString) {
			continue
		}
		look, label, _ := strings.Cut(LabelPort(after("-t"), after("tcp")), " && sudo ")
		if !strings.HasSuffix(line[:at[0]], look+" && sudo ") || !strings.HasPrefix(line[at[0]:], label) {
			found = append(found, line[at[0]:at[1]])
		}
	}
	return found
}

func TestUncheckedPortLabelsKnowsTheCheckedCommand(t *testing.T) {
	checked := LabelPort("olivares_node_port_t", "2222")
	for line, want := range map[string]int{
		checked: 0,
		"Run: " + checked + " && sudo systemctl restart olivares":        0,
		"sudo semanage port -l | grep 2222":                              0,
		"On EL10 `semanage port -a` changes the label":                   0,
		"sudo semanage port -d -t olivares_node_port_t -p tcp 2222":      0,
		"sudo semanage port -a -t olivares_node_port_t -p tcp 2222":      1,
		"sudo semanage port -m -t olivares_node_port_t -p tcp 2222":      1,
		"sudo semanage port --add --type http_port_t --proto tcp 2222":   1,
		"semanage port -t olivares_node_port_t -p tcp -a <port>":         1,
		"sudo semanage  port\t-a  -t http_port_t -p tcp 2222":            1,
		"sudo semanage port -a --type=http_port_t -p tcp 2222":           1,
		"sudo semanage port -at http_port_t -p tcp 2222":                 1,
		"sudo semanage port -a -t ":                                      1, // a Go literal, cut before its type
		"port -a -t http_port_t -p tcp 2222":                             1, // a line of semanage import
		"echo 'port -m -t http_port_t -p tcp 2222' | semanage import":    1,
		"olivares serve --port -a -t x":                                  0,
		strings.Replace(checked, "port -a", "port -m", 1):                1,
		strings.Replace(checked, "p=2222", "p=2223", 1):                  1,
		checked + "; semanage port -m -t olivares_node_port_t -p tcp 22": 1,
	} {
		if got := uncheckedPortLabels(line); len(got) != want {
			t.Errorf("%q: found %q, want %d", line, got, want)
		}
	}
}

func TestTextLinesJoinsAContinuedCommand(t *testing.T) {
	found := map[int]string{}
	textLines("one\nsudo semanage port -a \\\n  -t http_port_t -p tcp 2222\nfour", func(number int, line string) { found[number] = line })
	if len(found) != 3 || found[1] != "one" || found[4] != "four" || len(uncheckedPortLabels(found[2])) != 1 {
		t.Errorf("lines %v", found)
	}
}

// No guide and no message gives a command that takes a port from its service: each looks first, with LabelPort.
func TestEveryPortLabelCommandLooksFirst(t *testing.T) {
	checked := 0
	read := shippedLines(t, []string{"semanage", "port -"}, func(path string, line int, text string) {
		checked += strings.Count(text, portFree)
		for _, command := range uncheckedPortLabels(text) {
			t.Errorf("%s:%d: %q can take the port from another service: use the command of hostcmd.LabelPort", path, line, command)
		}
	})
	// The guides hold the command in seven languages: a walk that finds none has not looked at them.
	if read == 0 || checked < 7 {
		t.Errorf("read %d files and found %d checked commands", read, checked)
	}
}
