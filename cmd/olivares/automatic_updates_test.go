// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// updatesHost is a host of these tests: its files, and what its programs answer to each question. A file name that ends
// in "/" is a folder where a file is expected, so reading it fails; a question answered "" has a program that does not
// answer; a question that is not here fails the test, so the answers are also the closed list of what may be run.
type updatesHost struct{ files, answers map[string]string }

func (u updatesHost) answer(t *testing.T, binary string, own pkgOwnership) api.AutomaticUpdates {
	t.Helper()
	root := t.TempDir()
	for name, body := range u.files {
		file := filepath.Join(root, name)
		dir := filepath.Dir(file)
		if strings.HasSuffix(name, "/") {
			dir = file
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if dir != file {
			if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := updateHost{
		root: root,
		now:  func() time.Time { return time.Date(2026, time.December, 26, 10, 0, 0, 0, time.UTC) },
		run: func(prog string, args ...string) (string, int, error) {
			question := strings.Join(append([]string{prog}, args...), " ")
			out, known := u.answers[question]
			if !known {
				t.Errorf("the host was asked %q", question)
			}
			if out == "" {
				return "", -1, errors.New("no answer in 10s")
			}
			if text, failed := strings.CutPrefix(out, "exit 1: "); failed {
				return text, 1, nil
			}
			return out, 0, nil
		},
	}
	return h.answer(binary, own)
}

// updatesCase is a host after edit, and the answer it must give: reason, command and next are parts of the fields.
type updatesCase struct {
	name                          string
	edit                          func(u updatesHost)
	answer, reason, command, next string
}

func checkUpdates(t *testing.T, host func() updatesHost, own pkgOwnership, cases []updatesCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := host()
			if tc.edit != nil {
				tc.edit(u)
			}
			got := u.answer(t, "/usr/bin/olivares", own)
			if got.Answer != tc.answer || !strings.Contains(got.Reason, tc.reason) || !strings.Contains(got.Command, tc.command) {
				t.Fatalf("got %+v, want %q, a reason with %q and a command with %q", got, tc.answer, tc.reason, tc.command)
			}
			if got.NextRun != tc.next || (got.Tool != "") != (got.Answer == api.AutomaticUpdatesYes) {
				t.Fatalf("got the tool %q and the next run %q, want the next run %q and a tool only with yes", got.Tool, got.NextRun, tc.next)
			}
		})
	}
}

const (
	askTimer    = "systemctl show --property=ActiveState,NextElapseUSecRealtime "
	askService  = "systemctl show --property=ExecStart "
	askRPMKeys  = "rpm -q gpg-pubkey --queryformat %{VERSION}\n"
	timerOn     = "ActiveState=active\nNextElapseUSecRealtime=Sun 2026-12-27 06:12:41 UTC\n"
	timerOff    = "ActiveState=inactive\nNextElapseUSecRealtime=\n"
	timerNext   = "2026-12-27T06:12:41Z"
	olivaresDNF = "[olivares]\nname=Olivares AI\nbaseurl=https://packages.olivares.ai/stable/rpm\nenabled=1\ngpgcheck=1\n"
)

func aptUpdatesHost() updatesHost {
	return updatesHost{
		files: map[string]string{
			"/usr/bin/unattended-upgrade": "",
			"/etc/apt/sources.list":       "deb http://deb.debian.org/debian stable main\n",
			"/etc/apt/sources.list.d/olivares.sources": "Types: deb\nURIs: https://packages.olivares.ai/stable/apt\nSuites: stable\nComponents: main\n" +
				"Signed-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n mDMEaA==\n -----END PGP PUBLIC KEY BLOCK-----\n",
			"/var/lib/apt/lists/packages.olivares.ai_stable_apt_dists_stable_InRelease": "-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA512\n\n" +
				"Origin: Olivares AI\nLabel: Olivares AI\nSuite: stable\nCodename: stable\nComponents: main\n",
		},
		answers: map[string]string{
			"apt-config dump": "APT \"\";\nAPT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n" +
				"Unattended-Upgrade::Origins-Pattern \"\";\n" +
				"Unattended-Upgrade::Origins-Pattern:: \"origin=Debian,codename=${distro_codename},label=Debian-Security\";\n" +
				"Unattended-Upgrade::Origins-Pattern:: \"origin=Olivares AI,suite=stable,site=packages.olivares.ai\";\n",
			askTimer + "apt-daily.timer":                  timerOn,
			askTimer + "apt-daily-upgrade.timer":          timerOn,
			"dpkg-query -W -f=${db:Status-Want} olivares": "install",
		},
	}
}

