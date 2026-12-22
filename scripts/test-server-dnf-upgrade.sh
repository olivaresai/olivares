#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Pre-promotion DNF upgrade gate for Olivares AI Server and plain AlmaLinux 10 Community hosts.
# Supports every repository shape:
#   --shape full             (Community + Server appliance RPMs present on x86_64)
#   --shape community-paired (Community packages and olivares-appliance-selinux at the olivares-selinux EVR, while the
#                             Server release is absent or draft: a Server upgrades both policies and keeps its
#                             olivares-appliance-base)
#   --shape community-only   (Community packages only; requires olivares-selinux EVR not to break Server 1.0.0 best=True)
#
# Starts from the installed Server 1.0.0 five-package EVR set (olivares 1.0.0-1,
# olivares-selinux + olivares-appliance-selinux at SERVER_BASELINE_POLICY_EVR from
# scripts/package_repository_lib.py, olivares-appliance-base 1.0.0-1 with %config(noreplace)
# olivares.repo, olivares-logos 1.0.0-1) plus selinux-policy-targeted and best=True, and verifies:
#   (a) plain `dnf upgrade` with AlmaLinux repos enabled resolves cleanly and upgrades the
#       expected Olivares packages while preserving olivares-logos and %config(noreplace) olivares.repo;
#   (b) `dnf --setopt=install_weak_deps=False upgrade 'olivares*'` succeeds with coherent policy EVRs;
#   (c) `dnf-automatic` with the image's /etc/dnf/olivares-automatic.conf succeeds and excludes olivares*;
#   (d) a plain AlmaLinux 10 Community host (starting from published 1.0.0-1 + one release below
#       SERVER_BASELINE_POLICY_EVR) upgrades olivares + olivares-selinux only, installing zero
#       appliance packages and zero logos, and the upgrade guide's `dnf upgrade olivares` alone
#       brings the repository's olivares-selinux (the stand-in engine requires the policy as
#       packaging/nfpm/packages.json writes it).
set -euo pipefail
LC_ALL=C
export LC_ALL

ALMALINUX_10_IMAGE="docker.io/library/almalinux:10@sha256:ba31c3299856068f77bc10574cad51b0a4f6a3dafb882668656e1639bee63db6"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"

mode="live"
shape="full"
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
	--shape) shape="${2:-}"; shift 2 ;;
	--baseurl) baseurl="${2:-}"; shift 2 ;;
	--gpgkey) gpgkey="${2:-}"; shift 2 ;;
	--version) version="${2:-}"; shift 2 ;;
	--image) image="${2:-}"; shift 2 ;;
	--evidence-file) evidence_file="${2:-}"; shift 2 ;;
	--staging-id) staging_id="${2:-}"; shift 2 ;;
	*) printf 'test-server-dnf-upgrade: unknown argument: %s\n' "$1" >&2; exit 2 ;;
	esac
done

case "$shape" in
full | community-paired | community-only) ;;
*) printf 'test-server-dnf-upgrade: --shape must be full, community-paired or community-only (got %s)\n' "$shape" >&2; exit 2 ;;
esac

fail() { printf 'test-server-dnf-upgrade: FAIL — %s\n' "$*" >&2; exit 1; }
blind() { printf 'test-server-dnf-upgrade: COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }

SERVER_BASELINE_POLICY_EVR=""
BASELINE_POLICY_VER=""
BASELINE_POLICY_REL=""
COMMUNITY_100_POLICY_REL=""
CEILING_PLUS_ONE_REL=""

load_baseline_policy_evr() {
	SERVER_BASELINE_POLICY_EVR="$(python3 -I "$ROOT/scripts/package_repository_lib.py" --print-server-baseline-policy-evr)"
	[[ -n "$SERVER_BASELINE_POLICY_EVR" ]] || blind "could not read SERVER_BASELINE_POLICY_EVR from package_repository_lib.py"
	local parsed
	parsed="$(python3 -I - "$SERVER_BASELINE_POLICY_EVR" <<'PY'
import re, sys
evr = sys.argv[1].strip()
_, vr = evr.split(":", 1)
ver, rel = vr.rsplit("-", 1)
match = re.fullmatch(r"([0-9]+)(.*)", rel)
if not match:
    raise SystemExit(2)
num = int(match.group(1))
suffix = match.group(2)
print(ver)
print(rel)
print(f"{num - 1}{suffix}")
print(f"{num + 1}{suffix}")
PY
)"
	mapfile -t _evr_parts <<<"$parsed"
	BASELINE_POLICY_VER="${_evr_parts[0]}"
	BASELINE_POLICY_REL="${_evr_parts[1]}"
	COMMUNITY_100_POLICY_REL="${_evr_parts[2]}"
	CEILING_PLUS_ONE_REL="${_evr_parts[3]}"
}

rpm_evr() {
	local rootdir="$1" pkg="$2"
	rpm --root "$rootdir" -q --qf '%|EPOCH?{%{EPOCH}}:{0}|:%{VERSION}-%{RELEASE}' "$pkg"
}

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

# The settings of the Server's /etc/dnf/olivares-automatic.conf, which the installed 1.0.0 set carries. They are written
# here because this gate also runs in the Community repository, which does not hold the Server's sources; the self-test
# compares them with the Server's own file where that file is present.
automatic_conf() {
	cat <<'CONF'
[commands]
upgrade_type = security
download_updates = yes
apply_updates = yes
reboot = when-needed
reboot_command = "shutdown -r +1 'Rebooting after applying security updates'"
[emitters]
emit_via = stdio
[base]
excludepkgs = olivares*
CONF
}

# export-closure: absent-by-design appliance/layer/base/almalinux/olivares-automatic.conf — the Server's file, compared
#   only where the tree holds it; the Community export does not, and automatic_conf above serves there.
check_automatic_conf() {
	local source=/src/appliance/layer/base/almalinux/olivares-automatic.conf
	[[ -f "$source" ]] || return 0
	diff <(grep -Ev '^(#|$)' "$source") <(automatic_conf) >&2 ||
		fail "automatic_conf differs from the Server's olivares-automatic.conf (above)"
}

