// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// automatic_updates.go answers one question for `olivares doctor` and the console's Health page: does
// this server take Olivares AI releases by itself? It reads the settings and the timer of the package
// manager's own tool as that tool reads them, asks nothing over the network and changes nothing. Yes
// needs every condition read; one that cannot be read is Unknown, never a guess.

const updatesGuide = "https://docs.olivares.ai/how-to/install-from-packages/"

// packageSigner is the fingerprint of the key that signs the package repositories
// (packaging/repositories/production-key-descriptor.json), as rpm writes it.
const packageSigner = "ae27b5b818c9bcfe485b4d8b155e5ec6550a6ef8"

// notTaken is why a server does not take releases by itself, and the command that changes that ("" is
// the one that turns the tool on). Any other error of a tool's reader is something it could not read.
type notTaken struct{ reason, command string }

func (n notTaken) Error() string { return n.reason }

// updateHost is the host that is read: its files under root, and the local programs that run asks.
type updateHost struct {
	root string
	run  func(prog string, args ...string) (out string, exit int, err error)
	now  func() time.Time
}

// updateRepo is the repository an Olivares AI package comes from, and the suite that carries its releases.
type updateRepo struct{ pkg, host, suite string }

// updateRepoOf is the repository of the package pkg, or of this build's package when "" (it could not be read).
func updateRepoOf(pkg string) updateRepo {
	if pkg == editionswitch.PaidPackage || pkg == "" && thisEdition.name != "community" {
		return updateRepo{pkg, "licenses.olivares.ai", "entitled-stable"}
	}
	return updateRepo{pkg, "packages.olivares.ai", "stable"}
}

// updateTool is what installs updates by itself on one kind of system. read returns when it runs next, or why
// it takes no release of repo.
type updateTool struct {
	name, command string
	read          func(h updateHost, repo updateRepo) (nextRun string, err error)
}

// automaticUpdates is the answer for the installation whose program is binary.
func automaticUpdates(binary string) api.AutomaticUpdates {
	no := func(reason, command string) api.AutomaticUpdates {
		return api.AutomaticUpdates{Answer: api.AutomaticUpdatesNo, Reason: reason, Command: command}
	}
	switch {
	case inPod():
		return no("A pod runs the image its manifest names: set the image of the new version there and let it roll.", "")
	case inContainer():
		return no("A container keeps the image it was started from: pull the image of the new version and recreate the container on the same data volume.",
			"docker pull docker.io/olivaresai/olivares:<version>")
	case isApplianceInstall():
		command := "sudo dnf upgrade"
		if thisEdition.name != "community" {
			command = "sudo systemctl start olivares-appliance-update.service"
		}
		return no("The nightly updates of Olivares AI Server leave Olivares AI out, so that an administrator chooses when it restarts.", command)
	}
	h := updateHost{now: time.Now, run: func(prog string, args ...string) (string, int, error) {
		file := findPackageManager(prog)
		if file == "" {
			return "", -1, errors.New("it is not on this host")
		}
		return runPackageQuery(file, args)
	}}
	return h.answer(binary, packageOwnerOf(binary))
}

// automaticUpdatesNotKnownYet is the answer of an engine that has not read its host yet.
const automaticUpdatesNotKnownYet = "This server is reading how its package is updated. The answer is not known yet."

// engineAutomaticUpdates is automaticUpdates for this engine, as of the last time it read its host. A question
// answers at once and, when that is more than a minute ago, reads the host again in the background: a tool of the
// host that is slow or does not answer never holds the health summary, which asks here. `olivares serve` asks once
// as it starts, so that the first page already finds the answer.
func engineAutomaticUpdates() func() api.AutomaticUpdates {
	var mu sync.Mutex
	last := api.AutomaticUpdates{Answer: api.AutomaticUpdatesUnknown, Reason: automaticUpdatesNotKnownYet}
	var read time.Time
	reading := false
	return func() api.AutomaticUpdates {
		mu.Lock()
		defer mu.Unlock()
		if !reading && time.Since(read) > time.Minute {
			reading = true
			go func() {
				now := readAutomaticUpdates()
				mu.Lock()
				defer mu.Unlock()
				last, read, reading = now, time.Now(), false
			}()
		}
		return last
	}
}

// readAutomaticUpdates reads the host for the program of this process.
func readAutomaticUpdates() (answer api.AutomaticUpdates) {
	// Outside a request's own recovery: a panic here would end the engine.
	defer func() {
		if p := recover(); p != nil {
			slog.Error("reading how this host updates its packages panicked", "panic", p, "stack", string(debug.Stack()))
			answer = api.AutomaticUpdates{Answer: api.AutomaticUpdatesUnknown, Reason: "Reading how this host updates its packages failed. The log of the server says why."}
		}
	}()
	exe, err := os.Executable()
	if err != nil {
		return api.AutomaticUpdates{Answer: api.AutomaticUpdatesUnknown, Reason: "This process cannot read its own path: " + err.Error() + "."}
	}
	return automaticUpdates(strings.TrimSuffix(exe, " (deleted)"))
}

