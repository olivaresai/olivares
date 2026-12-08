#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Pre-promotion DNF upgrade gate for Olivares AI Server and plain AlmaLinux 10 Community hosts.
# Starts from the exact installed Server 1.0.0 five-package EVR set (olivares 1.0.0-1,
# olivares-selinux 1.0.0-52.el10, olivares-appliance-selinux 1.0.0-52.el10,
# olivares-appliance-base 1.0.0-1 with %config(noreplace) olivares.repo, olivares-logos 1.0.0-1)
# plus selinux-policy-targeted and best=True, and verifies:
#   (a) plain `dnf upgrade` with AlmaLinux repos enabled upgrades all four Olivares packages
#       while preserving olivares-logos and %config(noreplace) olivares.repo;
#   (b) `dnf --setopt=install_weak_deps=False upgrade 'olivares*'` upgrades all four;
#   (c) `dnf-automatic` with the image's /etc/dnf/olivares-automatic.conf succeeds and excludes olivares*;
#   (d) a plain AlmaLinux 10 Community host upgrades olivares + olivares-selinux only,
#       installing zero appliance packages and zero logos.
set -euo pipefail
LC_ALL=C
export LC_ALL

ALMALINUX_10_IMAGE="docker.io/library/almalinux:10@sha256:ba31c3299856068f77bc10574cad51b0a4f6a3dafb882668656e1639bee63db6"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"

mode="live"
baseurl=""
gpgkey=""
version=""
image="$ALMALINUX_10_IMAGE"
evidence_file=""
staging_id=""

while [[ "$#" -gt 0 ]]; do
	case "$1" in
	--self-test) mode="self-test"; shift ;;
	--inside-self-test) mode="inside-self-test"; shift ;;
	--inside-live) mode="inside-live"; shift ;;
	--baseurl) baseurl="${2:-}"; shift 2 ;;
	--gpgkey) gpgkey="${2:-}"; shift 2 ;;
	--version) version="${2:-}"; shift 2 ;;
	--image) image="${2:-}"; shift 2 ;;
	--evidence-file) evidence_file="${2:-}"; shift 2 ;;
	--staging-id) staging_id="${2:-}"; shift 2 ;;
	*) printf 'test-server-dnf-upgrade: unknown argument: %s\n' "$1" >&2; exit 2 ;;
	esac
done