func TestAutomaticUpdatesOnDebianAndUbuntu(t *testing.T) {
	const yes, no, unknown = api.AutomaticUpdatesYes, api.AutomaticUpdatesNo, api.AutomaticUpdatesUnknown
	conf := func(more string) func(updatesHost) {
		return func(u updatesHost) { u.answers["apt-config dump"] += more + "\n" }
	}
	origins := func(line string) func(updatesHost) {
		return func(u updatesHost) {
			u.answers["apt-config dump"] = "APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n" + line + "\n"
		}
	}
	file := func(name, body string) func(updatesHost) {
		return func(u updatesHost) { u.files[name] = body }
	}
	checkUpdates(t, aptUpdatesHost, pkgOwnership{Manager: "dpkg", Package: "olivares"}, []updatesCase{
		{"turned on as the guide says", nil, yes, "unattended-upgrades installs each new release by itself", "", timerNext},
		{"an origin in the older form", origins(`Unattended-Upgrade::Allowed-Origins:: "Olivares AI:stable";`), yes, "", "", timerNext},
		{"a one-line source", func(u updatesHost) {
			delete(u.files, "/etc/apt/sources.list.d/olivares.sources")
			u.files["/etc/apt/sources.list.d/olivares.list"] = "deb [arch=amd64 signed-by=/etc/apt/keyrings/olivares.asc] https://packages.olivares.ai/stable/apt stable main\n"
		}, yes, "", "", timerNext},
		{"only on some days: the timer's next run may install nothing", conf(`Unattended-Upgrade::Update-Days:: "Sun";`), yes, "", "", ""},
		{"another package left out", conf(`Unattended-Upgrade::Package-Blacklist:: "olivares-documents";`), yes, "", "", timerNext},
		{"another package pinned", file("/etc/apt/preferences", "Package: nginx\nPin: version 1.2*\nPin-Priority: 1001\n"), yes, "", "", timerNext},
		{"a preferences file apt does not read", file("/etc/apt/preferences.d/olivares.bak", "Package: olivares\nPin: version 1.0.6\nPin-Priority: 1001\n"), yes, "", "", timerNext},

		{"the tool is not installed", func(u updatesHost) { delete(u.files, "/usr/bin/unattended-upgrade") },
			no, "is not installed", "apt-get install -y unattended-upgrades", ""},
		{"periodic work is off", conf(`APT::Periodic::Enable "0";`), no, "APT::Periodic::Enable is 0", "52olivares", ""},
		{"the tool is off", conf(`APT::Periodic::Unattended-Upgrade "0";`), no, "APT::Periodic::Unattended-Upgrade is 0", "52olivares", ""},
		{"the install timer is off", func(u updatesHost) { u.answers[askTimer+"apt-daily-upgrade.timer"] = timerOff },
			no, "apt-daily-upgrade.timer is not installed or is off", "systemctl enable --now apt-daily.timer apt-daily-upgrade.timer", ""},
		{"the refresh timer is off", func(u updatesHost) { u.answers[askTimer+"apt-daily.timer"] = timerOff }, no, "apt-daily.timer", "", ""},
		{"the repository is not there", func(u updatesHost) { delete(u.files, "/etc/apt/sources.list.d/olivares.sources") },
			no, "packages.olivares.ai is not an enabled package source", "", ""},
		{"the repository is disabled", func(u updatesHost) { u.files["/etc/apt/sources.list.d/olivares.sources"] += "Enabled: no\n" },
			no, "packages.olivares.ai is not an enabled package source", "", ""},
		{"the origin is not among them", origins(`Unattended-Upgrade::Allowed-Origins:: "${distro_id}:${distro_codename}-security";`),
			no, "is not among the origins", "origin=Olivares AI,suite=stable,site=packages.olivares.ai", ""},
		{"another suite of the origin", origins(`Unattended-Upgrade::Origins-Pattern:: "origin=Olivares AI,suite=security";`), no, "is not among the origins", "", ""},
		{"left out by name", conf(`Unattended-Upgrade::Package-Blacklist:: "oliv";`), no, "Package-Blacklist leaves olivares out", "Unattended-Upgrade::Package-", ""},
		{"only other packages", conf(`Unattended-Upgrade::Package-Whitelist:: "nginx";`), no, "Package-Whitelist does not name olivares", "", ""},
		{"held", func(u updatesHost) { u.answers["dpkg-query -W -f=${db:Status-Want} olivares"] = "hold" }, no, "is held", "sudo apt-mark unhold olivares", ""},
		{"pinned to a version", file("/etc/apt/preferences.d/olivares", "Package: olivares\nPin: version 1.0.6\nPin-Priority: 1001\n"), no, "is pinned", "/etc/apt/preferences", ""},
		{"the repository is pinned below an installed package", file("/etc/apt/preferences.d/olivares.pref", "Package: *\nPin: origin packages.olivares.ai\nPin-Priority: 50\n"),
			no, "is pinned", "", ""},

		{"apt could not read one of its files", conf("W: Unable to read /etc/apt/apt.conf.d/99local - open (13: Permission denied)"), unknown, "99local", "", ""},
		{"apt does not answer", func(u updatesHost) { u.answers["apt-config dump"] = "" }, unknown, "apt-config did not answer", "", ""},
		{"systemd does not answer", func(u updatesHost) {
			u.answers[askTimer+"apt-daily.timer"] = "exit 1: System has not been booted with systemd as init system (PID 1). Can't operate."
		}, unknown, "System has not been booted with systemd", "", ""},
		{"the preferences cannot be read", file("/etc/apt/preferences/", ""), unknown, "could not be read", "", ""},
		{"every package is pinned by its version", file("/etc/apt/preferences", "Package: *\nPin: version 1.0*\nPin-Priority: 50\n"), unknown, "pin every package", "", ""},
		{"the repository was never read", func(u updatesHost) {
			delete(u.files, "/var/lib/apt/lists/packages.olivares.ai_stable_apt_dists_stable_InRelease")
		}, unknown, "apt has not read the repository", "", ""},
		{"an origin pattern of a kind this program does not know", conf(`Unattended-Upgrade::Origins-Pattern:: "o=Debian,x=y";`), unknown, "o=Debian,x=y", "", ""},
		{"another tool manages the host too", func(u updatesHost) {
			delete(u.files, "/usr/bin/unattended-upgrade")
			u.files["/etc/puppetlabs/puppet/puppet.conf"] = ""
		}, unknown, "Puppet also manages this host", "", ""},
	})
}