func (h updateHost) answer(binary string, own pkgOwnership) api.AutomaticUpdates {
	repo := updateRepoOf(own.Package)
	tool := h.updateTool(own.Manager, repo)
	unknown := func(why string) api.AutomaticUpdates {
		return api.AutomaticUpdates{Answer: api.AutomaticUpdatesUnknown, Reason: why, Command: tool.command}
	}
	if own.Unknown != "" {
		return unknown("Which package installed Olivares AI could not be read: " + own.Unknown + ". On the server, `sudo olivares doctor` reads it.")
	}
	if !own.Owned() {
		tool = upgradeTimer(binary)
	}
	next, err := tool.read(h, repo)
	var no notTaken
	switch {
	case err == nil:
		return api.AutomaticUpdates{Answer: api.AutomaticUpdatesYes, Tool: tool.name, NextRun: next,
			Reason: tool.name + " installs each new release by itself, and the service restarts then."}
	case !errors.As(err, &no):
		return unknown("A setting of " + tool.name + " could not be read: " + err.Error() + ".")
	case own.Owned():
		if manager := h.otherManager(); manager != "" {
			return unknown(manager + " also manages this host, and whether it installs releases of Olivares AI could not be read. " + no.reason)
		}
	}
	if no.command == "" {
		no.command = tool.command
	}
	return api.AutomaticUpdates{Answer: api.AutomaticUpdatesNo, Reason: no.reason, Command: no.command}
}

// updateTool is the tool of the system whose package manager is manager; "" asks the host's files which it is.
func (h updateHost) updateTool(manager string, repo updateRepo) updateTool {
	const importKey = "sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && "
	system, _ := h.read("/etc/os-release")
	id := shellValue(system, "ID")
	switch {
	case manager == "dpkg" || manager == "" && h.has("/usr/bin/dpkg-query"):
		return updateTool{"unattended-upgrades", `sudo apt-get install -y unattended-upgrades && printf '%s\n' 'APT::Periodic::Enable "1";' ` +
			`'APT::Periodic::Update-Package-Lists "1";' 'APT::Periodic::Unattended-Upgrade "1";' ` +
			`'Unattended-Upgrade::Origins-Pattern { "origin=Olivares AI,suite=` + repo.suite + `,site=` + repo.host + `"; };' ` +
			`| sudo tee -a /etc/apt/apt.conf.d/52olivares && sudo systemctl enable --now apt-daily.timer apt-daily-upgrade.timer`,
			updateHost.unattendedUpgrades}
	case manager == "apk" || manager == "" && h.has("/etc/alpine-release"):
		return updateTool{"apk-cron", "apk add apk-cron && rc-update add crond default && rc-service crond start", updateHost.apkCron}
	case manager == "pacman" || manager == "" && h.has("/usr/bin/pacman"):
		return updateTool{"pacman", "", func(updateHost, updateRepo) (string, error) {
			return "", notTaken{reason: "pacman installs nothing by itself: upgrade the package yourself, then restart the service."}
		}}
	case id == "fedora":
		dnf5 := dnfTool{timers: []string{"dnf5-automatic.timer", "dnf-automatic.timer"},
			config: []string{"/usr/share/dnf5/dnf5-plugins/automatic.conf", "/usr/share/dnf5/dnf5-plugins/automatic.conf.d/*.conf",
				"/etc/dnf/dnf5-plugins/automatic.conf", "/etc/dnf/automatic.conf", "/etc/dnf/automatic.conf.d/*.conf"}}
		command := importKey + "sudo dnf install -y dnf5-plugin-automatic && "
		if !h.has("/etc/dnf/automatic.conf") {
			command += `printf '[commands]\napply_updates = yes\n' | sudo tee /etc/dnf/automatic.conf && `
		}
		return updateTool{"dnf5-automatic", command + "sudo systemctl enable --now dnf5-automatic.timer", dnf5.read}
	case id == "sles" || strings.Contains(shellValue(system, "ID_LIKE"), "suse"):
		return updateTool{"os-update", importKey + "sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer", updateHost.osUpdate}
	}
	dnf := dnfTool{timers: []string{"dnf-automatic-install.timer", "dnf-automatic.timer"}, config: []string{"/etc/dnf/automatic.conf"}}
	return updateTool{"dnf-automatic", importKey + "sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer", dnf.read}
}

