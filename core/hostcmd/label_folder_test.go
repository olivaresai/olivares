// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestAFolderOfAnotherServiceIsNotFree(t *testing.T) {
	for seType, want := range map[string]bool{
		"var_t": true, "default_t": true, "mnt_t": true, "usr_t": true, "nfs_t": true, "user_home_t": true,
		"httpd_sys_content_t": false, "samba_share_t": false, "container_file_t": false, "mysqld_db_t": false,
		"etc_t": false, "var_lib_t": false, "user_home_dir_t": false, "my_var_t": false, "": false,
	} {
		if got := FolderFree("/srv/team", seType); got != want {
			t.Errorf("FolderFree(/srv/team, %q) = %t, want %t", seType, got, want)
		}
	}
}

// /srv, /opt and /usr have a free type, and a command that labels one of them relabels the folders of every program.
func TestAFolderThatHoldsEveryProgramsFoldersIsNotFree(t *testing.T) {
	for path, want := range map[string]bool{
		"/": false, "/etc": false, "/home": false, "/opt": false, "/srv": false, "/usr": false, "/usr/local": false, "/var": false,
		"/srv/": false, "/srv/team/..": false, "//usr//": false, "/tmp": false, "/mnt": false,
		"/var/lib": false, "/var/log": false, "/var/cache": false, "/var/opt": false, "/root": false, "/boot": false, "/run": false,
		"/usr/share": false, "/usr/local/share": false, "/var/lib/repos": true, "/var/opt/repos": true, "/usr/local/share/repos": true,
		"/srv/team": true, "/opt/repos": true, "/usr/local/repos": true, "/home/ana/repo": true, "/repos": true, "/srvice": true,
	} {
		if got := FolderFree(path, "var_t"); got != want {
			t.Errorf("FolderFree(%q, var_t) = %t, want %t", path, got, want)
		}
	}
}

var (
	folderRecord = regexp.MustCompile("semanage\\s+fcontext\\s[^`|;&]*")
	folderChange = regexp.MustCompile(`\s(?:-[am]\S*|--add|--modify)\s.*/`)
	// folderLook is what stands before a command that labels a folder: it stops at a folder that another service has.
	folderLook = regexp.MustCompile(`sudo stat -c %C (\S+) \| awk -F: '\$3 !~ /\^\(` + regexp.QuoteMeta(freeFolderTypes) +
		`\|olivares_(?:workspace|model_server_var_lib|\(tool_home\|var_lib\|workspace\))_t\)\$/ \{print; n=1\} END \{exit \(n \|\| !NR\)\}' && sudo $`)
)

// uncheckedFolderLabels is each command in line that gives a folder a type, or the types of another folder, without a look
// at the label the folder has.
func uncheckedFolderLabels(line string) []string {
	var found []string
	for _, at := range folderRecord.FindAllStringIndex(line, -1) {
		command := line[at[0]:at[1]]
		if !folderChange.MatchString(command) { // a list, or the name of the command in a sentence
			continue
		}
		look := folderLook.FindStringSubmatch(line[:at[0]])
		if look == nil || SystemFolder(strings.Trim(look[1], `'"`)) || !strings.Contains(command, look[1]) || !strings.HasPrefix(line[at[1]:], "&& sudo restorecon -RF "+look[1]) {
			found = append(found, command)
		}
	}
	return found
}

func TestUncheckedFolderLabelsKnowsTheCheckedCommand(t *testing.T) {
	const checked = "sudo stat -c %C /srv/team | awk -F: '$3 !~ /^(" + freeFolderTypes + "|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}'" +
		" && sudo semanage fcontext -a -t olivares_workspace_t '/srv/team(/.*)?' && sudo restorecon -RF /srv/team"
	for line, want := range map[string]int{
		checked: 0,
		"sudo semanage fcontext -l | grep olivares":                                        0,
		"label it with `semanage fcontext -a -t olivares_workspace_t` as shown above":      0,
		"sudo semanage fcontext -a -t olivares_workspace_t '/srv/team(/.*)?'":              1,
		"sudo semanage  fcontext --modify --type olivares_workspace_t '/srv/team(/.*)?'":   1,
		"sudo semanage fcontext -a -e /var/lib/olivares/named-homes /srv/team":             1,
		strings.Replace(checked, "%C /srv/team", "%C /srv/other", 1):                       1,
		strings.ReplaceAll(checked, "/srv/team", "/srv"):                                   1,
		strings.Replace(checked, "|usr|", "|usr|httpd_sys_content|", 1):                    1,
		strings.Replace(checked, "restorecon -RF /srv/team", "restorecon -RF /srv/web", 1): 1,
	} {
		if got := uncheckedFolderLabels(line); len(got) != want {
			t.Errorf("%q: found %q, want %d", line, got, want)
		}
	}
}

// No guide gives a command that takes a folder from its service. A message of the program is made after it read the label,
// with FolderFree, so the Go sources are not read here.
func TestEveryFolderLabelCommandOfAGuideLooksFirst(t *testing.T) {
	checked := 0
	shippedLines(t, []string{"semanage"}, func(path string, line int, text string) {
		if filepath.Ext(path) == ".go" || path == "../../CHANGELOG.md" { // what a dated release printed stays as it was
			return
		}
		checked += strings.Count(text, freeFolderTypes)
		for _, command := range uncheckedFolderLabels(text) {
			t.Errorf("%s:%d: %q can take the folder from another service: look at its label first, as INSTALL.md does", path, line, command)
		}
	})
	// The guides hold the command in seven languages: a walk that finds none has not looked at them.
	if checked < 7 {
		t.Errorf("found %d checked commands", checked)
	}
}