// The licensed package comes from the licensed channel, so the public repository alone brings it nothing.
func TestAutomaticUpdatesOfTheLicensedPackage(t *testing.T) {
	const pkg = editionswitch.PaidPackage
	host := func() updatesHost {
		u := aptUpdatesHost()
		u.answers["dpkg-query -W -f=${db:Status-Want} "+pkg] = "install"
		return u
	}
	checkUpdates(t, host, pkgOwnership{Manager: "dpkg", Package: pkg}, []updatesCase{
		{"only the public repository", nil, api.AutomaticUpdatesNo, "licenses.olivares.ai is not an enabled package source", "suite=entitled-stable,site=licenses.olivares.ai", ""},
		{"the licensed channel, turned on", func(u updatesHost) {
			u.files["/etc/apt/sources.list.d/olivares-licensed.sources"] = "Types: deb\nURIs: https://licenses.olivares.ai/packages/apt\nSuites: entitled-stable\nComponents: main\n"
			u.files["/var/lib/apt/lists/licenses.olivares.ai_packages_apt_dists_entitled-stable_InRelease"] = "Origin: Olivares AI\nSuite: entitled-stable\n"
			u.answers["apt-config dump"] += "Unattended-Upgrade::Origins-Pattern:: \"origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai\";\n"
		}, api.AutomaticUpdatesYes, "", "", timerNext},
	})
}

func serviceRuns(command string) string {
	program, _, _ := strings.Cut(command, " ")
	return "ExecStart={ path=" + program + " ; argv[]=" + command + " ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\n"
}