// hostManagers are programs that install packages by rules of their own, and a file each has on a host it manages.
var hostManagers = []struct{ name, file string }{
	{"Puppet", "/etc/puppetlabs/puppet/puppet.conf"}, {"Puppet", "/etc/puppet/puppet.conf"}, {"Chef", "/etc/chef/client.rb"},
	{"Salt", "/etc/salt/minion"}, {"CFEngine", "/var/cfengine/inputs"}, {"Landscape", "/etc/landscape/client.conf"},
	{"rpm-ostree", "/run/ostree-booted"}, {"transactional-update", "/usr/sbin/transactional-update"},
}

func (h updateHost) otherManager() string {
	for _, m := range hostManagers {
		if h.has(m.file) {
			return m.name
		}
	}
	return ""
}

// noRepository is a host whose package manager has no enabled source of repo.
func noRepository(repo updateRepo) error {
	return notTaken{reason: repo.host + " is not an enabled package source of this host, so the package manager finds no new release there. " +
		"Add it first: " + updatesGuide + "#from-the-package-repository-apt-dnf-and-apk"}
}

// unattendedUpgrades reads Debian's and Ubuntu's tool: apt.systemd.daily refreshes the lists on one timer and runs
// unattended-upgrade on the other, and that one installs only from the origins it is given.
func (h updateHost) unattendedUpgrades(repo updateRepo) (string, error) {
	if !h.has("/usr/bin/unattended-upgrade") {
		return "", notTaken{reason: "unattended-upgrades is not installed."}
	}
	out, err := h.ask("apt-config", "dump")
	if err != nil {
		return "", err
	}
	conf, err := parseAPTConfig(out)
	if err != nil {
		return "", err
	}
	for _, setting := range []struct{ name, unset string }{
		{"APT::Periodic::Enable", "1"}, {"APT::Periodic::Update-Package-Lists", "0"}, {"APT::Periodic::Unattended-Upgrade", "0"},
	} {
		if value := conf.value(setting.name, setting.unset); value == "0" {
			return "", notTaken{reason: "unattended-upgrades is off: " + setting.name + " is 0 in apt's configuration."}
		}
	}
	if _, err := h.timer("apt-daily.timer"); err != nil {
		return "", err
	}
	next, err := h.timer("apt-daily-upgrade.timer")
	if err != nil {
		return "", err
	}
	if taken, err := h.aptSource(repo); err != nil {
		return "", err
	} else if !taken {
		return "", noRepository(repo)
	}
	release, err := h.aptRelease(repo)
	if err != nil {
		return "", err
	}
	if allowed, err := conf.allowsOrigin(release); err != nil {
		return "", err
	} else if !allowed {
		return "", notTaken{reason: "unattended-upgrades is on, but " + repo.host + " is not among the origins it installs from."}
	}
	if err := conf.leavesOut(repo.pkg); err != nil {
		return "", err
	}
	want, err := h.ask("dpkg-query", "-W", "-f=${db:Status-Want}", repo.pkg)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(want) == "hold" {
		return "", notTaken{"The package " + repo.pkg + " is held.", "sudo apt-mark unhold " + repo.pkg}
	}
	preferences, err := h.files("/etc/apt/preferences", "/etc/apt/preferences.d/*")
	if err != nil {
		return "", err
	}
	// apt reads the names without an extension or with .pref.
	preferences = slices.DeleteFunc(preferences, func(f hostFile) bool { ext := path.Ext(f.path); return ext != "" && ext != ".pref" })
	if err := aptPin(joined(preferences), repo.pkg, release); err != nil {
		return "", err
	}
	if len(conf.list("Unattended-Upgrade::Update-Days")) > 0 {
		next = "" // the timer runs every day, and the tool installs only on some of them
	}
	return next, nil
}

// aptOptions are the options of a one-line apt source, between its type and its address.
var aptOptions = regexp.MustCompile(`\[[^]]*\]`)

// aptSource reports whether an enabled apt source is repo.
func (h updateHost) aptSource(repo updateRepo) (bool, error) {
	lines, err := h.read("/etc/apt/sources.list", "/etc/apt/sources.list.d/*.list")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(lines, "\n") {
		f := strings.Fields(aptOptions.ReplaceAllString(line, " "))
		if len(f) > 2 && f[0] == "deb" && urlHost(f[1]) == repo.host && f[2] == repo.suite {
			return true, nil
		}
	}
	body, err := h.read("/etc/apt/sources.list.d/*.sources")
	if err != nil {
		return false, err
	}
	for _, s := range stanzas(body) {
		off := slices.Contains([]string{"no", "false", "without", "off", "disable", "0"}, strings.ToLower(s["enabled"]))
		if !off && slices.Contains(strings.Fields(s["types"]), "deb") && slices.Contains(strings.Fields(s["suites"]), repo.suite) &&
			slices.ContainsFunc(strings.Fields(s["uris"]), func(uri string) bool { return urlHost(uri) == repo.host }) {
			return true, nil
		}
	}
	return false, nil
}