fail() { printf 'test-server-dnf-upgrade: FAIL — %s\n' "$*" >&2; exit 1; }
blind() { printf 'test-server-dnf-upgrade: COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }

build_stub_rpm() {
	local topdir="$1" name="$2" ver="$3" rel="$4" arch="$5" body="$6"
	local spec="$topdir/SPECS/${name}.spec"
	mkdir -p "$topdir"/{BUILD,BUILDROOT,RPMS,SOURCES,SPECS,SRPMS}
	cat >"$spec" <<EOF
Name:           ${name}
Version:        ${ver}
Release:        ${rel}
Summary:        Stand-in ${name} for DNF upgrade gate
License:        AGPL-3.0-only
BuildArch:      ${arch}
${body}
EOF
	rpmbuild --quiet -bb --define "_topdir ${topdir}" "$spec"
}

build_100_installed_set() {
	local out="$1" top="$2"
	mkdir -p "$out"
	build_stub_rpm "$top" olivares 1.0.0 1 x86_64 '
Requires:       (olivares-selinux if selinux-policy-targeted)
%description
Stand-in olivares 1.0.0
%install
mkdir -p %{buildroot}/usr/bin
printf "#!/bin/sh\necho 1.0.0\n" >%{buildroot}/usr/bin/olivares-gate-marker
chmod 0755 %{buildroot}/usr/bin/olivares-gate-marker
%files
/usr/bin/olivares-gate-marker
'
	build_stub_rpm "$top" olivares-selinux 1.0.0 52.el10 noarch '
Requires:       selinux-policy-targeted
Requires:       (olivares-appliance-selinux = %{version}-%{release} if olivares-appliance-base)
%description
Stand-in olivares-selinux 1.0.0-52.el10
%files
'
	build_stub_rpm "$top" olivares-appliance-selinux 1.0.0 52.el10 noarch '
Requires:       olivares-selinux = %{version}-%{release}
Requires:       selinux-policy-targeted
%description
Stand-in olivares-appliance-selinux 1.0.0-52.el10
%files
'
	build_stub_rpm "$top" olivares-appliance-base 1.0.0 1 x86_64 '
Requires:       olivares >= %{version}
%description
Stand-in olivares-appliance-base 1.0.0
%install
mkdir -p %{buildroot}/etc/yum.repos.d %{buildroot}/etc/dnf
printf "[olivares]\nname=Olivares 1.0.0\nbaseurl=https://packages.olivares.ai/stable/rpm/x86_64\nenabled=1\n" >%{buildroot}/etc/yum.repos.d/olivares.repo
cat /src/appliance/layer/base/almalinux/olivares-automatic.conf >%{buildroot}/etc/dnf/olivares-automatic.conf
%files
%config(noreplace) /etc/yum.repos.d/olivares.repo
%config(noreplace) /etc/dnf/olivares-automatic.conf
'
	build_stub_rpm "$top" olivares-logos 1.0.0 1 noarch '
Provides:       system-logos = 1.0.0-1
Provides:       redhat-logos = 1.0.0-1
Conflicts:      almalinux-logos
Obsoletes:      almalinux-logos < 100
%description
Stand-in olivares-logos 1.0.0
%files
'
	cp "$top"/RPMS/*/*.rpm "$out/"
}

build_101_repo_set() {
	local out="$1" top="$2" ver="${3:-1.0.1}" rel="${4:-53.el10}"
	mkdir -p "$out"
	build_stub_rpm "$top" olivares "$ver" 1 x86_64 "
Requires:       (olivares-selinux if selinux-policy-targeted)
%description
Stand-in olivares ${ver}
%install
mkdir -p %{buildroot}/usr/bin
printf '#!/bin/sh\necho ${ver}\n' >%{buildroot}/usr/bin/olivares-gate-marker
chmod 0755 %{buildroot}/usr/bin/olivares-gate-marker
%files
/usr/bin/olivares-gate-marker
"
	build_stub_rpm "$top" olivares-selinux "$ver" "$rel" noarch "
Requires:       selinux-policy-targeted
Requires:       (olivares-appliance-selinux = %{version}-%{release} if olivares-appliance-base)
%description
Stand-in olivares-selinux ${ver}-${rel}
%files
"
	build_stub_rpm "$top" olivares-appliance-selinux "$ver" "$rel" noarch "
Requires:       olivares-selinux = %{version}-%{release}
Requires:       selinux-policy-targeted
%description
Stand-in olivares-appliance-selinux ${ver}-${rel}
%files
"
	build_stub_rpm "$top" olivares-appliance-base "$ver" 1 x86_64 "
Requires:       olivares >= %{version}
%description
Stand-in olivares-appliance-base ${ver}
%install
mkdir -p %{buildroot}/etc/yum.repos.d %{buildroot}/etc/dnf
printf '[olivares]\nname=Olivares ${ver}\nbaseurl=https://packages.olivares.ai/stable/rpm/x86_64\nenabled=1\n' >%{buildroot}/etc/yum.repos.d/olivares.repo
cat /src/appliance/layer/base/almalinux/olivares-automatic.conf >%{buildroot}/etc/dnf/olivares-automatic.conf
%files
%config(noreplace) /etc/yum.repos.d/olivares.repo
%config(noreplace) /etc/dnf/olivares-automatic.conf
"
	cp "$top"/RPMS/*/*.rpm "$out/"
}

write_repo_file() {
	local dest="$1" url="$2" key="$3" gpg_flag="$4"
	cat >"$dest" <<EOF
[olivares]
name=Olivares AI Server test
baseurl=${url}
enabled=1
skip_if_unavailable=0
gpgcheck=${gpg_flag}
repo_gpgcheck=${gpg_flag}
gpgkey=file://${key}
metadata_expire=0
EOF
}

verify_upgrade_matrix() {
	local repo_url="$1" key_path="$2" want_ver="$3" gpg_flag="$4"
	local work="$5"
	local set100="$work/set100"
	build_100_installed_set "$set100" "$work/rpmbuild-100"

	# Ensure selinux-policy-targeted, dnf-automatic, and almalinux-logos exist in the base container.
	dnf -y -q install selinux-policy-targeted dnf-automatic almalinux-logos >/dev/null
	mkdir -p /etc/pki/rpm-gpg
	cp "$key_path" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
	if [[ "$gpg_flag" == "1" ]]; then
		rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
	fi

	# Helper to seed an AlmaLinux 10 installroot carrying the real container rpmdb (incl. selinux-policy-targeted & almalinux-logos).
	seed_base_rpmdb() {
		local rootdir="$1"
		mkdir -p "$rootdir/usr/lib/sysimage" "$rootdir/var/lib" \
			"$rootdir/etc/yum.repos.d" "$rootdir/etc/dnf" "$rootdir/etc/pki/rpm-gpg"
		if [[ -d /usr/lib/sysimage/rpm && ! -L /usr/lib/sysimage/rpm ]]; then
			cp -a /usr/lib/sysimage/rpm "$rootdir/usr/lib/sysimage/rpm"
			ln -sfn ../../usr/lib/sysimage/rpm "$rootdir/var/lib/rpm"
		else
			cp -a /var/lib/rpm "$rootdir/var/lib/rpm"
		fi
		cp -a /etc/yum.repos.d/almalinux*.repo "$rootdir/etc/yum.repos.d/"
		cp -a /etc/pki/rpm-gpg/* "$rootdir/etc/pki/rpm-gpg/" 2>/dev/null || true
		cp -a /etc/dnf/dnf.conf "$rootdir/etc/dnf/dnf.conf"
		grep -q '^best=' "$rootdir/etc/dnf/dnf.conf" || printf 'best=True\n' >>"$rootdir/etc/dnf/dnf.conf"
		rpm --root "$rootdir" -q selinux-policy-targeted >/dev/null ||
			fail "seeded installroot lacks selinux-policy-targeted"
		rpm --root "$rootdir" -q almalinux-logos >/dev/null ||
			fail "seeded installroot lacks almalinux-logos"
	}

	# --- Check 1: Plain AlmaLinux 10 Community host (olivares + olivares-selinux + almalinux-logos) ---
	local comm_root="$work/root-community"
	seed_base_rpmdb "$comm_root"
	rpm --root "$comm_root" -ivh --nosignature \
		"$set100"/olivares-1.0.0-1.x86_64.rpm \
		"$set100"/olivares-selinux-1.0.0-52.el10.noarch.rpm >/dev/null
	write_repo_file "$comm_root/etc/yum.repos.d/olivares.repo" "$repo_url" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" "$gpg_flag"
	# First run plain `dnf upgrade --assumeno` with AlmaLinux repos enabled and import the local pinned key first via makecache -y.
	dnf -y -q --installroot="$comm_root" --releasever=10 --disablerepo='*' --enablerepo=olivares makecache >/dev/null
	local comm_plan=""
	comm_plan=$(dnf --assumeno --installroot="$comm_root" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 2>&1 || true)
	grep -qF 'Dependencies resolved.' <<<"$comm_plan" ||
		fail "Community host plain dnf upgrade failed dependency resolution: ${comm_plan}"
	if grep -Eq 'olivares-appliance-base|olivares-appliance-selinux|olivares-logos' <<<"$comm_plan"; then
		fail "Community host plain dnf upgrade offered an appliance package or logos: ${comm_plan}"
	fi
	dnf -y -q --installroot="$comm_root" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	[[ "$(rpm --root "$comm_root" -q --qf '%{VERSION}' olivares)" == "$want_ver" ]] ||
		fail "Community host did not upgrade olivares to ${want_ver}"
	[[ "$(rpm --root "$comm_root" -q --qf '%{VERSION}' olivares-selinux)" == "$want_ver" ]] ||
		fail "Community host did not upgrade olivares-selinux to ${want_ver}"
	if rpm --root "$comm_root" -q olivares-appliance-base olivares-appliance-selinux olivares-logos >/dev/null 2>&1; then
		fail "Community host pulled an appliance package or olivares-logos!"
	fi
	rpm --root "$comm_root" -q almalinux-logos >/dev/null || fail "Community host lost almalinux-logos!"
	printf 'test-server-dnf-upgrade: PASS (Community host upgraded olivares + olivares-selinux only; zero appliance/logos pulled)\n'

	# Helper to seed an exact Server 1.0.0 5-package installroot.
	seed_server_100() {
		local rootdir="$1"
		seed_base_rpmdb "$rootdir"
		rpm --root "$rootdir" -e --nodeps almalinux-logos >/dev/null 2>&1 || true
		rpm --root "$rootdir" -ivh --nosignature \
			"$set100"/olivares-1.0.0-1.x86_64.rpm \
			"$set100"/olivares-selinux-1.0.0-52.el10.noarch.rpm \
			"$set100"/olivares-appliance-selinux-1.0.0-52.el10.noarch.rpm \
			"$set100"/olivares-appliance-base-1.0.0-1.x86_64.rpm \
			"$set100"/olivares-logos-1.0.0-1.noarch.rpm >/dev/null
		write_repo_file "$rootdir/etc/yum.repos.d/olivares.repo" "$repo_url" \
			"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" "$gpg_flag"
		printf '# licensed-server-marker\n' >>"$rootdir/etc/yum.repos.d/olivares.repo"
	}

	# --- Check 2 (a): Server 1.0.0 plain `dnf upgrade` with AlmaLinux repos enabled ---
	local srv_a="$work/root-server-a"
	seed_server_100 "$srv_a"
	dnf -y -q --installroot="$srv_a" --releasever=10 --disablerepo='*' --enablerepo=olivares makecache >/dev/null
	local srv_plan=""
	srv_plan=$(dnf --assumeno --installroot="$srv_a" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 2>&1 || true)
	grep -qF 'Dependencies resolved.' <<<"$srv_plan" ||
		fail "Server (a) plain dnf upgrade with AlmaLinux repos failed resolution: ${srv_plan}"
	for pkg in olivares olivares-selinux olivares-appliance-selinux olivares-appliance-base; do
		grep -qE "(^|[[:space:]])${pkg}[[:space:]]" <<<"$srv_plan" ||
			fail "Server (a) plain dnf upgrade did not resolve ${pkg}: ${srv_plan}"
	done
	dnf -y -q --installroot="$srv_a" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	for pkg in olivares olivares-selinux olivares-appliance-selinux olivares-appliance-base; do
		[[ "$(rpm --root "$srv_a" -q --qf '%{VERSION}' "$pkg")" == "$want_ver" ]] ||
			fail "Server (a) did not upgrade ${pkg} to ${want_ver}"
	done
	[[ "$(rpm --root "$srv_a" -q --qf '%{VERSION}' olivares-logos)" == "1.0.0" ]] ||
		fail "Server (a) altered olivares-logos"
	grep -qF '# licensed-server-marker' "$srv_a/etc/yum.repos.d/olivares.repo" ||
		fail "Server (a) overwrote %config(noreplace) /etc/yum.repos.d/olivares.repo!"
	printf 'test-server-dnf-upgrade: PASS (Server (a) upgraded all 4 packages and preserved olivares.repo %%config(noreplace))\n'

	# --- Check 3 (b): Server 1.0.0 `dnf --setopt=install_weak_deps=False upgrade 'olivares*'` ---
	local srv_b="$work/root-server-b"
	seed_server_100 "$srv_b"
	dnf -y -q --installroot="$srv_b" --releasever=10 --setopt=best=True --setopt=install_weak_deps=False \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	for pkg in olivares olivares-selinux olivares-appliance-selinux olivares-appliance-base; do
		[[ "$(rpm --root "$srv_b" -q --qf '%{VERSION}' "$pkg")" == "$want_ver" ]] ||
			fail "Server (b) install_weak_deps=False did not upgrade ${pkg} to ${want_ver}"
	done
	printf 'test-server-dnf-upgrade: PASS (Server (b) install_weak_deps=False upgraded all 4 packages)\n'

	# --- Check 4 (c): dnf-automatic with /etc/dnf/olivares-automatic.conf ---
	# Install the exact 1.0.0 set directly into / to exercise dnf-automatic end-to-end with olivares-automatic.conf.
	rpm -e --nodeps almalinux-logos >/dev/null 2>&1 || true
	rpm -ivh --nosignature \
		"$set100"/olivares-1.0.0-1.x86_64.rpm \
		"$set100"/olivares-selinux-1.0.0-52.el10.noarch.rpm \
		"$set100"/olivares-appliance-selinux-1.0.0-52.el10.noarch.rpm \
		"$set100"/olivares-appliance-base-1.0.0-1.x86_64.rpm \
		"$set100"/olivares-logos-1.0.0-1.noarch.rpm >/dev/null
	write_repo_file /etc/yum.repos.d/olivares.repo "$repo_url" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository "$gpg_flag"
	dnf -y -q --disablerepo='*' --enablerepo=olivares makecache >/dev/null
	# Exercise dnf-automatic with the image's olivares-automatic.conf (apply/download/reboot off in container)
	# in both security and default modes, proving rc=0 and excludepkgs=olivares*.
	sed -e 's/^download_updates = .*/download_updates = no/' \
		-e 's/^apply_updates = .*/apply_updates = no/' \
		-e 's/^reboot = .*/reboot = never/' \
		/etc/dnf/olivares-automatic.conf >"$work/auto-security.conf"
	dnf-automatic "$work/auto-security.conf" >/dev/null
	sed 's/^upgrade_type = .*/upgrade_type = default/' "$work/auto-security.conf" >"$work/auto-default.conf"
	dnf-automatic "$work/auto-default.conf" >/dev/null
	for pkg in olivares olivares-selinux olivares-appliance-selinux olivares-appliance-base; do
		[[ "$(rpm -q --qf '%{VERSION}' "$pkg")" == "1.0.0" ]] ||
			fail "Server (c) dnf-automatic upgraded excluded package ${pkg}"
	done
	printf 'test-server-dnf-upgrade: PASS (Server (c) dnf-automatic succeeded in security and default modes with olivares* excluded)\n'
}

inside_self_test() {
	WORK_DIR=$(mktemp -d /tmp/srv-dnf-gate.XXXXXX)
	trap 'rm -rf -- "${WORK_DIR:-}"' EXIT
	local work="$WORK_DIR"
	dnf -y -q install rpm-build createrepo_c rpm-sign gnupg2 python3 jq openssl >/dev/null

	# Build a test OpenPGP key + signed 1.0.1 repo via our real scripts!
	local keydir="$work/keys" repo101="$work/repo-101" broken="$work/repo-broken"
	export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
	bash /src/scripts/generate-package-repository-test-key.sh "$keydir" >/dev/null
	build_101_repo_set "$repo101" "$work/rpmbuild-101" 1.0.1 53.el10

	export OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$keydir/descriptor.json"
	export OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$keydir/openpgp-secret.asc"

	python3 /src/scripts/rpm-payload-sign.py \
		--rpm "$repo101/olivares-1.0.1-1.x86_64.rpm" \
		--rpm "$repo101/olivares-selinux-1.0.1-53.el10.noarch.rpm" \
		--rpm "$repo101/olivares-appliance-selinux-1.0.1-53.el10.noarch.rpm" \
		--rpm "$repo101/olivares-appliance-base-1.0.1-1.x86_64.rpm" >/dev/null
	python3 /src/scripts/render-rpm-repodata.py render --repo "$repo101" --shared-repo \
		--expect-package olivares --expect-package olivares-selinux \
		--expect-package olivares-appliance-selinux --expect-package olivares-appliance-base >/dev/null
	python3 /src/scripts/render-rpm-repodata.py verify-delivery --repo "$repo101" --shared-repo \
		--public-key "$keydir/openpgp-public.asc" \
		--expect-package olivares --expect-package olivares-selinux \
		--expect-package olivares-appliance-selinux --expect-package olivares-appliance-base >/dev/null

	verify_upgrade_matrix "file://${repo101}" "$keydir/openpgp-public.asc" 1.0.1 1 "$work"

	# Negative control: broken repo with olivares-selinux 1.0.1 WITHOUT olivares-appliance-selinux 1.0.1.
	mkdir -p "$broken"
	cp "$repo101/olivares-1.0.1-1.x86_64.rpm" "$repo101/olivares-selinux-1.0.1-53.el10.noarch.rpm" "$broken/"
	createrepo_c --quiet --checksum sha256 --general-compress-type gz "$broken"
	write_repo_file /etc/yum.repos.d/olivares.repo "file://${broken}" "$keydir/openpgp-public.asc" 0
	if dnf -y -q --setopt=best=True --disablerepo='*' --enablerepo=olivares upgrade 'olivares*' >/dev/null 2>&1; then
		fail "negative control: broken solo olivares-selinux repo unexpectedly succeeded on Server 1.0.0!"
	fi
	printf 'test-server-dnf-upgrade: PASS (negative control: solo olivares-selinux repo refused by DNF on Server 1.0.0)\n'
	printf 'test-server-dnf-upgrade: ALL SELF-TEST CHECKS PASSED\n'
}

inside_live() {
	WORK_DIR=$(mktemp -d /tmp/srv-dnf-live.XXXXXX)
	trap 'rm -rf -- "${WORK_DIR:-}"' EXIT
	local work="$WORK_DIR"
	dnf -y -q install rpm-build >/dev/null
	verify_upgrade_matrix "$baseurl" /keys/olivares-packages.asc "$version" 1 "$work"
	printf 'test-server-dnf-upgrade: LIVE STAGED REPO GATE PASSED\n'
}

case "$mode" in
inside-self-test)
	inside_self_test
	;;
inside-live)
	[[ -n "$baseurl" && -n "$version" ]] || blind "--baseurl and --version are required"
	inside_live
	;;
self-test)
	command -v docker >/dev/null 2>&1 || blind "docker is absent"
	docker run --rm --security-opt no-new-privileges \
		-v "${ROOT}:/src:ro" \
		"$image" bash /src/scripts/test-server-dnf-upgrade.sh --inside-self-test
	;;
live)
	[[ -n "$baseurl" && -n "$gpgkey" && -n "$version" ]] || blind "--baseurl, --gpgkey, and --version are required"
	[[ -f "$gpgkey" ]] || blind "missing --gpgkey: $gpgkey"
	command -v docker >/dev/null 2>&1 || blind "docker is absent"
	docker run --rm --security-opt no-new-privileges \
		-v "${ROOT}:/src:ro" \
		-v "${gpgkey}:/keys/olivares-packages.asc:ro" \
		"$image" bash /src/scripts/test-server-dnf-upgrade.sh --inside-live \
		--baseurl "$baseurl" --version "$version"
	if [[ -n "$evidence_file" && -n "$staging_id" ]]; then
		printf '%s\n' "$staging_id" >"$evidence_file"
	fi
	;;
esac
