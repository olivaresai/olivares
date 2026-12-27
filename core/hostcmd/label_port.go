// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

// portFree is the awk program, quoted for a shell, that reads `semanage port -l`: it prints the record that holds port p
// of protocol t and fails, and it fails when there is no list to read. The reserved and ephemeral types are the names of
// whole ranges, not of a service.
const portFree = `'$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}'`

// LabelPort is the command that gives a free TCP port an SELinux type. On Enterprise Linux 10 `semanage port -a` changes
// the label of a port that already has one and exits 0, which takes the port from its service: labeling port 22 takes it
// from sshd. So the command looks first, in ranges too, and stops at a port that another service has. port is a number:
// the caller has checked it.
func LabelPort(seType, port string) string {
	return "sudo semanage port -l | awk -v p=" + port + " -v t=tcp " + portFree +
		" && sudo semanage port -a -t " + seType + " -p tcp " + port
}