// aptRelease is what the repository says of itself in the Release file apt keeps, under the names an origin pattern
// and a pin use.
func (h updateHost) aptRelease(repo updateRepo) (map[string]string, error) {
	lists := "/var/lib/apt/lists/" + repo.host + "_*_dists_" + repo.suite + "_"
	body, err := h.read(lists+"InRelease", lists+"Release")
	if err != nil {
		return nil, err
	}
	for _, s := range stanzas(body) {
		if s["origin"] != "" {
			return map[string]string{"origin": s["origin"], "label": s["label"], "suite": s["suite"], "codename": s["codename"],
				"component": "main", "site": repo.host}, nil
		}
	}
	return nil, errors.New("apt has not read the repository " + repo.host + " yet (sudo apt-get update)")
}

// aptConfig is what `apt-config dump` prints: each name in lower case, a list's items under its name and "::".
type aptConfig [][2]string

func parseAPTConfig(dump string) (aptConfig, error) {
	var conf aptConfig
	for _, line := range strings.Split(dump, "\n") {
		if strings.HasPrefix(line, "W: ") || strings.HasPrefix(line, "E: ") {
			return nil, errors.New(line) // a file apt could not read may say otherwise
		}
		if name, value, ok := strings.Cut(line, ` "`); ok {
			conf = append(conf, [2]string{strings.ToLower(name), strings.TrimSuffix(value, `";`)})
		}
	}
	return conf, nil
}

func (c aptConfig) value(name, unset string) string {
	for _, e := range slices.Backward(c) {
		if e[0] == strings.ToLower(name) && e[1] != "" {
			return e[1]
		}
	}
	return unset
}

func (c aptConfig) list(name string) []string {
	var values []string
	for _, e := range c {
		if item, ok := strings.CutPrefix(e[0], strings.ToLower(name)+"::"); ok && !strings.Contains(item, "::") && e[1] != "" {
			values = append(values, e[1])
		}
	}
	return values
}

// allowsOrigin reports whether unattended-upgrade installs from release: every part of one pattern matches it
// (get_allowed_origins and match_whitelist_string of unattended-upgrade). A ${variable} names the distribution's own
// origin, which no part of ours equals.
func (c aptConfig) allowsOrigin(release map[string]string) (bool, error) {
	patterns := c.list("Unattended-Upgrade::Origins-Pattern")
	for _, s := range c.list("Unattended-Upgrade::Allowed-Origins") {
		id, suite, ok := strings.Cut(s, ":")
		if f := strings.Fields(s); !ok && len(f) == 2 {
			id, suite, ok = f[0], f[1], true
		}
		if !ok {
			return false, fmt.Errorf("the entry %q of Unattended-Upgrade::Allowed-Origins names no suite", s)
		}
		patterns = append(patterns, "origin="+id+",suite="+suite)
	}
	allowed := false
	for _, pattern := range patterns {
		match, err := releaseMatches(pattern, release)
		if err != nil {
			return false, err // the tool stops at such a pattern too
		}
		allowed = allowed || match
	}
	return allowed, nil
}

// releaseKeys are the short names of a Release file's fields in an origin pattern and in a pin.
var releaseKeys = map[string]string{"o": "origin", "l": "label", "a": "suite", "archive": "suite", "n": "codename", "c": "component"}

// releaseMatches reports whether every key=value of pattern, values being shell patterns, is one of release.
func releaseMatches(pattern string, release map[string]string) (bool, error) {
	match := true
	for _, part := range strings.Split(pattern, ",") {
		key, want, ok := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		if long := releaseKeys[key]; long != "" {
			key = long
		}
		have, known := release[key]
		same, err := path.Match(strings.ReplaceAll(strings.TrimSpace(want), "[!", "[^"), have)
		if !ok || !known || err != nil {
			return false, fmt.Errorf("the origin %q has a part this program does not know", pattern)
		}
		match = match && same
	}
	return match, nil
}