build_100_installed_set() {
	local out="$1" top="$2"
	mkdir -p "$out" "$top"
	automatic_conf >"$top/olivares-automatic.conf"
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
	# Published Community 1.0.0 shipped one release below SERVER_BASELINE_POLICY_EVR; Server 1.0.0 ISO shipped SERVER_BASELINE_POLICY_EVR.
	build_stub_rpm "$top" olivares-selinux "$BASELINE_POLICY_VER" "$COMMUNITY_100_POLICY_REL" noarch "
Requires:       selinux-policy-targeted
Requires:       (olivares-appliance-selinux = %{version}-%{release} if olivares-appliance-base)
%description
Stand-in olivares-selinux ${BASELINE_POLICY_VER}-${COMMUNITY_100_POLICY_REL} (published Community 1.0.0)
%files
"
	build_stub_rpm "$top" olivares-selinux "$BASELINE_POLICY_VER" "$BASELINE_POLICY_REL" noarch "
Requires:       selinux-policy-targeted
Requires:       (olivares-appliance-selinux = %{version}-%{release} if olivares-appliance-base)
%description
Stand-in olivares-selinux ${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL} (Server 1.0.0)
%files
"
	build_stub_rpm "$top" olivares-appliance-selinux "$BASELINE_POLICY_VER" "$BASELINE_POLICY_REL" noarch "
Requires:       olivares-selinux = %{version}-%{release}
Requires:       selinux-policy-targeted
%description
Stand-in olivares-appliance-selinux ${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}
%files
"
	build_stub_rpm "$top" olivares-appliance-base 1.0.0 1 x86_64 '
Requires:       olivares >= %{version}
%description
Stand-in olivares-appliance-base 1.0.0
%install
mkdir -p %{buildroot}/etc/yum.repos.d %{buildroot}/etc/dnf
printf "[olivares]\nname=Olivares 1.0.0\nbaseurl=https://packages.olivares.ai/stable/rpm/x86_64\nenabled=1\n" >%{buildroot}/etc/yum.repos.d/olivares.repo
cp %{_topdir}/olivares-automatic.conf %{buildroot}/etc/dnf/olivares-automatic.conf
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

# The candidate olivares's requirement on the policy package, as the release's rpm recipe
# (packaging/nfpm/packages.json) writes it, with the floor moved to this stand-in policy's own
# version-release: the guide's `dnf upgrade olivares` brings the policy only through it.
recipe_policy_requirement() {
	python3 -I - "$1" <<'PY'
import json, re, sys
data = json.load(open("/src/packaging/nfpm/packages.json"))
found = []
def walk(node):
    if isinstance(node, dict):
        for value in node.values():
            walk(value)
    elif isinstance(node, list):
        for value in node:
            walk(value)
    elif isinstance(node, str) and node.startswith("(olivares-selinux"):
        found.append(node)
walk(data)
if len(set(found)) != 1:
    raise SystemExit(f"packages.json: want one olivares-selinux requirement, found {sorted(set(found))}")
print(re.sub(r">= [^ )]+", ">= " + sys.argv[1], found[0]))
PY
}

# build_repo_set OUT TOP VERSION POLICY_VERSION POLICY_RELEASE [SHAPE]
build_repo_set() {
	local out="$1" top="$2" ver="$3" pol_ver="$4" pol_rel="$5" repo_shape="${6:-full}"
	local policy_req
	policy_req="$(recipe_policy_requirement "${pol_ver}-${pol_rel}")" || blind "could not read the policy requirement of packaging/nfpm/packages.json"
	mkdir -p "$out" "$top"
	automatic_conf >"$top/olivares-automatic.conf"
	build_stub_rpm "$top" olivares "$ver" 1 x86_64 "
Requires:       ${policy_req}
%description
Stand-in olivares ${ver}
%install
mkdir -p %{buildroot}/usr/bin
printf '#!/bin/sh\necho ${ver}\n' >%{buildroot}/usr/bin/olivares-gate-marker
chmod 0755 %{buildroot}/usr/bin/olivares-gate-marker
%files
/usr/bin/olivares-gate-marker
"
	build_stub_rpm "$top" olivares-selinux "$pol_ver" "$pol_rel" noarch "
Requires:       selinux-policy-targeted
Requires:       (olivares-appliance-selinux = %{version}-%{release} if olivares-appliance-base)
%description
Stand-in olivares-selinux ${pol_ver}-${pol_rel}
%pre
# The released policy package has scripts too.
exit 0
%files
"
	if [[ "$repo_shape" != community-only ]]; then
		build_stub_rpm "$top" olivares-appliance-selinux "$pol_ver" "$pol_rel" noarch "
Requires:       olivares-selinux = %{version}-%{release}
Requires:       selinux-policy-targeted
%description
Stand-in olivares-appliance-selinux ${pol_ver}-${pol_rel}
%files
"
	fi
	if [[ "$repo_shape" == full ]]; then
		build_stub_rpm "$top" olivares-appliance-base "$ver" 1 x86_64 "
Requires:       olivares >= %{version}
%description
Stand-in olivares-appliance-base ${ver}
%install
mkdir -p %{buildroot}/etc/yum.repos.d %{buildroot}/etc/dnf
printf '[olivares]\nname=Olivares ${ver}\nbaseurl=https://packages.olivares.ai/stable/rpm/x86_64\nenabled=1\n' >%{buildroot}/etc/yum.repos.d/olivares.repo
cp %{_topdir}/olivares-automatic.conf %{buildroot}/etc/dnf/olivares-automatic.conf
%files
%config(noreplace) /etc/yum.repos.d/olivares.repo
%config(noreplace) /etc/dnf/olivares-automatic.conf
"
	fi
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

ensure_base_packages() {
	local key_path="$1" gpg_flag="$2" clean_rpmdb="$3"
	if [[ -d "$clean_rpmdb" ]]; then
		return 0
	fi
	if ! rpm -q selinux-policy-targeted dnf-automatic almalinux-logos >/dev/null 2>&1; then
		dnf -y -q install selinux-policy-targeted dnf-automatic almalinux-logos >/dev/null
	fi
	mkdir -p /etc/pki/rpm-gpg
	cp "$key_path" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
	if [[ "$gpg_flag" == "1" ]]; then
		rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
	fi
	if [[ -d /usr/lib/sysimage/rpm && ! -L /usr/lib/sysimage/rpm ]]; then
		cp -a /usr/lib/sysimage/rpm "$clean_rpmdb"
	else
		cp -a /var/lib/rpm "$clean_rpmdb"
	fi
}

seed_base_rpmdb() {
	local rootdir="$1" clean_rpmdb="$2"
	mkdir -p "$rootdir/usr/lib/sysimage" "$rootdir/var/lib" \
		"$rootdir/etc/yum.repos.d" "$rootdir/etc/dnf" "$rootdir/etc/pki/rpm-gpg"
	if [[ -d /usr/lib/sysimage/rpm && ! -L /usr/lib/sysimage/rpm ]]; then
		cp -a "$clean_rpmdb" "$rootdir/usr/lib/sysimage/rpm"
		ln -sfn ../../usr/lib/sysimage/rpm "$rootdir/var/lib/rpm"
	else
		cp -a "$clean_rpmdb" "$rootdir/var/lib/rpm"
	fi
	cp -a /etc/yum.repos.d/almalinux*.repo "$rootdir/etc/yum.repos.d/"
	cp -a /etc/pki/rpm-gpg/* "$rootdir/etc/pki/rpm-gpg/" 2>/dev/null || true
	cp -a /etc/dnf/dnf.conf "$rootdir/etc/dnf/dnf.conf"
	grep -q '^best=' "$rootdir/etc/dnf/dnf.conf" || printf 'best=True\n' >>"$rootdir/etc/dnf/dnf.conf"
	# The root holds rpm's database and no files, so no package script can start in it (no /bin/sh): the transactions here
	# prove what dnf resolves and rpm installs. The clean rpm client gate runs the scripts of olivares; no gate of the
	# publication runs those of the policy packages.
	printf 'tsflags=noscripts,notriggers\n' >>"$rootdir/etc/dnf/dnf.conf"
	rpm --root "$rootdir" -q selinux-policy-targeted >/dev/null ||
		fail "seeded installroot lacks selinux-policy-targeted"
	rpm --root "$rootdir" -q almalinux-logos >/dev/null ||
		fail "seeded installroot lacks almalinux-logos"
}

seed_server_100() {
	local rootdir="$1" set100="$2" repo_url="$3" gpg_flag="$4" clean_rpmdb="$5"
	seed_base_rpmdb "$rootdir" "$clean_rpmdb"
	rpm --root "$rootdir" -e --nodeps almalinux-logos >/dev/null 2>&1 || true
	rpm --root "$rootdir" -ivh --nosignature \
		"$set100"/olivares-1.0.0-1.x86_64.rpm \
		"$set100/olivares-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		"$set100/olivares-appliance-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		"$set100"/olivares-appliance-base-1.0.0-1.x86_64.rpm \
		"$set100"/olivares-logos-1.0.0-1.noarch.rpm >/dev/null
	write_repo_file "$rootdir/etc/yum.repos.d/olivares.repo" "$repo_url" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" "$gpg_flag"
	printf '# licensed-server-marker\n' >>"$rootdir/etc/yum.repos.d/olivares.repo"
}

verify_upgrade_matrix() {
	local repo_url="$1" key_path="$2" want_ver="$3" gpg_flag="$4"
	local work="$5" run_shape="$6" set100="$7"
	local clean_rpmdb="$work/clean-rpmdb"

	ensure_base_packages "$key_path" "$gpg_flag" "$clean_rpmdb"

	# --- Check 1: Plain AlmaLinux 10 Community host (starting from published 1.0.0-1 + baseline-1) ---
	local comm_root="$work/root-community-${run_shape}-${want_ver}"
	seed_base_rpmdb "$comm_root" "$clean_rpmdb"
	rpm --root "$comm_root" -ivh --nosignature \
		"$set100"/olivares-1.0.0-1.x86_64.rpm \
		"$set100/olivares-selinux-${BASELINE_POLICY_VER}-${COMMUNITY_100_POLICY_REL}.noarch.rpm" >/dev/null
	write_repo_file "$comm_root/etc/yum.repos.d/olivares.repo" "$repo_url" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" "$gpg_flag"
	dnf -y -q --installroot="$comm_root" --releasever=10 --disablerepo='*' --enablerepo=olivares makecache >/dev/null

	# Query the repository's actual olivares-selinux EVR and verify the expected shape is really served.
	local repo_policy_evr repo_app_base repo_app_policy
	repo_policy_evr="$(dnf -q --installroot="$comm_root" --releasever=10 --disablerepo='*' --enablerepo=olivares \
		repoquery --latest-limit=1 --qf '%{epoch}:%{version}-%{release}' olivares-selinux | head -n 1)"
	[[ -n "$repo_policy_evr" ]] || fail "repository does not advertise olivares-selinux"
	repo_app_base="$(dnf -q --installroot="$comm_root" --releasever=10 --disablerepo='*' --enablerepo=olivares \
		repoquery --latest-limit=1 --qf '%{version}' olivares-appliance-base | head -n 1 || true)"
	repo_app_policy="$(dnf -q --installroot="$comm_root" --releasever=10 --disablerepo='*' --enablerepo=olivares \
		repoquery --latest-limit=1 --qf '%{epoch}:%{version}-%{release}' olivares-appliance-selinux | head -n 1 || true)"
	if [[ "$run_shape" == full ]]; then
		[[ "$repo_app_base" == "$want_ver" ]] ||
			fail "full-shape repository lacks olivares-appliance-base ${want_ver} (got '${repo_app_base}')"
		[[ "$repo_app_policy" == "$repo_policy_evr" ]] ||
			fail "full-shape repository olivares-appliance-selinux EVR '${repo_app_policy}' != '${repo_policy_evr}'"
	elif [[ "$run_shape" == community-paired ]]; then
		[[ -z "$repo_app_base" ]] ||
			fail "community-paired repository advertises olivares-appliance-base ${repo_app_base}"
		[[ "$repo_app_policy" == "$repo_policy_evr" ]] ||
			fail "community-paired repository olivares-appliance-selinux EVR '${repo_app_policy}' != '${repo_policy_evr}'"
	else
		[[ -z "$repo_app_base" && -z "$repo_app_policy" ]] ||
			fail "community-only repository unexpectedly advertises appliance RPMs (base='${repo_app_base}', policy='${repo_app_policy}')"
	fi

	local comm_plan=""
	comm_plan=$(dnf --assumeno --installroot="$comm_root" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 2>&1 || true)
	grep -qF 'Dependencies resolved.' <<<"$comm_plan" ||
		fail "Community host (${run_shape}) plain dnf upgrade failed dependency resolution: ${comm_plan}"
	if grep -Eq 'olivares-appliance-base|olivares-appliance-selinux|olivares-logos' <<<"$comm_plan"; then
		fail "Community host (${run_shape}) plain dnf upgrade offered an appliance package or logos: ${comm_plan}"
	fi
	dnf -y -q --installroot="$comm_root" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	[[ "$(rpm --root "$comm_root" -q --qf '%{VERSION}' olivares)" == "$want_ver" ]] ||
		fail "Community host (${run_shape}) did not upgrade olivares to ${want_ver}"
	[[ "$(rpm_evr "$comm_root" olivares-selinux)" == "$repo_policy_evr" ]] ||
		fail "Community host (${run_shape}) did not upgrade olivares-selinux to ${repo_policy_evr}"
	if rpm --root "$comm_root" -q olivares-appliance-base olivares-appliance-selinux olivares-logos >/dev/null 2>&1; then
		fail "Community host (${run_shape}) pulled an appliance package or olivares-logos!"
	fi
	rpm --root "$comm_root" -q almalinux-logos >/dev/null || fail "Community host (${run_shape}) lost almalinux-logos!"
	printf 'test-server-dnf-upgrade: PASS (Community host [%s] upgraded olivares %s + olivares-selinux %s only; zero appliance/logos pulled)\n' \
		"$run_shape" "$want_ver" "$repo_policy_evr"

	# --- Check 1a: the install guide's repository route on a new host, `dnf install olivares` ---
	local fresh_root="$work/root-community-fresh-${run_shape}-${want_ver}"
	seed_base_rpmdb "$fresh_root" "$clean_rpmdb"
	write_repo_file "$fresh_root/etc/yum.repos.d/olivares.repo" "$repo_url" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" "$gpg_flag"
	dnf -y -q --installroot="$fresh_root" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		install olivares >/dev/null
	[[ "$(rpm_evr "$fresh_root" olivares-selinux 2>/dev/null)" == "$repo_policy_evr" ]] ||
		fail "Community host (${run_shape}) dnf install olivares did not install olivares-selinux ${repo_policy_evr}"
	printf 'test-server-dnf-upgrade: PASS (Community host [%s] dnf install olivares brought olivares-selinux %s)\n' \
		"$run_shape" "$repo_policy_evr"

	# --- Check 1b: the upgrade guide's one command, `dnf upgrade olivares`, brings the policy package ---
	# Only the engine's requirement can bring it: without a version on that requirement the
	# engine upgrades alone and runs under the previous policy module.
	local guide_root="$work/root-community-guide-${run_shape}-${want_ver}"
	seed_base_rpmdb "$guide_root" "$clean_rpmdb"
	rpm --root "$guide_root" -ivh --nosignature \
		"$set100"/olivares-1.0.0-1.x86_64.rpm \
		"$set100/olivares-selinux-${BASELINE_POLICY_VER}-${COMMUNITY_100_POLICY_REL}.noarch.rpm" >/dev/null
	write_repo_file "$guide_root/etc/yum.repos.d/olivares.repo" "$repo_url" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" "$gpg_flag"
	dnf -y -q --installroot="$guide_root" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade olivares >/dev/null
	[[ "$(rpm --root "$guide_root" -q --qf '%{VERSION}' olivares)" == "$want_ver" ]] ||
		fail "Community host (${run_shape}) dnf upgrade olivares did not upgrade olivares to ${want_ver}"
	[[ "$(rpm_evr "$guide_root" olivares-selinux)" == "$repo_policy_evr" ]] ||
		fail "Community host (${run_shape}) dnf upgrade olivares left olivares-selinux at $(rpm_evr "$guide_root" olivares-selinux), not ${repo_policy_evr}: the engine's requirement on the policy package carries no version"
	# With the engine installed, the policy package can be neither removed nor taken back to the
	# previous release: rpm refuses both on the engine's requirement.
	local refusal=""
	refusal="$(rpm --root "$guide_root" -e --test olivares-selinux 2>&1)" &&
		fail "Community host (${run_shape}) let olivares-selinux be removed under olivares ${want_ver}"
	grep -qF 'needed by' <<<"$refusal" ||
		fail "Community host (${run_shape}) refused the policy package's removal for another reason: ${refusal}"
	refusal="$(rpm --root "$guide_root" -Uvh --oldpackage --test --nosignature \
		"$set100/olivares-selinux-${BASELINE_POLICY_VER}-${COMMUNITY_100_POLICY_REL}.noarch.rpm" 2>&1)" &&
		fail "Community host (${run_shape}) let olivares-selinux go back to ${BASELINE_POLICY_VER}-${COMMUNITY_100_POLICY_REL} under olivares ${want_ver}"
	grep -qF 'needed by' <<<"$refusal" ||
		fail "Community host (${run_shape}) refused the policy package's downgrade for another reason: ${refusal}"
	printf 'test-server-dnf-upgrade: PASS (Community host [%s] dnf upgrade olivares brought olivares-selinux %s; its removal and downgrade are refused)\n' \
		"$run_shape" "$repo_policy_evr"

	# --- Check 2 (a): Server 1.0.0 plain `dnf upgrade` with AlmaLinux repos enabled ---
	local srv_a="$work/root-server-a-${run_shape}-${want_ver}"
	seed_server_100 "$srv_a" "$set100" "$repo_url" "$gpg_flag" "$clean_rpmdb"
	dnf -y -q --installroot="$srv_a" --releasever=10 --disablerepo='*' --enablerepo=olivares makecache >/dev/null
	local srv_plan=""
	srv_plan=$(dnf --assumeno --installroot="$srv_a" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 2>&1 || true)
	grep -qF 'Dependencies resolved.' <<<"$srv_plan" ||
		fail "Server (a) [${run_shape}] plain dnf upgrade with AlmaLinux repos failed resolution: ${srv_plan}"
	grep -qE '(^|[[:space:]])olivares[[:space:]]' <<<"$srv_plan" ||
		fail "Server (a) [${run_shape}] plain dnf upgrade did not resolve olivares: ${srv_plan}"
	if [[ "$run_shape" == full ]]; then
		grep -qE '(^|[[:space:]])olivares-appliance-base[[:space:]]' <<<"$srv_plan" ||
			fail "Server (a) [full] plain dnf upgrade did not resolve olivares-appliance-base: ${srv_plan}"
	fi
	if [[ "$run_shape" != community-only && "$repo_policy_evr" != "$SERVER_BASELINE_POLICY_EVR" ]]; then
		for pkg in olivares-selinux olivares-appliance-selinux; do
			grep -qE "(^|[[:space:]])${pkg}[[:space:]]" <<<"$srv_plan" ||
				fail "Server (a) [${run_shape}] plain dnf upgrade did not resolve ${pkg}: ${srv_plan}"
		done
	fi

	dnf -y -q --installroot="$srv_a" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	[[ "$(rpm --root "$srv_a" -q --qf '%{VERSION}' olivares)" == "$want_ver" ]] ||
		fail "Server (a) [${run_shape}] did not upgrade olivares to ${want_ver}"
	if [[ "$run_shape" == full ]]; then
		[[ "$(rpm --root "$srv_a" -q --qf '%{VERSION}' olivares-appliance-base)" == "$want_ver" ]] ||
			fail "Server (a) [full] did not upgrade olivares-appliance-base to ${want_ver}"
	else
		[[ "$(rpm --root "$srv_a" -q --qf '%{VERSION}' olivares-appliance-base)" == "1.0.0" ]] ||
			fail "Server (a) [${run_shape}] unexpectedly altered olivares-appliance-base"
	fi
	if [[ "$run_shape" != community-only ]]; then
		[[ "$(rpm_evr "$srv_a" olivares-selinux)" == "$repo_policy_evr" ]] ||
			fail "Server (a) [${run_shape}] olivares-selinux EVR is not ${repo_policy_evr}"
		[[ "$(rpm_evr "$srv_a" olivares-appliance-selinux)" == "$repo_policy_evr" ]] ||
			fail "Server (a) [${run_shape}] olivares-appliance-selinux EVR is not ${repo_policy_evr}"
	else
		[[ "$(rpm_evr "$srv_a" olivares-selinux)" == "$SERVER_BASELINE_POLICY_EVR" ]] ||
			fail "Server (a) [community-only] drifted olivares-selinux EVR from ${SERVER_BASELINE_POLICY_EVR}"
		[[ "$(rpm_evr "$srv_a" olivares-appliance-selinux)" == "$SERVER_BASELINE_POLICY_EVR" ]] ||
			fail "Server (a) [community-only] drifted olivares-appliance-selinux EVR from ${SERVER_BASELINE_POLICY_EVR}"
	fi
	[[ "$(rpm --root "$srv_a" -q --qf '%{VERSION}' olivares-logos)" == "1.0.0" ]] ||
		fail "Server (a) [${run_shape}] altered olivares-logos"
	grep -qF '# licensed-server-marker' "$srv_a/etc/yum.repos.d/olivares.repo" ||
		fail "Server (a) [${run_shape}] overwrote %config(noreplace) /etc/yum.repos.d/olivares.repo!"
	printf 'test-server-dnf-upgrade: PASS (Server (a) [%s] resolved plain upgrade, upgraded coherently, and preserved olivares.repo %%config(noreplace))\n' \
		"$run_shape"

	# --- Check 3 (b): Server 1.0.0 `dnf --setopt=install_weak_deps=False upgrade 'olivares*'` ---
	local srv_b="$work/root-server-b-${run_shape}-${want_ver}"
	seed_server_100 "$srv_b" "$set100" "$repo_url" "$gpg_flag" "$clean_rpmdb"
	dnf -y -q --installroot="$srv_b" --releasever=10 --setopt=best=True --setopt=install_weak_deps=False \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	[[ "$(rpm --root "$srv_b" -q --qf '%{VERSION}' olivares)" == "$want_ver" ]] ||
		fail "Server (b) [${run_shape}] install_weak_deps=False did not upgrade olivares to ${want_ver}"
	if [[ "$run_shape" == full ]]; then
		[[ "$(rpm --root "$srv_b" -q --qf '%{VERSION}' olivares-appliance-base)" == "$want_ver" ]] ||
			fail "Server (b) [full] install_weak_deps=False did not upgrade olivares-appliance-base to ${want_ver}"
	fi
	if [[ "$run_shape" != community-only ]]; then
		[[ "$(rpm_evr "$srv_b" olivares-selinux)" == "$repo_policy_evr" ]] ||
			fail "Server (b) [${run_shape}] install_weak_deps=False olivares-selinux EVR mismatch"
		[[ "$(rpm_evr "$srv_b" olivares-appliance-selinux)" == "$repo_policy_evr" ]] ||
			fail "Server (b) [${run_shape}] install_weak_deps=False olivares-appliance-selinux EVR mismatch"
	else
		[[ "$(rpm_evr "$srv_b" olivares-selinux)" == "$(rpm_evr "$srv_b" olivares-appliance-selinux)" ]] ||
			fail "Server (b) [community-only] policy EVRs diverged"
	fi
	printf 'test-server-dnf-upgrade: PASS (Server (b) [%s] install_weak_deps=False upgraded coherently)\n' "$run_shape"

	# --- Check 4 (c): dnf-automatic with /etc/dnf/olivares-automatic.conf ---
	# Install the exact 1.0.0 set directly into / to exercise dnf-automatic end-to-end (dnf-automatic takes no --installroot).
	rpm -e --nodeps olivares olivares-selinux olivares-appliance-selinux olivares-appliance-base olivares-logos >/dev/null 2>&1 || true
	rpm -e --nodeps almalinux-logos >/dev/null 2>&1 || true
	rpm -ivh --nosignature \
		"$set100"/olivares-1.0.0-1.x86_64.rpm \
		"$set100/olivares-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		"$set100/olivares-appliance-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		"$set100"/olivares-appliance-base-1.0.0-1.x86_64.rpm \
		"$set100"/olivares-logos-1.0.0-1.noarch.rpm >/dev/null
	write_repo_file /etc/yum.repos.d/olivares.repo "$repo_url" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository "$gpg_flag"
	dnf -y -q --disablerepo='*' --enablerepo=olivares makecache >/dev/null
	sed -e 's/^download_updates = .*/download_updates = no/' \
		-e 's/^apply_updates = .*/apply_updates = no/' \
		-e 's/^reboot = .*/reboot = never/' \
		/etc/dnf/olivares-automatic.conf >"$work/auto-security-${run_shape}.conf"
	dnf-automatic "$work/auto-security-${run_shape}.conf" >/dev/null
	sed 's/^upgrade_type = .*/upgrade_type = default/' "$work/auto-security-${run_shape}.conf" >"$work/auto-default-${run_shape}.conf"
	dnf-automatic "$work/auto-default-${run_shape}.conf" >/dev/null
	for pkg in olivares olivares-selinux olivares-appliance-selinux olivares-appliance-base; do
		[[ "$(rpm -q --qf '%{VERSION}' "$pkg")" == "1.0.0" ]] ||
			fail "Server (c) [${run_shape}] dnf-automatic upgraded excluded package ${pkg}"
	done
	printf 'test-server-dnf-upgrade: PASS (Server (c) [%s] dnf-automatic succeeded in security and default modes with olivares* excluded)\n' "$run_shape"
}

inside_self_test() {
	WORK_DIR=$(mktemp -d /tmp/srv-dnf-gate.XXXXXX)
	trap 'rm -rf -- "${WORK_DIR:-}"' EXIT
	local work="$WORK_DIR"
	dnf -y -q install rpm-build createrepo_c rpm-sign gnupg2 python3 jq openssl >/dev/null
	load_baseline_policy_evr
	check_automatic_conf

	local keydir="$work/keys" set100="$work/set100"
	export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
	bash /src/scripts/generate-package-repository-test-key.sh "$keydir" >/dev/null
	export OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$keydir/descriptor.json"
	export OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$keydir/openpgp-secret.asc"

	build_100_installed_set "$set100" "$work/rpmbuild-100"

	# 1) Full shape with bumped policy EVR (1.0.2, olivares-selinux 1.0.0-55.el10 paired with olivares-appliance-selinux 1.0.0-55.el10).
	local repo_full102="$work/repo-full-102"
	build_repo_set "$repo_full102" "$work/rpmbuild-full-102" 1.0.2 1.0.0 55.el10 full
	python3 /src/scripts/rpm-payload-sign.py \
		--rpm "$repo_full102/olivares-1.0.2-1.x86_64.rpm" \
		--rpm "$repo_full102/olivares-selinux-1.0.0-55.el10.noarch.rpm" \
		--rpm "$repo_full102/olivares-appliance-selinux-1.0.0-55.el10.noarch.rpm" \
		--rpm "$repo_full102/olivares-appliance-base-1.0.2-1.x86_64.rpm" >/dev/null
	python3 /src/scripts/render-rpm-repodata.py render --repo "$repo_full102" --shared-repo \
		--expect-package olivares --expect-package olivares-selinux \
		--expect-package olivares-appliance-selinux --expect-package olivares-appliance-base >/dev/null
	python3 /src/scripts/render-rpm-repodata.py verify-delivery --repo "$repo_full102" --shared-repo \
		--public-key "$keydir/openpgp-public.asc" \
		--expect-package olivares --expect-package olivares-selinux \
		--expect-package olivares-appliance-selinux --expect-package olivares-appliance-base >/dev/null
	verify_upgrade_matrix "file://${repo_full102}" "$keydir/openpgp-public.asc" 1.0.2 1 "$work" full "$set100"

	# 2) Community-only shape with policy at SERVER_BASELINE_POLICY_EVR (1.0.1, no Server RPMs yet).
	local repo_comm101="$work/repo-comm-101"
	build_repo_set "$repo_comm101" "$work/rpmbuild-comm-101" 1.0.1 "$BASELINE_POLICY_VER" "$BASELINE_POLICY_REL" community-only
	python3 /src/scripts/rpm-payload-sign.py \
		--rpm "$repo_comm101/olivares-1.0.1-1.x86_64.rpm" \
		--rpm "$repo_comm101/olivares-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" >/dev/null
	python3 /src/scripts/render-rpm-repodata.py render --repo "$repo_comm101" --shared-repo --allow-community-only \
		--expect-package olivares --expect-package olivares-selinux >/dev/null
	python3 /src/scripts/render-rpm-repodata.py verify-delivery --repo "$repo_comm101" --shared-repo --allow-community-only \
		--public-key "$keydir/openpgp-public.asc" \
		--expect-package olivares --expect-package olivares-selinux >/dev/null
	verify_upgrade_matrix "file://${repo_comm101}" "$keydir/openpgp-public.asc" 1.0.1 1 "$work" community-only "$set100"

	# 3) Full 1.0.1 + two-step transition: Server 1.0.0 already upgraded during the 1.0.1 Community-only
	#    window later upgrades to the full 1.0.1 repo (Run 2 after Server 1.0.1 is published).
	local repo_full101="$work/repo-full-101"
	build_repo_set "$repo_full101" "$work/rpmbuild-full-101" 1.0.1 "$BASELINE_POLICY_VER" "$BASELINE_POLICY_REL" full
	python3 /src/scripts/rpm-payload-sign.py \
		--rpm "$repo_full101/olivares-1.0.1-1.x86_64.rpm" \
		--rpm "$repo_full101/olivares-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		--rpm "$repo_full101/olivares-appliance-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		--rpm "$repo_full101/olivares-appliance-base-1.0.1-1.x86_64.rpm" >/dev/null
	python3 /src/scripts/render-rpm-repodata.py render --repo "$repo_full101" --shared-repo \
		--expect-package olivares --expect-package olivares-selinux \
		--expect-package olivares-appliance-selinux --expect-package olivares-appliance-base >/dev/null
	verify_upgrade_matrix "file://${repo_full101}" "$keydir/openpgp-public.asc" 1.0.1 1 "$work" full "$set100"

	local srv_twostep="$work/root-server-a-community-only-1.0.1"
	write_repo_file "$srv_twostep/etc/yum.repos.d/olivares.repo" "file://${repo_full101}" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" 1
	printf '# licensed-server-marker\n' >>"$srv_twostep/etc/yum.repos.d/olivares.repo"
	dnf -y -q --installroot="$srv_twostep" --releasever=10 --refresh --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	[[ "$(rpm --root "$srv_twostep" -q --qf '%{VERSION}' olivares)" == "1.0.1" ]] ||
		fail "two-step Server lost olivares 1.0.1"
	[[ "$(rpm --root "$srv_twostep" -q --qf '%{VERSION}' olivares-appliance-base)" == "1.0.1" ]] ||
		fail "two-step Server did not upgrade olivares-appliance-base to 1.0.1 after Run 2"
	grep -qF '# licensed-server-marker' "$srv_twostep/etc/yum.repos.d/olivares.repo" ||
		fail "two-step Server overwrote %config(noreplace) olivares.repo"
	printf 'test-server-dnf-upgrade: PASS (two-step Server 1.0.0 -> 1.0.1 community-only -> 1.0.1 full upgraded cleanly)\n'

	# 4) Negative control (ceiling + 1): one release bump above SERVER_BASELINE_POLICY_EVR without Server RPMs
	#    is refused statically by render-rpm-repodata.py --allow-community-only AND breaks DNF best=True.
	local repo_ceiling_plus_one="$work/repo-ceiling-plus-one"
	build_repo_set "$repo_ceiling_plus_one" "$work/rpmbuild-ceiling-plus-one" 1.0.1 "$BASELINE_POLICY_VER" "$CEILING_PLUS_ONE_REL" community-only
	local ceiling_plus_one_err=""
	if ceiling_plus_one_err="$(python3 /src/scripts/render-rpm-repodata.py render --repo "$repo_ceiling_plus_one" --shared-repo --allow-community-only \
		--expect-package olivares --expect-package olivares-selinux 2>&1)"; then
		fail "ceiling+1 control: render-rpm-repodata.py unexpectedly accepted solo ${BASELINE_POLICY_VER}-${CEILING_PLUS_ONE_REL}!"
	fi
	grep -qF "Wait for the matching olivares-server release" <<<"$ceiling_plus_one_err" ||
		fail "ceiling+1 control: refusal message lacked actionable guidance: ${ceiling_plus_one_err}"
	grep -qF "SERVER_BASELINE_POLICY_EVR" <<<"$ceiling_plus_one_err" ||
		fail "ceiling+1 control: refusal message lacked ceiling warning: ${ceiling_plus_one_err}"
	rm -rf "$repo_ceiling_plus_one/repodata" "$repo_ceiling_plus_one/delivery.json" "$repo_ceiling_plus_one/checksums.txt"
	createrepo_c --quiet --checksum sha256 --general-compress-type gz "$repo_ceiling_plus_one"
	local srv_ceiling_plus_one="$work/root-server-ceiling-plus-one"
	seed_server_100 "$srv_ceiling_plus_one" "$set100" "file://${repo_ceiling_plus_one}" 0 "$work/clean-rpmdb"
	if dnf -y -q --installroot="$srv_ceiling_plus_one" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares upgrade 'olivares*' >/dev/null 2>&1; then
		fail "ceiling+1 control: solo ${BASELINE_POLICY_VER}-${CEILING_PLUS_ONE_REL} unexpectedly succeeded on Server 1.0.0!"
	fi
	printf 'test-server-dnf-upgrade: PASS (negative control: ceiling+1 %s-%s refused by renderer and DNF best=True)\n' \
		"$BASELINE_POLICY_VER" "$CEILING_PLUS_ONE_REL"

	# 5) Negative control (bumped policy alone): solo olivares-selinux 1.0.0-55.el10 WITHOUT olivares-appliance-selinux
	#    is refused BOTH statically by render-rpm-repodata.py --allow-community-only AND empirically by DNF best=True.
	local broken="$work/repo-broken"
	mkdir -p "$broken"
	cp "$repo_full102/olivares-1.0.2-1.x86_64.rpm" "$repo_full102/olivares-selinux-1.0.0-55.el10.noarch.rpm" "$broken/"
	if python3 /src/scripts/render-rpm-repodata.py render --repo "$broken" --shared-repo --allow-community-only \
		--expect-package olivares --expect-package olivares-selinux >/dev/null 2>&1; then
		fail "bumped-alone control: render-rpm-repodata.py unexpectedly accepted solo bumped olivares-selinux 1.0.0-55.el10!"
	fi
	rm -rf "$broken/repodata" "$broken/delivery.json" "$broken/checksums.txt"
	createrepo_c --quiet --checksum sha256 --general-compress-type gz "$broken"
	local srv_neg="$work/root-server-neg"
	seed_server_100 "$srv_neg" "$set100" "file://${broken}" 0 "$work/clean-rpmdb"
	if dnf -y -q --installroot="$srv_neg" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares upgrade 'olivares*' >/dev/null 2>&1; then
		fail "bumped-alone control: broken solo bumped olivares-selinux repo unexpectedly succeeded on Server 1.0.0!"
	fi
	printf 'test-server-dnf-upgrade: PASS (negative control: solo bumped 1.0.0-55.el10 refused by renderer and DNF best=True)\n'

	# 6) Negative control (bumped + retained 1.0.0 set): bumped 1.0.0-55.el10 PLUS retained 1.0.0/baseline full set
	#    still breaks DNF best=True on Server 1.0.0.
	local repo_retained="$work/repo-bumped-retained"
	mkdir -p "$repo_retained"
	cp "$repo_full102/olivares-1.0.2-1.x86_64.rpm" \
		"$repo_full102/olivares-selinux-1.0.0-55.el10.noarch.rpm" \
		"$set100/olivares-1.0.0-1.x86_64.rpm" \
		"$set100/olivares-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		"$set100/olivares-appliance-base-1.0.0-1.x86_64.rpm" \
		"$set100/olivares-appliance-selinux-${BASELINE_POLICY_VER}-${BASELINE_POLICY_REL}.noarch.rpm" \
		"$repo_retained/"
	createrepo_c --quiet --checksum sha256 --general-compress-type gz "$repo_retained"
	local srv_retained="$work/root-server-retained"
	seed_server_100 "$srv_retained" "$set100" "file://${repo_retained}" 0 "$work/clean-rpmdb"
	if dnf -y -q --installroot="$srv_retained" --releasever=10 --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares upgrade 'olivares*' >/dev/null 2>&1; then
		fail "retained-set control: bumped 55.el10 + retained 1.0.0 set unexpectedly succeeded under best=True on Server 1.0.0!"
	fi
	printf 'test-server-dnf-upgrade: PASS (negative control: bumped 55.el10 + retained 1.0.0 set still refused by DNF best=True)\n'

	# 7) Paired shape (1.0.2 with both policies at 1.0.0-55.el10 and no olivares-appliance-base, while no Server 1.0.2 is
	#    published): a Server 1.0.0 upgrades and keeps its base, and the same Server takes the full 1.0.2 set later.
	local repo_paired102="$work/repo-paired-102"
	mkdir -p "$repo_paired102"
	cp "$repo_full102"/{olivares-1.0.2-1.x86_64,olivares-selinux-1.0.0-55.el10.noarch,olivares-appliance-selinux-1.0.0-55.el10.noarch}.rpm \
		"$repo_paired102/"
	local paired_args=(--repo "$repo_paired102" --shared-repo --policy-pair-only
		--expect-package olivares --expect-package olivares-selinux --expect-package olivares-appliance-selinux)
	python3 /src/scripts/render-rpm-repodata.py render "${paired_args[@]}" >/dev/null
	python3 /src/scripts/render-rpm-repodata.py verify-delivery "${paired_args[@]}" --public-key "$keydir/openpgp-public.asc" >/dev/null
	verify_upgrade_matrix "file://${repo_paired102}" "$keydir/openpgp-public.asc" 1.0.2 1 "$work" community-paired "$set100"
	local srv_paired="$work/root-server-a-community-paired-1.0.2"
	write_repo_file "$srv_paired/etc/yum.repos.d/olivares.repo" "file://${repo_full102}" \
		"/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" 1
	dnf -y -q --installroot="$srv_paired" --releasever=10 --refresh --setopt=best=True \
		--disablerepo='*' --enablerepo=olivares --enablerepo=baseos --enablerepo=appstream \
		upgrade 'olivares*' >/dev/null
	[[ "$(rpm --root "$srv_paired" -q --qf '%{VERSION}' olivares-appliance-base)" == "1.0.2" ]] ||
		fail "a Server upgraded to the paired 1.0.2 did not take olivares-appliance-base 1.0.2 once it was published"
	printf 'test-server-dnf-upgrade: PASS (Server 1.0.0 -> 1.0.2 community-paired -> 1.0.2 full upgraded cleanly)\n'
	# The shape is exact: neither renderer flag accepts the other's packages.
	local rejected
	for rejected in "$repo_full102" "$broken"; do
		rm -rf "$work/repo-paired-refused"
		mkdir -p "$work/repo-paired-refused"
		cp "$rejected"/*.rpm "$work/repo-paired-refused/"
		if python3 /src/scripts/render-rpm-repodata.py render --repo "$work/repo-paired-refused" --shared-repo --policy-pair-only >/dev/null 2>&1; then
			fail "paired control: render-rpm-repodata.py --policy-pair-only accepted the packages of ${rejected##*/}"
		fi
	done
	printf 'test-server-dnf-upgrade: PASS (negative control: a base, or one policy alone, is not the paired shape)\n'
	printf 'test-server-dnf-upgrade: ALL SELF-TEST CHECKS PASSED\n'
}

inside_live() {
	WORK_DIR=$(mktemp -d /tmp/srv-dnf-live.XXXXXX)
	trap 'rm -rf -- "${WORK_DIR:-}"' EXIT
	local work="$WORK_DIR"
	dnf -y -q install rpm-build >/dev/null
	load_baseline_policy_evr
	local set100="$work/set100"
	build_100_installed_set "$set100" "$work/rpmbuild-100"
	verify_upgrade_matrix "$baseurl" /keys/olivares-packages.asc "$version" 1 "$work" "$shape" "$set100"
	printf 'test-server-dnf-upgrade: LIVE STAGED REPO GATE PASSED (%s)\n' "$shape"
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
		--shape "$shape" --baseurl "$baseurl" --version "$version"
	if [[ -n "$evidence_file" && -n "$staging_id" ]]; then
		printf '%s\n' "$staging_id" >"$evidence_file"
	fi
	;;
esac