func TestAutomaticUpdatesOnEnterpriseLinux(t *testing.T) {
	const yes, no, unknown = api.AutomaticUpdatesYes, api.AutomaticUpdatesNo, api.AutomaticUpdatesUnknown
	host := func() updatesHost {
		return updatesHost{
			files: map[string]string{
				"/etc/os-release":                "NAME=\"AlmaLinux\"\nID=\"almalinux\"\nID_LIKE=\"rhel centos fedora\"\n",
				"/etc/dnf/dnf.conf":              "[main]\ngpgcheck=1\nbest=True\n",
				"/etc/dnf/automatic.conf":        "[commands]\n#  What kind of upgrade to perform:\nupgrade_type = default\napply_updates = no\n",
				"/etc/yum.repos.d/olivares.repo": olivaresDNF,
			},
			answers: map[string]string{
				askTimer + "dnf-automatic-install.timer":     timerOn,
				askTimer + "dnf-automatic.timer":             timerOff,
				askService + "dnf-automatic-install.service": serviceRuns("/usr/bin/dnf-automatic /etc/dnf/automatic.conf --installupdates"),
				askService + "dnf-automatic.service":         serviceRuns("/usr/bin/dnf-automatic /etc/dnf/automatic.conf"),
				askRPMKeys:                                   "c2a1e572\n550a6ef8\n",
			},
		}
	}
	file := func(name, body string) func(updatesHost) {
		return func(u updatesHost) { u.files[name] = body }
	}
	plainTimer := func(u updatesHost) {
		u.answers[askTimer+"dnf-automatic-install.timer"], u.answers[askTimer+"dnf-automatic.timer"] = timerOff, timerOn
	}
	checkUpdates(t, host, pkgOwnership{Manager: "rpm", Package: "olivares"}, []updatesCase{
		{"turned on as the guide says", nil, yes, "dnf-automatic installs each new release by itself", "", timerNext},
		{"the plain timer, told to install", func(u updatesHost) {
			plainTimer(u)
			u.files["/etc/dnf/automatic.conf"] = "[commands]\napply_updates = yes\n"
		}, yes, "", "", timerNext},
		{"the whole fingerprint, as rpm 6 writes it", func(u updatesHost) { u.answers[askRPMKeys] = packageSigner + "\n" }, yes, "", "", timerNext},
		{"another package left out", file("/etc/dnf/dnf.conf", "[main]\nexcludepkgs=olivares-documents kernel*\n"), yes, "", "", timerNext},
		{"a time systemd does not say", func(u updatesHost) {
			u.answers[askTimer+"dnf-automatic-install.timer"] = "ActiveState=active\nNextElapseUSecRealtime=\n"
		}, yes, "", "", ""},

		{"no timer is on", func(u updatesHost) { u.answers[askTimer+"dnf-automatic-install.timer"] = timerOff },
			no, "dnf-automatic-install.timer, is not installed or is off", "sudo systemctl enable --now dnf-automatic-install.timer", ""},
		{"the plain timer only downloads", plainTimer, no, "only downloads updates", "sudoedit /etc/dnf/automatic.conf", ""},
		{"security advisories only", file("/etc/dnf/automatic.conf", "[commands]\nupgrade_type = security\n"), no, "security advisories only", "sudoedit /etc/dnf/automatic.conf", ""},
		{"the repository is not there", func(u updatesHost) { delete(u.files, "/etc/yum.repos.d/olivares.repo") }, no, "is not an enabled package source", "", ""},
		{"the repository is disabled", file("/etc/yum.repos.d/olivares.repo", strings.Replace(olivaresDNF, "enabled=1", "enabled=0", 1)), no, "is not an enabled package source", "", ""},
		{"left out for every repository", file("/etc/dnf/dnf.conf", "[main]\nexcludepkgs=kernel*,\n  olivares*\n"), no, "under [main] in /etc/dnf/dnf.conf", "sudoedit /etc/dnf/dnf.conf", ""},
		{"left out for the tool", file("/etc/dnf/automatic.conf", "[base]\nexclude = olivares\n"), no, "under [base] in /etc/dnf/automatic.conf", "", ""},
		{"the repository gives only other packages", file("/etc/yum.repos.d/olivares.repo", olivaresDNF+"includepkgs=olivares-selinux\n"), no, "under [olivares] in /etc/yum.repos.d/olivares.repo", "", ""},
		{"locked on its version", file("/etc/dnf/plugins/versionlock.list", "# Added lock\nolivares-0:1.0.6-1.*\n"), no, "versionlock", "sudo dnf versionlock delete olivares", ""},
		{"rpm does not hold the key", func(u updatesHost) { u.answers[askRPMKeys] = "c2a1e572\n" }, no, "does not hold the key", "sudo rpm --import", ""},
		{"rpm holds no key at all", func(u updatesHost) { u.answers[askRPMKeys] = "exit 1: package gpg-pubkey is not installed\n" }, no, "does not hold the key", "sudo rpm --import", ""},

		{"rpm does not answer", func(u updatesHost) { u.answers[askRPMKeys] = "" }, unknown, "rpm did not answer", "", ""},
		{"systemd does not say what the timer runs", func(u updatesHost) { u.answers[askService+"dnf-automatic-install.service"] = "ExecStart=\n" }, unknown, "does not say what", "", ""},
		{"dnf's settings cannot be read", func(u updatesHost) {
			delete(u.files, "/etc/dnf/dnf.conf")
			u.files["/etc/dnf/dnf.conf/"] = ""
		}, unknown, "could not be read", "", ""},
	})
}