// leavesOut is the reason unattended-upgrade skips pkg by name, nil when it does not. It matches its regular
// expressions from the start of the name.
func (c aptConfig) leavesOut(pkg string) error {
	matches := func(expressions []string) (bool, error) {
		for _, s := range expressions {
			re, err := regexp.Compile("^(?:" + s + ")")
			if err != nil {
				return false, err
			}
			if re.MatchString(pkg) {
				return true, nil
			}
		}
		return false, nil
	}
	const find = "grep -rn 'Unattended-Upgrade::Package-' /etc/apt/apt.conf /etc/apt/apt.conf.d"
	if out, err := matches(c.list("Unattended-Upgrade::Package-Blacklist")); err != nil {
		return err
	} else if out {
		return notTaken{"unattended-upgrades is on, but Unattended-Upgrade::Package-Blacklist leaves " + pkg + " out: remove that entry.", find}
	}
	only := c.list("Unattended-Upgrade::Package-Whitelist")
	if in, err := matches(only); err != nil {
		return err
	} else if len(only) > 0 && !in {
		return notTaken{"unattended-upgrades is on, but Unattended-Upgrade::Package-Whitelist does not name " + pkg + ": add it.", find}
	}
	return nil
}

// aptPin is the reason apt's preferences keep pkg on its version, nil when they do not. As in apt_preferences(5), the
// first record that names the package decides, else the first for every package; a new release needs at least the
// priority 100 of an installed one.
func aptPin(preferences, pkg string, release map[string]string) error {
	pinned := notTaken{"The package " + pkg + " is pinned in apt's preferences: remove that record.",
		"grep -rn -A2 '^Package:' /etc/apt/preferences /etc/apt/preferences.d"}
	named, every := "", ""
	for _, s := range stanzas(preferences) {
		names, all := false, false
		for _, name := range strings.Fields(s["package"]) {
			switch same, err := path.Match(name, pkg); {
			case name == "*":
				all = true
			case err != nil || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "src:"):
				return fmt.Errorf("apt's preferences name the packages %q", name)
			default:
				names = names || same
			}
		}
		if !names && !all {
			continue
		}
		kind, value, _ := strings.Cut(s["pin"], " ")
		match := false
		switch kind {
		case "version":
			if names {
				return pinned
			}
			return errors.New("apt's preferences pin every package by its version")
		case "origin":
			match, _ = path.Match(strings.Trim(strings.TrimSpace(value), `"`), release["site"])
		case "release":
			var err error
			if match, err = releaseMatches(value, release); err != nil {
				return err
			}
		default:
			return fmt.Errorf("apt's preferences have the pin %q", s["pin"])
		}
		if match && names && named == "" {
			named = s["pin-priority"]
		} else if match && all && every == "" {
			every = s["pin-priority"]
		}
	}
	if named == "" {
		named = every
	}
	if named == "" {
		return nil
	}
	if priority, err := strconv.Atoi(named); err != nil {
		return fmt.Errorf("apt's preferences have the priority %q", named)
	} else if priority < 100 {
		return pinned
	}
	return nil
}

// dnfTool is dnf-automatic of DNF 4 or DNF 5: the timers that can install, and its settings, the last one read winning.
type dnfTool struct{ timers, config []string }

func (d dnfTool) read(h updateHost, repo updateRepo) (string, error) {
	next, service, err := "", "", error(nil)
	for _, timer := range d.timers {
		var off notTaken
		next, err = h.timer(timer)
		if err == nil {
			service = strings.TrimSuffix(timer, ".timer") + ".service"
			break
		}
		if !errors.As(err, &off) {
			return "", err
		}
	}
	if service == "" {
		return "", notTaken{reason: "The timer that installs updates, " + d.timers[0] + ", is not installed or is off."}
	}
	args, err := h.serviceCommand(service)
	if err != nil {
		return "", err
	}
	config, file := d.config, "/etc/dnf/automatic.conf"
	if i := slices.IndexFunc(args[1:], func(arg string) bool { return strings.HasPrefix(arg, "/") }); i >= 0 {
		file = args[1+i]
		config = []string{file}
	}
	settings, err := h.files(config...)
	if err != nil {
		return "", err
	}
	commands := iniSections(joined(settings))["commands"]
	installs := iniTrue(commands["apply_updates"])
	if slices.Contains(args, "--installupdates") {
		installs = true
	} else if slices.Contains(args, "--no-installupdates") {
		installs = false
	}
	if !installs {
		return "", notTaken{"The tool only downloads updates: set apply_updates = yes under [commands] in " + file + ".", "sudoedit " + file}
	}
	if commands["upgrade_type"] == "security" {
		return "", notTaken{"The tool installs security advisories only, and an Olivares AI release carries none: set upgrade_type = default under [commands] in " +
			file + ".", "sudoedit " + file}
	}

	repoFiles, err := h.files("/etc/yum.repos.d/*.repo", "/usr/share/dnf5/repos.override.d/*.repo", "/etc/dnf/repos.override.d/*.repo")
	if err != nil {
		return "", err
	}
	id := rpmRepository(repoFiles, repo)
	if id == "" {
		return "", noRepository(repo)
	}
	dnfConf, err := h.files("/usr/share/dnf5/libdnf.conf.d/*.conf", "/etc/dnf/dnf.conf", "/etc/dnf/libdnf5.conf.d/*.conf")
	if err != nil {
		return "", err
	}
	for _, f := range slices.Concat(dnfConf, settings, repoFiles) {
		sections := iniSections(f.body)
		for _, section := range []string{"main", "base", id} {
			s := sections[section]
			if rpmListed(s["excludepkgs"]+" "+s["exclude"], repo.pkg) || s["includepkgs"] != "" && !rpmListed(s["includepkgs"], repo.pkg) {
				return "", notTaken{"The packages dnf takes leave " + repo.pkg + " out: change excludepkgs, exclude or includepkgs under [" + section + "] in " + f.path + ".",
					"sudoedit " + f.path}
			}
		}
	}
	locks, err := h.read("/etc/dnf/plugins/versionlock.list", "/etc/dnf/versionlock.toml")
	if err != nil {
		return "", err
	}
	if regexp.MustCompile(`(?m)^\s*(!?` + repo.pkg + `-[0-9]|name\s*=\s*"` + repo.pkg + `")`).MatchString(locks) {
		return "", notTaken{"dnf versionlock keeps the package " + repo.pkg + " on its version.", "sudo dnf versionlock delete " + repo.pkg}
	}
	return next, h.repositoryKeyHeld()
}

