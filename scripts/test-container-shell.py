#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Fast shell behavior checks; actual root exec is in the image qualifier."""
import json
import os
from pathlib import Path
import re
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1]
RC = ROOT / "packaging/container/bashrc.sh"


def runtime_of(name):
    """The runtime stage of a Dockerfile: from its AlmaLinux base stages to the end."""
    text = (ROOT / name).read_text()
    return text[text.index("\nFROM --platform=linux/amd64/v2 "):]


def dnf_installs(runtime):
    """Every `dnf -y install` of the runtime, one string each, its continuation lines joined."""
    joined = re.sub(r"\s*\\\n\s*", " ", runtime)
    return re.findall(r"dnf -y install (.*?)&&", joined, re.S)


class ContainerShellTests(unittest.TestCase):
    def test_runtime_tools_and_shell_startup(self):
        for name in ("Dockerfile", "packaging/container/Dockerfile.release"):
            with self.subTest(dockerfile=name):
                runtime = runtime_of(name)
                install = " ".join(dnf_installs(runtime))
                # htop is what a person runs in the session terminal; openssh-server carries the
                # sftp-server the engine's SFTP listener starts for a folder (modules/sessions/sftp.go).
                for package in ("vim-enhanced", "less", "procps-ng", "curl", "jq", "iproute", "tar", "gzip",
                                "gh", "openssh-clients", "nmap-ncat", "htop", "openssh-server"):
                    self.assertIn(package, install.split())
                # A confined session's ssh reaches a declared host through the session
                # proxy's CONNECT tunnel (modules/sessions/egress), and only then.
                self.assertIn('Match exec "printenv HTTPS_PROXY | grep -q ."', runtime)
                self.assertIn('ProxyCommand ncat --proxy "$(echo "$HTTPS_PROXY" | cut -d/ -f3)" --proxy-type http %h %p', runtime)
                # The main file alone: ssh refuses an included file that the session's user
                # namespace shows as owned by nobody, so AlmaLinux's drop-ins go.
                self.assertIn("RUN rm -f /etc/ssh/ssh_config.d/*.conf", runtime)
                self.assertIn("> /etc/ssh/ssh_config\n", runtime)
                self.assertNotIn("Include", re.search(r"RUN rm -f /etc/ssh/ssh_config.d/\*.conf.*?> /etc/ssh/ssh_config\n", runtime, re.S)[0])
                # ssh percent-expands a ProxyCommand and refuses a token it does not know, so
                # the only percent signs are its own %h and %p.
                command = re.search(r"ProxyCommand (.*?)'", runtime)[1]
                self.assertEqual(re.findall(r"%.", command), ["%h", "%p"])
                self.assertIn("COPY packaging/container/bashrc.sh /etc/olivares-bashrc", runtime)
                self.assertIn("printf '%s\\n' '. /etc/olivares-bashrc' >> /etc/bashrc", runtime)
                self.assertIn("USER 65532:65532", runtime)
                self.assertIn("ENV HOME=/var/lib/olivares/home", runtime)

    def test_an_init_reaps_orphans_under_the_engine(self):
        # The engine is not an init: a session's process that ends after its parent stays a
        # zombie for the life of the container unless PID 1 reaps it. The init is in the image,
        # so docker run, Compose and Kubernetes all get it without a flag: AppStream's catatonit,
        # which also reaps as a subreaper when a runtime's own init (docker run --init) is PID 1.
        # The engine starts first only to check the processor (the userland needs x86-64-v2) and
        # replaces itself with catatonit, which stays PID 1.
        for name in ("Dockerfile", "packaging/container/Dockerfile.release"):
            with self.subTest(dockerfile=name):
                runtime = runtime_of(name)
                install = " ".join(dnf_installs(runtime))
                self.assertIn("catatonit", install.split())
                self.assertNotIn("tini", install.split())
                entrypoint = re.findall(r"^ENTRYPOINT (.*)$", runtime, re.M)
                self.assertEqual([json.loads(e) for e in entrypoint],
                                 [["/usr/local/bin/olivares", "__cpu-floor", "x86-64-v2",
                                   "/usr/libexec/catatonit/catatonit", "--", "/usr/local/bin/olivares"]])
                self.assertIn('CMD ["serve", "--data-dir", "/var/lib/olivares"]', runtime)

    def test_session_image_and_packages_carry_the_terminal_and_sftp_tools(self):
        # The image a container session runs in has htop beside the tools it already has.
        recipe = (ROOT / "packaging/container/session/Containerfile").read_text()
        self.assertIn("htop", " ".join(re.findall(r"apt-get install (.*?)&&", recipe, re.S)).split())
        # The deb only suggests the sftp-server the engine's opt-in SFTP listener starts: a weak
        # dependency, so a host without it still installs and the listener says why it is off.
        nfpm = next(n for n in json.loads((ROOT / "packaging/nfpm/packages.json").read_text())["nfpms"]
                    if n.get("package_name") == "olivares" and "deb" in n.get("formats", []))
        deb = nfpm["overrides"]["deb"]
        self.assertIn("openssh-sftp-server", deb.get("suggests", []))
        self.assertIn("htop", deb.get("recommends", []))
        # Installing the deb never opens an SSH server: apt installs Recommends by default and follows the
        # Recommends of what it installs, and openssh-sftp-server (Debian, Ubuntu) recommends openssh-server.
        # Nothing the deb depends on or recommends may be, or bring, an SSH server.
        brings_sshd = {"openssh-server": "it is the SSH server",
                       "openssh-sftp-server": "apt follows its Recommends: openssh-server",
                       "ssh": "it depends on openssh-server",
                       "task-ssh-server": "it depends on openssh-server",
                       "dropbear": "it is an SSH server", "dropbear-bin": "it is an SSH server"}
        for field in ("depends", "recommends"):
            for relation in deb.get(field, []):
                for alternative in re.split(r"\s*\|\s*", relation):
                    name = alternative.split()[0] if alternative.split() else alternative
                    self.assertNotIn(name, brings_sshd, f"the deb {field[:-1]}s {name}: installing it brings an SSH "
                                     f"server onto the customer's machine ({brings_sshd.get(name)}); suggest it instead")
        # The rpm recommends no SSH server: the default preset of its family enables sshd at the
        # next boot. Its SFTP comes from an openssh-server the administrator installs, which the
        # rpm only suggests (dnf never installs a suggestion on its own).
        rpm = nfpm["overrides"]["rpm"]
        self.assertNotIn("openssh-server", rpm.get("recommends", []))
        self.assertIn("openssh-server", rpm.get("suggests", []))
        # htop is in EPEL only on the RHEL family; dnf installs it where a repository has it and
        # skips it otherwise, so the install never fails for it.
        self.assertIn("htop", rpm.get("recommends", []))
        install = (ROOT / "INSTALL.md").read_text()
        # The documented install may name the SELinux policy package before the engine's.
        self.assertRegex(install, r"sudo dnf install (-y )?(\./olivares-selinux_\S+\.rpm )?\./olivares_")
        for phrase in ("EPEL", "openssh-server"):
            self.assertIn(phrase, install)

    def test_the_packages_bring_git_and_the_documented_installs_resolve_it(self):
        # Git publication is on by default and journey 7 commits, pushes and opens a pull
        # request with the git on the engine's PATH. A package that needs a program for a
        # default feature declares it (Debian Policy 7.2), so every native package depends on
        # git, as the container image already ships it.
        nfpms = json.loads((ROOT / "packaging/nfpm/packages.json").read_text())["nfpms"]
        olivares = next(n for n in nfpms if n.get("id") == "olivares-nfpm")
        for fmt in ("deb", "rpm", "apk"):
            with self.subTest(format=fmt):
                self.assertIn("git", olivares["overrides"][fmt].get("depends", []))
        arch = next(n for n in nfpms if n.get("id") == "olivares-nfpm-archlinux")
        self.assertIn("git", arch.get("depends", []))
        for name in ("Dockerfile", "packaging/container/Dockerfile.release"):
            with self.subTest(dockerfile=name):
                install = " ".join(dnf_installs(runtime_of(name)))
                self.assertIn("git", install.split())
        # A dependency is only brought by a package manager that resolves it: dpkg -i and
        # rpm -i do not, so every documented install of a local package goes through apt or dnf.
        for doc in [
            "README.md",
            "INSTALL.md",
            *(str(p.relative_to(ROOT)) for p in sorted((ROOT / "docs/i18n").glob("README.*.md"))),
        ]:
            with self.subTest(doc=doc):
                text = (ROOT / doc).read_text()
                self.assertNotRegex(text, r"(dpkg -i|rpm -i) [^\n]*olivares_")
        install_text = (ROOT / "INSTALL.md").read_text()
        self.assertRegex(install_text, r"sudo dnf install -y (\./olivares-selinux_\S+\.rpm )?\./olivares_[^\n]*\.rpm")
        self.assertRegex(install_text, r"sudo apt-get install -y \./olivares_[^\n]*\.deb")

    def test_gh_and_htop_come_from_their_signed_repositories(self):
        # gh from GitHub's own repository (EPEL's is older than the floor), htop from EPEL, the RHEL
        # family's only source of it: each key checked by content, gpgcheck on, used for its one package.
        gh_key = "/etc/pki/rpm-gpg/githubcli-archive-keyring.asc"
        for name in ("Dockerfile", "packaging/container/Dockerfile.release"):
            with self.subTest(dockerfile=name):
                runtime = re.sub(r"\s*\\\n\s*", " ", runtime_of(name))
                installs = dnf_installs(runtime_of(name))
                self.assertEqual(len(installs), 4, "AlmaLinux's packages, epel-release, htop from EPEL, gh from GitHub")
                self.assertNotIn("gh", installs[0].split())
                self.assertNotIn("htop", installs[0].split())
                self.assertEqual(installs[1].split(), ["--setopt=install_weak_deps=False", "epel-release"])
                self.assertEqual(installs[2].split(), ["--setopt=install_weak_deps=False", "--setopt=epel.gpgcheck=1",
                                                       "--repo=baseos", "--repo=appstream", "--repo=epel", "htop"])
                self.assertEqual(installs[3].split(), ["--setopt=install_weak_deps=False", "--repo=gh-cli", "gh"])
                # EPEL's key is per architecture (AlmaLinux's own x86_64_v2 rebuild, Fedora's on aarch64), each
                # pinned by the sha256 of its key file before htop is installed from it.
                self.assertIn("x86_64) key=/etc/pki/rpm-gpg/RPM-GPG-KEY-AlmaLinux-10-EPEL-AltArch "
                              "sum=02edf9ce49dd1a000af1176552ba4a9dcfffbf00219efe17d4c996ee7e0545d0 ;;", runtime)
                self.assertIn("aarch64) key=/etc/pki/rpm-gpg/RPM-GPG-KEY-EPEL-10 "
                              "sum=de390fc168eae5ab2852e9e93d34a0b9ddf05cf9ce90ee28d97de26a4b1f6b93 ;;", runtime)
                self.assertIn('{ test "$(sha256sum < "$key")" = "$sum  -" ||', runtime)
                self.assertIn("dnf -y remove epel-release", runtime)
                self.assertIn("https://cli.github.com/packages/githubcli-archive-keyring.asc", runtime)
                self.assertIn(f'"$(sha256sum < {gh_key})" = '
                              '"cec6e9ed82d3949ca5f4428cc968b41ef5e7416cb3653cdfc2a421977663bbfd  -"', runtime)
                self.assertIn("'baseurl=https://cli.github.com/packages/rpm'", runtime)
                self.assertIn("'gpgcheck=1'", runtime)
                self.assertIn(f"'gpgkey=file://{gh_key}'", runtime)
                self.assertNotIn("gpgcheck=0", runtime)
                self.assertNotIn("--nogpgcheck", runtime)
                # Without the repository, dnf would find no gh at all; the floor holds its version.
                self.assertIn("floor gh \"$(rpm -q --qf '%{version}' gh)\" 2.103.3", runtime)

    def shell(self, term, interactive=True):
        self.assertTrue(RC.is_file(), "container shell defaults must be shipped")
        command = 'printf "home=%s\\n" "$HOME"; alias'
        argv = ["bash", "--noprofile", "--rcfile", str(RC), "-ic", command]
        if not interactive:
            argv = ["bash", "--noprofile", "--norc", "-c", '. "$1"; printf "home=%s\\n" "$HOME"; alias', "bash", str(RC)]
        return subprocess.run(argv, env={"PATH": os.environ["PATH"], "TERM": term, "HOME": "/var/lib/olivares/home"},
                              capture_output=True, text=True)

    def test_interactive_aliases_and_home(self):
        result = self.shell("xterm")
        self.assertEqual(result.returncode, 0, result.stderr)
        expected_home = "/root" if os.geteuid() == 0 else "/var/lib/olivares/home"
        for value in (f"home={expected_home}", "alias ll='ls -alF'", "alias l='ls -CF'",
                      "alias la='ls -A'", "alias lt='ls -altrh'", "alias ls='ls --color=auto'",
                      # SLES's alias.bash and ls.bash, adopted for both images, plus vi -> vim.
                      "alias o='less'", "alias ..='cd ..'", "alias ...='cd ../..'",
                      "alias cd..='cd ..'", "alias md='mkdir -p'", "alias rd='rmdir'",
                      "alias rehash='hash -r'", "alias dir='ls -l'", "alias ls-l='ls -l'",
                      "alias grep='grep --color=auto'", "alias egrep='grep -E --color=auto'",
                      "alias fgrep='grep -F --color=auto'", "alias vi='vim'"):
            self.assertIn(value, result.stdout)

    def test_dumb_terminal_keeps_sles_aliases_but_not_ls_colour(self):
        for term in ("dumb", ""):
            with self.subTest(term=term):
                result = self.shell(term)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertNotIn("alias ls=", result.stdout)
                # alias.bash defines the grep aliases unconditionally, and AlmaLinux's
                # /etc/profile.d/colorgrep.sh defines the same three on the appliance.
                self.assertIn("alias grep='grep --color=auto'", result.stdout)
                self.assertIn("alias lt='ls -altrh'", result.stdout)
                self.assertIn("alias vi='vim'", result.stdout)

    def test_noninteractive_shell_is_unchanged(self):
        result = self.shell("xterm", interactive=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "home=/var/lib/olivares/home\n")

    def test_nfpm_packages_archlinux_parity_and_rpm_only_container_hook(self):
        nfpms = json.loads((ROOT / "packaging/nfpm/packages.json").read_text())["nfpms"]
        main = next(n for n in nfpms if n.get("id") == "olivares-nfpm")
        arch = next(n for n in nfpms if n.get("id") == "olivares-nfpm-archlinux")

        def by_dst(contents, packager=None):
            return {
                c["dst"]: c
                for c in contents
                if c.get("packager") in (None, packager)
            }

        deb_dsts = by_dst(main["contents"], "deb")
        rpm_dsts = by_dst(main["contents"], "rpm")
        apk_dsts = by_dst(main["contents"], "apk")
        arch_dsts = by_dst(arch["contents"], "archlinux")

        # Arch Linux ships the same edition-switch units/helper, agentops drop-in migrator,
        # and firewalld service definition as deb and rpm.
        for dst in (
            "/usr/share/olivares/migrate-agentops-dropin.sh",
            "/usr/lib/systemd/system/olivares-edition-switch.path",
            "/usr/lib/systemd/system/olivares-edition-switch.service",
            "/usr/libexec/olivares/olivares-edition-switch",
            "/usr/lib/firewalld/services/olivares.xml",
        ):
            with self.subTest(dst=dst):
                self.assertIn(dst, deb_dsts)
                self.assertIn(dst, rpm_dsts)
                self.assertIn(dst, arch_dsts)
                self.assertEqual(arch_dsts[dst]["src"], rpm_dsts[dst]["src"])
                self.assertEqual(arch_dsts[dst].get("file_info"), rpm_dsts[dst].get("file_info"))

        # /usr/libexec/olivares-container-hook is an RPM-only second copy of the engine kept
        # for the SELinux policy's own label (modules/sessions/child_launch.go); non-RPM
        # packages must not double in size with a duplicate binary.
        hook = "/usr/libexec/olivares-container-hook"
        self.assertIn(hook, rpm_dsts)
        self.assertNotIn(hook, deb_dsts)
        self.assertNotIn(hook, apk_dsts)
        self.assertNotIn(hook, arch_dsts)

    def test_agentops_dockerfile_compliance(self):
        agentops = (ROOT / "packaging/container/Dockerfile.agentops").read_text()
        release = (ROOT / "packaging/container/Dockerfile.release").read_text()

        # AGPL legal documents (LICENSE, NOTICE, LICENSING.md, DISCLAIMER.md, LICENSES)
        # travel inside the image from the verified engine stage.
        self.assertIn("COPY --from=engine /usr/share/doc/olivares /usr/share/doc/olivares", agentops)

        # Dual-stack listen addresses (:8443 and :8444), not IPv4-only 0.0.0.0.
        self.assertNotIn("0.0.0.0:8443", agentops)
        self.assertNotIn("0.0.0.0:8444", agentops)
        self.assertIn('CMD ["serve", "--listen", ":8443", "--grpc-listen", ":8444", "--data-dir", "/var/lib/olivares"]', agentops)

        # VOLUME and HEALTHCHECK parity with Dockerfile.release.
        self.assertIn('VOLUME ["/var/lib/olivares"]', agentops)
        release_hc = re.search(r"^HEALTHCHECK .+$", release, re.M)
        self.assertIsNotNone(release_hc)
        self.assertIn(release_hc.group(0), agentops)

        # Minimal session/confinement runtime tools installed alongside ca-certificates and tini.
        apt_line = re.search(r"apt-get install -y --no-install-recommends ([^;]+);", agentops)
        self.assertIsNotNone(apt_line)
        pkgs = apt_line.group(1).split()
        for pkg in ("ca-certificates", "tini", "git", "bubblewrap", "passt", "slirp4netns"):
            self.assertIn(pkg, pkgs)


if __name__ == "__main__":
    unittest.main()