func TestAutomaticUpdatesOnFedora(t *testing.T) {
	host := func() updatesHost {
		return updatesHost{
			files: map[string]string{
				"/etc/os-release":                "NAME=\"Fedora Linux\"\nID=fedora\n",
				"/etc/dnf/automatic.conf":        "[commands]\napply_updates = yes\n",
				"/etc/yum.repos.d/olivares.repo": olivaresDNF,
			},
			answers: map[string]string{
				askTimer + "dnf5-automatic.timer":     timerOn,
				askTimer + "dnf-automatic.timer":      timerOff,
				askService + "dnf5-automatic.service": serviceRuns("/usr/bin/dnf5 automatic --timer"),
				askRPMKeys:                            packageSigner + "\n",
			},
		}
	}
	checkUpdates(t, host, pkgOwnership{Manager: "rpm", Package: "olivares"}, []updatesCase{
		{"turned on as the guide says", nil, api.AutomaticUpdatesYes, "dnf5-automatic installs each new release by itself", "", timerNext},
		{"as shipped it installs nothing", func(u updatesHost) {
			delete(u.files, "/etc/dnf/automatic.conf")
			u.files["/usr/share/dnf5/dnf5-plugins/automatic.conf"] = "[commands]\napply_updates = no\n"
		}, api.AutomaticUpdatesNo, "only downloads updates", "sudoedit /etc/dnf/automatic.conf", ""},
		{"the tool is not installed", func(u updatesHost) {
			delete(u.files, "/etc/dnf/automatic.conf")
			u.answers[askTimer+"dnf5-automatic.timer"] = timerOff
		}, api.AutomaticUpdatesNo, "is not installed or is off", "sudo tee /etc/dnf/automatic.conf", ""},
		{"an override disables the repository", func(u updatesHost) {
			u.files["/etc/dnf/repos.override.d/99-config_manager.repo"] = "[olivares]\nenabled=0\n"
		}, api.AutomaticUpdatesNo, "is not an enabled package source", "", ""},
	})
}

func TestAutomaticUpdatesOnOpenSUSE(t *testing.T) {
	host := func() updatesHost {
		return updatesHost{
			files: map[string]string{
				"/etc/os-release":                 "NAME=\"openSUSE Leap\"\nID=\"opensuse-leap\"\nID_LIKE=\"suse opensuse\"\n",
				"/usr/etc/os-update.conf":         "UPDATE_CMD=\"auto\"\nREBOOT_CMD=\"auto\"\n",
				"/etc/zypp/repos.d/olivares.repo": olivaresDNF,
			},
			answers: map[string]string{askTimer + "os-update.timer": timerOn, askRPMKeys: "550a6ef8\n"},
		}
	}
	checkUpdates(t, host, pkgOwnership{Manager: "rpm", Package: "olivares"}, []updatesCase{
		{"turned on as the guide says", nil, api.AutomaticUpdatesYes, "os-update installs each new release by itself", "", timerNext},
		{"the timer is off", func(u updatesHost) { u.answers[askTimer+"os-update.timer"] = timerOff }, api.AutomaticUpdatesNo, "os-update.timer is not installed or is off", "zypper install -y os-update", ""},
		{"patches only", func(u updatesHost) { u.files["/etc/os-update.conf"] = "UPDATE_CMD=patch\n" }, api.AutomaticUpdatesNo, "UPDATE_CMD is patch", "sudoedit /etc/os-update.conf", ""},
		{"the repository is not there", func(u updatesHost) { delete(u.files, "/etc/zypp/repos.d/olivares.repo") }, api.AutomaticUpdatesNo, "is not an enabled package source", "", ""},
		{"held", func(u updatesHost) {
			u.files["/etc/zypp/locks"] = "\ntype: package\nmatch_type: glob\ncase_sensitive: on\nsolvable_name: olivares\n"
		}, api.AutomaticUpdatesNo, "zypper holds the package olivares", "sudo zypper removelock olivares", ""},
		{"rpm does not hold the key", func(u updatesHost) { u.answers[askRPMKeys] = "c2a1e572\n" }, api.AutomaticUpdatesNo, "does not hold the key", "sudo rpm --import", ""},
	})
}