// osUpdate reads openSUSE's tool, a script that sources its settings and runs zypper.
func (h updateHost) osUpdate(repo updateRepo) (string, error) {
	next, err := h.timer("os-update.timer")
	if err != nil {
		return "", err
	}
	settings, err := h.read("/usr/share/os-update/os-update.conf", "/usr/etc/os-update.conf", "/etc/os-update.conf")
	if err != nil {
		return "", err
	}
	if command := shellValue(settings, "UPDATE_CMD"); !slices.Contains([]string{"", "auto", "up", "dup"}, command) {
		return "", notTaken{"os-update is on, but UPDATE_CMD is " + command + ", which takes no Olivares AI release: set UPDATE_CMD=auto in /etc/os-update.conf.",
			"sudoedit /etc/os-update.conf"}
	}
	repos, err := h.files("/etc/zypp/repos.d/*.repo")
	if err != nil {
		return "", err
	}
	if rpmRepository(repos, repo) == "" {
		return "", noRepository(repo)
	}
	locks, err := h.read("/etc/zypp/locks")
	if err != nil {
		return "", err
	}
	for _, s := range stanzas(locks) {
		if held, err := path.Match(s["solvable_name"], repo.pkg); err != nil {
			return "", err
		} else if held {
			return "", notTaken{"zypper holds the package " + repo.pkg + ".", "sudo zypper removelock " + repo.pkg}
		}
	}
	return next, h.repositoryKeyHeld()
}

// apkCrontab is the line of root's crontab that runs the daily scripts, with its minute and hour when both are numbers.
var apkCrontab = regexp.MustCompile(`(?m)^\s*(?:(\d+)\s+(\d+)\s+\*\s+\*\s+\*|[^#\s].*?)\s+run-parts\s+/etc/periodic/daily\s*$`)

// apkCron reads Alpine's tool: a daily script of crond that runs `apk -U upgrade` up to two hours later.
func (h updateHost) apkCron(repo updateRepo) (string, error) {
	if !h.has("/etc/periodic/daily/apk") {
		return "", notTaken{reason: "apk-cron is not installed."}
	}
	levels, _ := filepath.Glob(filepath.Join(h.root, "/etc/runlevels/*/crond"))
	if len(levels) == 0 || !h.has("/run/openrc/started/crond") {
		return "", notTaken{reason: "apk-cron is installed, but the service that runs it, crond, is off."}
	}
	crontab, err := h.read("/etc/crontabs/root")
	if err != nil {
		return "", err
	}
	line := apkCrontab.FindStringSubmatch(crontab)
	if line == nil {
		return "", notTaken{"apk-cron is installed, but root's crontab does not run /etc/periodic/daily.", "vi /etc/crontabs/root"}
	}
	world, err := h.read("/etc/apk/world")
	if err != nil {
		return "", err
	}
	tag := ""
	for _, entry := range strings.Fields(world) {
		rest, ours := strings.CutPrefix(entry, repo.pkg)
		if ours && (rest == "" || rest[0] == '@') {
			tag = rest
		} else if ours && (strings.ContainsRune("=<~", rune(rest[0])) || strings.HasPrefix(rest, "><")) {
			return "", notTaken{"/etc/apk/world keeps the package on " + entry + ".", "apk add " + repo.pkg}
		}
	}
	sources, err := h.read("/etc/apk/repositories", "/etc/apk/repositories.d/*.list")
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(strings.Split(sources, "\n"), func(source string) bool {
		f := strings.Fields(source)
		if len(f) > 1 && f[0][0] == '@' {
			return f[0] == tag && urlHost(f[1]) == repo.host
		}
		return len(f) > 0 && urlHost(f[0]) == repo.host
	}) {
		return "", noRepository(repo)
	}
	minute, errMinute := strconv.Atoi(line[1])
	hour, errHour := strconv.Atoi(line[2])
	if errMinute != nil || errHour != nil {
		return "", nil // on, at a time only crond works out
	}
	now := h.now()
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.UTC().Format(time.RFC3339), nil
}

