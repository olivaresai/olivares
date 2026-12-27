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

// The one guide with the firewall of the host: every other guide gives the lines that its service adds to it.
const firewallGuide = "harden-linux-host-ssh-firewall-and-cis-baselines-for-olivares-ai.md"

var (
	nftFlush      = regexp.MustCompile(`^\s*(?:sudo )?(?:nft )?flush ruleset`)
	nftDeclare    = regexp.MustCompile(`^\s*add table (\w+ \w+)\s*$`)
	nftDelete     = regexp.MustCompile(`^\s*delete table (\w+ \w+)\s*$`)
	nftTable      = regexp.MustCompile(`^\s*table (\w+ [\w-]+) \{`)
	nftDrop       = regexp.MustCompile(`hook (\w+) priority [^;]*; policy drop`)
	nftNeighbor   = regexp.MustCompile(`^\s*icmpv6 type \{[^}]*nd-neighbor-solicit, nd-neighbor-advert[^}]*\} accept`)
	nftOther      = regexp.MustCompile(`nft (?:add|insert) rule inet filter\b`)
	nftService    = regexp.MustCompile(`systemctl (?:[\w-]+ )*?(?:enable|start|restart|reload)\b[^|;&` + "`" + `]*\bnftables\b`)
	nftUndo       = regexp.MustCompile(`systemd-run --collect --on-active=\S+ .*nft delete table inet (\w+)`)
	nftLoad       = regexp.MustCompile(`sudo nft -f /etc/nftables\.d/(\w+)\.nft`)
	nftSSH        = regexp.MustCompile(`^\s*(ip6?) saddr \$admin[46] tcp dport \$ssh_port accept`)
	nftName       = regexp.MustCompile("`inet (\\w+)`")
	nftGuideTexts = []string{"table inet", "table ip", "flush ruleset", "nftables", "nft -f", "nft add", "nft insert"}
)

// A guide's firewall leaves the host reachable and the rules of other programs in place. "flush ruleset", which
// nftables.service also runs when it stops, deletes the rules of Docker, firewalld and fail2ban. A second chain that drops
// what comes in closes SSH, or the port of the VPN, that only the first one accepts. A chain that drops the neighbor
// messages of IPv6 cuts the host off.
func TestAGuidesFirewallKeepsTheHostReachable(t *testing.T) {
	type guide struct {
		declared, deleted, undo string
		drops, ssh              int
		names                   []string
		neighbors, unlimited    bool
	}
	guides, removed, tables, units := map[string]*guide{}, map[string]bool{}, 0, 0
	shippedLines(t, nftGuideTexts, func(path string, line int, text string) {
		g := guides[path]
		if g == nil {
			g = &guide{}
			guides[path] = g
		}
		wrong := func(why string) { t.Errorf("%s:%d: %q %s", path, line, strings.TrimSpace(text), why) }
		if nftFlush.MatchString(text) {
			wrong("deletes the rules of Docker, firewalld and fail2ban: replace a table of our own")
		}
		if nftService.MatchString(text) {
			wrong("makes nftables.service delete every rule of the host when it stops: use olivares-nft@")
		}
		if nftOther.MatchString(text) {
			wrong("changes a table that is not ours")
		}
		if m := nftDeclare.FindStringSubmatch(text); m != nil {
			g.declared = m[1]
		}
		if m := nftDelete.FindStringSubmatch(text); m != nil {
			g.deleted = m[1]
		}
		if m := nftTable.FindStringSubmatch(text); m != nil && filepath.Ext(path) != ".go" {
			tables++
			g.names = append(g.names, m[1])
			if g.declared != m[1] || g.deleted != m[1] {
				wrong("adds every rule again when the file is loaded twice: declare and delete the table first")
			}
		}
		if m := nftDrop.FindStringSubmatch(text); m != nil && filepath.Ext(path) != ".go" {
			g.drops++
			if m[1] != "output" && (m[1] != "input" || filepath.Base(path) != firewallGuide) {
				wrong("is a second default-drop chain: give the lines to add to the table of " + firewallGuide)
			}
		}
		if nftSSH.MatchString(text) {
			g.ssh++
		}
		// The step that deletes the table of an earlier version is the one line that names several of them.
		if m := nftName.FindAllStringSubmatch(text, -1); len(m) > 3 && filepath.Base(path) == firewallGuide {
			for _, name := range m {
				removed["inet "+name[1]] = true
			}
		}
		if nftNeighbor.MatchString(text) {
			g.neighbors = true
		}
		if strings.TrimSpace(text) == "StartLimitIntervalSec=0" {
			g.unlimited = true
		}
		if strings.HasPrefix(strings.TrimSpace(text), "ExecStart=/usr/sbin/nft ") {
			units++
			if !g.unlimited {
				wrong("has a start limit: systemd refuses the start of the sixth restart in ten seconds, after the stop deleted the table")
			}
		}
		if m := nftUndo.FindStringSubmatch(text); m != nil {
			g.undo = m[1]
		}
		if m := nftLoad.FindStringSubmatch(text); m != nil && g.undo != m[1] {
			wrong("loads a table without a way back: delete it with systemd-run --on-active first")
		}
	})
	if len(removed) != 5 {
		t.Errorf("%s names %d tables of earlier versions to delete: %v", firewallGuide, len(removed), removed)
	}
	for path, g := range guides {
		for _, name := range g.names {
			if removed[name] {
				t.Errorf("%s: the table %q has the name of an earlier one: loading it removes the old rules at once, and the move deletes it", path, name)
			}
		}
		if filepath.Base(path) == firewallGuide && g.ssh != 2 {
			t.Errorf("%s: the table accepts SSH in %d lines, want IPv4 and IPv6", path, g.ssh)
		}
		if g.drops > 0 && !g.neighbors {
			t.Errorf("%s: a chain that drops by default does not accept the neighbor messages of IPv6 without a limit", path)
		}
	}
	if tables < 7 || units < 7 {
		t.Errorf("found %d firewall tables and %d units", tables, units)
	}
}