func TestAutomaticUpdatesOnAlpine(t *testing.T) {
	host := func() updatesHost {
		return updatesHost{files: map[string]string{
			"/etc/alpine-release":          "3.22.1\n",
			"/etc/periodic/daily/apk":      "#!/bin/sh\n",
			"/etc/runlevels/default/crond": "",
			"/run/openrc/started/crond":    "",
			"/etc/crontabs/root": "# do daily/weekly/monthly maintenance\n# min\thour\tday\tmonth\tweekday\tcommand\n" +
				"*/15\t*\t*\t*\t*\trun-parts /etc/periodic/15min\n0\t*\t*\t*\t*\trun-parts /etc/periodic/hourly\n0\t2\t*\t*\t*\trun-parts /etc/periodic/daily\n",
			"/etc/apk/world":        "alpine-base\napk-cron\nolivares\n",
			"/etc/apk/repositories": "https://dl-cdn.alpinelinux.org/alpine/v3.22/main\nhttps://packages.olivares.ai/stable/apk\n",
		}}
	}
	checkUpdates(t, host, pkgOwnership{Manager: "apk", Package: "olivares"}, []updatesCase{
		{"turned on as the guide says", nil, api.AutomaticUpdatesYes, "apk-cron installs each new release by itself", "", "2026-12-27T02:00:00Z"},
		{"an hour only crond works out", func(u updatesHost) { u.files["/etc/crontabs/root"] = "0 */6 * * * run-parts /etc/periodic/daily\n" }, api.AutomaticUpdatesYes, "", "", ""},
		{"the tool is not installed", func(u updatesHost) { delete(u.files, "/etc/periodic/daily/apk") }, api.AutomaticUpdatesNo, "apk-cron is not installed", "apk add apk-cron", ""},
		{"crond is off", func(u updatesHost) { delete(u.files, "/run/openrc/started/crond") }, api.AutomaticUpdatesNo, "crond, is off", "rc-service crond start", ""},
		{"crond does not run the daily scripts", func(u updatesHost) { u.files["/etc/crontabs/root"] = "#0 2 * * * run-parts /etc/periodic/daily\n" }, api.AutomaticUpdatesNo, "root's crontab", "", ""},
		{"kept on a version", func(u updatesHost) { u.files["/etc/apk/world"] = "olivares=1.0.6\n" }, api.AutomaticUpdatesNo, "=1.0.6", "apk add olivares", ""},
		{"the repository is not there", func(u updatesHost) {
			u.files["/etc/apk/repositories"] = "https://dl-cdn.alpinelinux.org/alpine/v3.22/main\n"
		}, api.AutomaticUpdatesNo, "is not an enabled package source", "", ""},
		{"the repository has a tag the package does not ask for", func(u updatesHost) {
			u.files["/etc/apk/repositories"] = "@olivares https://packages.olivares.ai/stable/apk\n"
		}, api.AutomaticUpdatesNo, "is not an enabled package source", "", ""},
		{"root's crontab cannot be read", func(u updatesHost) {
			delete(u.files, "/etc/crontabs/root")
			u.files["/etc/crontabs/root/"] = ""
		}, api.AutomaticUpdatesUnknown, "could not be read", "", ""},
	})
}

func TestAutomaticUpdatesOnArchLinux(t *testing.T) {
	host := func() updatesHost { return updatesHost{} }
	checkUpdates(t, host, pkgOwnership{Manager: "pacman", Package: "olivares-bin"}, []updatesCase{
		{"pacman has no such tool", nil, api.AutomaticUpdatesNo, "pacman installs nothing by itself", "", ""},
	})
}