// upgradeTimer is the update timer of an installation without a package, `olivares upgrade --install-timer`.
func upgradeTimer(binary string) updateTool {
	const units = "sudo olivares upgrade --install-timer --timer-dir /etc/systemd/system && sudo systemctl daemon-reload && sudo systemctl enable --now olivares-upgrade.timer"
	return updateTool{"olivares-upgrade.timer", units, func(h updateHost, _ updateRepo) (string, error) {
		if !h.has("/run/systemd/system") {
			return "", notTaken{"This installation has no package and no update timer: the timer Olivares AI writes needs systemd.", "olivares upgrade"}
		}
		next, err := h.timer("olivares-upgrade.timer")
		if err != nil {
			return "", err
		}
		args, err := h.serviceCommand("olivares-upgrade.service")
		if err != nil {
			return "", err
		}
		ours, errOurs := os.Stat(binary)
		theirs, errTheirs := os.Stat(args[0])
		if errOurs != nil || errTheirs != nil || !os.SameFile(ours, theirs) || !slices.Contains(args, "upgrade") {
			return "", notTaken{reason: "olivares-upgrade.timer runs " + args[0] + ", not this installation, " + binary + "."}
		}
		return next, nil
	}}
}

// timer is when a systemd timer that is on runs next ("" when systemd does not say).
func (h updateHost) timer(unit string) (string, error) {
	out, err := h.ask("systemctl", "show", "--property=ActiveState,NextElapseUSecRealtime", unit)
	if err != nil {
		return "", err
	}
	state := iniSections("[unit]\n" + out)["unit"]
	switch state["ActiveState"] {
	case "active":
	case "":
		return "", errors.New("systemd does not say whether " + unit + " is on")
	default:
		return "", notTaken{reason: unit + " is not installed or is off."}
	}
	// systemd writes the time in the zone of runPackageQuery's TZ.
	if at, err := time.Parse("Mon 2006-01-02 15:04:05 UTC", state["NextElapseUSecRealtime"]); err == nil {
		return at.Format(time.RFC3339), nil
	}
	return "", nil
}

// serviceCommand is the command a systemd service runs, drop-ins included.
func (h updateHost) serviceCommand(unit string) ([]string, error) {
	out, err := h.ask("systemctl", "show", "--property=ExecStart", unit)
	if err != nil {
		return nil, err
	}
	_, argv, _ := strings.Cut(out, "argv[]=")
	argv, _, _ = strings.Cut(argv, " ;")
	if args := strings.Fields(argv); len(args) > 0 {
		return args, nil
	}
	return nil, errors.New("systemd does not say what " + unit + " runs")
}

// repositoryKeyHeld is nil when rpm holds the key that signs the packages. The scheduled tools cannot accept it.
func (h updateHost) repositoryKeyHeld() error {
	out, exit, err := h.run("rpm", "-q", "gpg-pubkey", "--queryformat", "%{VERSION}\n")
	if err != nil {
		return fmt.Errorf("rpm did not answer: %w", err)
	}
	if exit != 0 && !strings.Contains(out, "is not installed") {
		return fmt.Errorf("rpm answered exit %d: %s", exit, firstLine(out))
	}
	for _, id := range strings.Fields(out) { // the fingerprint, or its last eight digits before rpm 6
		if len(id) >= 8 && strings.HasSuffix(packageSigner, strings.ToLower(id)) {
			return nil
		}
	}
	return notTaken{reason: "rpm does not hold the key that signs Olivares AI packages, and a scheduled update cannot accept it."}
}

// rpmRepository is the id of the enabled repository that is repo, "" when there is none. A later file changes the
// settings of an earlier one.
func rpmRepository(files []hostFile, repo updateRepo) string {
	for id, s := range iniSections(joined(files)) {
		if s["enabled"] != "" && !iniTrue(s["enabled"]) {
			continue
		}
		for _, address := range strings.FieldsFunc(s["baseurl"], func(r rune) bool { return r == ',' || r == ' ' }) {
			if urlHost(address) == repo.host && strings.Contains(address, "/"+repo.suite) {
				return id
			}
		}
	}
	return ""
}