// Without a package, only the timer of `olivares upgrade --install-timer` installs releases, and only in the binary it runs.
func TestAutomaticUpdatesWithoutAPackage(t *testing.T) {
	dir := t.TempDir()
	binary, other := filepath.Join(dir, "olivares"), filepath.Join(dir, "other")
	for _, p := range []string{binary, other} {
		if err := os.WriteFile(p, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, timer, runs, answer, reason, command string }{
		{"the timer upgrades this binary", timerOn, binary + " upgrade", api.AutomaticUpdatesYes, "olivares-upgrade.timer installs each new release", ""},
		{"the timer upgrades another binary", timerOn, other + " upgrade", api.AutomaticUpdatesNo, "not this installation", "--install-timer"},
		{"there is no timer", timerOff, "", api.AutomaticUpdatesNo, "is not installed or is off", "olivares upgrade --install-timer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := updatesHost{files: map[string]string{"/run/systemd/system/": ""}, answers: map[string]string{
				askTimer + "olivares-upgrade.timer": tc.timer, askService + "olivares-upgrade.service": serviceRuns(tc.runs)}}
			got := u.answer(t, binary, pkgOwnership{})
			if got.Answer != tc.answer || !strings.Contains(got.Reason, tc.reason) || !strings.Contains(got.Command, tc.command) {
				t.Fatalf("got %+v, want %q, a reason with %q and a command with %q", got, tc.answer, tc.reason, tc.command)
			}
		})
	}
	t.Run("a host without systemd", func(t *testing.T) {
		if got := (updatesHost{}).answer(t, binary, pkgOwnership{}); got.Answer != api.AutomaticUpdatesNo || got.Command != "olivares upgrade" {
			t.Fatalf("got %+v, want no and the command that upgrades by hand", got)
		}
	})
}

// The engine confined by SELinux may not ask rpm: the answer is unknown, it names the command that can, and nothing is run.
func TestAutomaticUpdatesOfAnUnknownPackage(t *testing.T) {
	const why = "this process runs confined in SELinux olivares_t, which may not run rpm"
	got := updatesHost{}.answer(t, "/usr/bin/olivares", pkgOwnership{Unknown: why})
	if got.Answer != api.AutomaticUpdatesUnknown || !strings.Contains(got.Reason, why) || !strings.Contains(got.Reason, "sudo olivares doctor") {
		t.Fatalf("got %+v, want unknown with the reason and the command that reads it", got)
	}
}

func TestAutomaticUpdatesOfAnImage(t *testing.T) {
	oldPod, oldContainer, oldAppliance, oldOwner := inPod, inContainer, isApplianceInstall, packageOwnerOf
	t.Cleanup(func() {
		inPod, inContainer, isApplianceInstall, packageOwnerOf = oldPod, oldContainer, oldAppliance, oldOwner
	})
	packageOwnerOf = func(string) pkgOwnership {
		t.Error("an image was asked which package owns its program")
		return pkgOwnership{}
	}
	is := func(yes bool) func() bool { return func() bool { return yes } }
	for _, tc := range []struct {
		name                      string
		pod, container, appliance bool
		edition, reason, command  string
	}{
		{"a pod", true, false, false, "community", "A pod runs the image its manifest names", ""},
		{"a container", false, true, false, "community", "A container keeps the image", "docker pull docker.io/olivaresai/olivares:<version>"},
		{"Olivares AI Server", false, false, true, "community", "leave Olivares AI out", "sudo dnf upgrade"},
		{"Olivares AI Server with a license", false, false, true, "business", "leave Olivares AI out", "sudo systemctl start olivares-appliance-update.service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asEdition(t, tc.edition)
			inPod, inContainer, isApplianceInstall = is(tc.pod), is(tc.container), is(tc.appliance)
			got := automaticUpdates("/usr/bin/olivares")
			if got.Answer != api.AutomaticUpdatesNo || !strings.Contains(got.Reason, tc.reason) || got.Command != tc.command {
				t.Fatalf("got %+v, want no, a reason with %q and the command %q", got, tc.reason, tc.command)
			}
		})
	}
}

// The Health page asks every 30 seconds; the host is read once a minute.
func TestTheEngineKeepsItsAnswerForAMinute(t *testing.T) {
	oldPod, oldContainer, oldAppliance := inPod, inContainer, isApplianceInstall
	t.Cleanup(func() { inPod, inContainer, isApplianceInstall = oldPod, oldContainer, oldAppliance })
	var reads atomic.Int32
	inPod = func() bool { reads.Add(1); return true }
	answer := engineAutomaticUpdates()
	for start := time.Now(); answer().Answer != api.AutomaticUpdatesNo; time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("got %+v after 10 seconds, want no", answer())
		}
	}
	if first, second := answer(), answer(); first != second || reads.Load() != 1 {
		t.Fatalf("got %+v and %+v after %d reads, want the same after one", first, second, reads.Load())
	}
}

// A tool of the host that does not answer holds nobody who asks: the answer is that it is not known yet, and the
// one of the tool once it is there.
func TestTheEngineNeverWaitsForAToolOfTheHost(t *testing.T) {
	oldPod := inPod
	release, done := make(chan struct{}), make(chan struct{})
	inPod = func() bool { defer close(done); <-release; return true }
	t.Cleanup(func() { <-done; inPod = oldPod })
	answer := engineAutomaticUpdates()
	asked := make(chan api.AutomaticUpdates, 2)
	go func() { asked <- answer(); asked <- answer() }()
	for range 2 {
		select {
		case got := <-asked:
			if got.Answer != api.AutomaticUpdatesUnknown || got.Reason != automaticUpdatesNotKnownYet {
				t.Errorf("got %+v while the tool has not answered, want not known yet", got)
			}
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("the question waits for the tool")
		}
	}
	close(release)
	for start := time.Now(); answer().Answer != api.AutomaticUpdatesNo; time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("got %+v after the tool answered, want no", answer())
		}
	}
}

// A program that a tool leaves behind with its output open does not hold the question, and what the tool said counts.
func TestAPackageQueryDoesNotWaitForWhatItsToolLeavesBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("asks a POSIX shell")
	}
	started := time.Now()
	out, exit, err := runPackageQuery("/bin/sh", []string{"-c", "sleep 30 & echo said"})
	if took := time.Since(started); took > 8*time.Second || out != "said\n" || exit != 0 || err != nil {
		t.Fatalf("got %q, exit %d, %v after %v, want what the tool said at once", out, exit, err, took)
	}
}

func TestPackageRepositoryKeyIsTheOneThatSigns(t *testing.T) {
	body, err := os.ReadFile("../../packaging/repositories/production-key-descriptor.json")
	if err != nil {
		t.Fatal(err)
	}
	var key struct {
		Fingerprint string `json:"openpgp_fingerprint"`
	}
	if err := json.Unmarshal(body, &key); err != nil {
		t.Fatal(err)
	}
	if strings.ToLower(key.Fingerprint) != packageSigner {
		t.Fatalf("packageSigner is %s, the repositories are signed with %s", packageSigner, key.Fingerprint)
	}
}

// Whether a server takes releases by itself is the administrator's choice: doctor says it, and its verdict and exit code
// are the same with every answer.
func TestDoctorSaysAutomaticUpdatesAndKeepsItsVerdict(t *testing.T) {
	o, deps := doctorFixture(t)
	before, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if before.AutomaticUpdates != nil {
		t.Fatalf("doctor without a reader answered %+v", *before.AutomaticUpdates)
	}
	for _, tc := range []struct {
		answer api.AutomaticUpdates
		status string
	}{
		{api.AutomaticUpdates{Answer: api.AutomaticUpdatesYes, Reason: "It is on.", Tool: "unattended-upgrades", NextRun: timerNext}, "pass"},
		{api.AutomaticUpdates{Answer: api.AutomaticUpdatesNo, Reason: "It is off.", Command: "sudo turn-it-on"}, "not_applicable"},
		{api.AutomaticUpdates{Answer: api.AutomaticUpdatesUnknown, Reason: "It could not be read."}, "unknown"},
	} {
		t.Run(tc.answer.Answer, func(t *testing.T) {
			deps.automaticUpdates = func(binary string) api.AutomaticUpdates {
				if binary != o.binary {
					t.Errorf("asked about %s, want %s", binary, o.binary)
				}
				return tc.answer
			}
			report, gotCode, err := runDoctor(context.Background(), o, deps)
			if err != nil {
				t.Fatal(err)
			}
			if gotCode != code || report.Overall != before.Overall {
				t.Fatalf("exit %d and %q, want %d and %q as without the answer", gotCode, report.Overall, code, before.Overall)
			}
			if report.AutomaticUpdates == nil || *report.AutomaticUpdates != tc.answer {
				t.Fatalf("the report says %+v, want %+v", report.AutomaticUpdates, tc.answer)
			}
			var check doctorCheck
			for _, c := range report.Checks {
				if c.Name == "automatic-updates" {
					check = c
				}
			}
			if check.Status != tc.status || check.Required {
				t.Fatalf("check = %+v, want %q and not required", check, tc.status)
			}
			if (check.Remediation != "") != (tc.status == "unknown") {
				t.Errorf("the check says what to do: %q, and only an unknown answer has something to do", check.Remediation)
			}
			for _, part := range []string{tc.answer.Reason, tc.answer.NextRun, tc.answer.Command} {
				if !strings.Contains(check.Detail, part) {
					t.Errorf("the check says %q, without %q", check.Detail, part)
				}
			}
		})
	}
}