// rpmListed reports whether a dnf package list names pkg, by name or by one of its versions.
func rpmListed(list, pkg string) bool {
	for _, spec := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if same, err := path.Match(spec, pkg); err != nil || same {
			return true
		}
		if version, ok := strings.CutPrefix(spec, pkg+"-"); ok && version != "" && version[0] >= '0' && version[0] <= '9' {
			return true
		}
	}
	return false
}

type hostFile struct{ path, body string }

// files reads the files that match each pattern (a pattern in the last element only), in order. A file or folder that
// is not there is nothing; one that cannot be read is an error.
func (h updateHost) files(patterns ...string) ([]hostFile, error) {
	var files []hostFile
	for _, pattern := range patterns {
		dir, base := path.Split(pattern)
		names := []string{base}
		if strings.Contains(base, "*") {
			entries, err := os.ReadDir(filepath.Join(h.root, dir))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			names = nil
			for _, e := range entries {
				if ok, _ := path.Match(base, e.Name()); ok && !e.IsDir() {
					names = append(names, e.Name())
				}
			}
		}
		for _, name := range names {
			body, err := os.ReadFile(filepath.Join(h.root, dir, name))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			files = append(files, hostFile{path.Join(dir, name), string(body)})
		}
	}
	return files, nil
}

// joined is the text of files, one after another with an empty line between them.
func joined(files []hostFile) string {
	var all strings.Builder
	for _, f := range files {
		all.WriteString(f.body + "\n\n")
	}
	return all.String()
}

func (h updateHost) read(patterns ...string) (string, error) {
	files, err := h.files(patterns...)
	return joined(files), err
}

func (h updateHost) has(file string) bool {
	_, err := os.Stat(filepath.Join(h.root, file))
	return !errors.Is(err, fs.ErrNotExist)
}

func (h updateHost) ask(prog string, args ...string) (string, error) {
	out, exit, err := h.run(prog, args...)
	if err != nil {
		return "", fmt.Errorf("%s did not answer: %w", prog, err)
	}
	if exit != 0 {
		return "", fmt.Errorf("%s answered exit %d: %s", prog, exit, firstLine(out))
	}
	return out, nil
}

// urlHost is the host of a package source's address, "" when it names none.
func urlHost(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// shellValue is the last value a file of shell assignments gives name.
func shellValue(body, name string) string {
	value := ""
	for _, line := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), name+"="); ok {
			value = strings.Trim(v, `"' `)
		}
	}
	return value
}

// iniSections reads the ini files of dnf and zypper: the keys of each [section], repeated sections as one. A line that
// starts with a space goes on with the value above it.
func iniSections(body string) map[string]map[string]string {
	sections := map[string]map[string]string{}
	var section map[string]string
	key := ""
	for _, line := range strings.Split(body, "\n") {
		text := strings.TrimSpace(line)
		switch {
		case text == "" || text[0] == '#' || text[0] == ';':
		case text[0] == '[' && text[len(text)-1] == ']':
			id := text[1 : len(text)-1]
			if sections[id] == nil {
				sections[id] = map[string]string{}
			}
			section, key = sections[id], ""
		case section == nil:
		case line[0] == ' ' || line[0] == '\t':
			if key != "" {
				section[key] += " " + text
			}
		default:
			name, value, _ := strings.Cut(text, "=")
			key = strings.TrimSpace(name)
			section[key] = strings.TrimSpace(value)
		}
	}
	return sections
}

// iniTrue is dnf's reading of a yes.
func iniTrue(value string) bool {
	return slices.Contains([]string{"1", "yes", "true", "on"}, strings.ToLower(value))
}

// stanzas reads the "Name: value" records of apt and zypper, an empty line between two of them, names in lower case. A
// line that starts with a space goes on with the value above it.
func stanzas(body string) []map[string]string {
	var all []map[string]string
	var record map[string]string
	key := ""
	for _, line := range strings.Split(body, "\n") {
		text := strings.TrimSpace(line)
		switch {
		case text == "":
			record = nil
		case text[0] == '#':
		case line[0] == ' ' || line[0] == '\t':
			if record != nil && key != "" {
				record[key] += " " + text
			}
		default:
			name, value, ok := strings.Cut(text, ":")
			if !ok {
				continue
			}
			if record == nil {
				record = map[string]string{}
				all = append(all, record)
			}
			key = strings.ToLower(name)
			record[key] = strings.TrimSpace(value)
		}
	}
	return all
}
