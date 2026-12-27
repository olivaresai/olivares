#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Live DIST-24-05 leg. Linux families run inside their named container; macOS
# runs on the hosted runner. PRs qualify this head's archive; publication and
# dispatch qualify the signed release bytes end to end (service, doctor, session).
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
lib="$root/scripts/installer-matrix-lib.sh"
family=""
image=""
candidate=""
candidate_archive=""
release_version="$(sh "$root/scripts/build-ldflags.sh" --version)"
inside=0
# The release train qualifies a DRAFT before its publication: its signed assets, fetched by the train, are served to
# the production installer from a local directory (install.sh's OLIVARES_GITHUB_URL), which verifies them exactly as
# it verifies a published release. Both stay empty everywhere else, and empty means the published path, unchanged.
release_assets=""
release_repository=""
release_identity=""
# A private repository's draft (the preprod rehearsal) is signed with the preprod test key, never keyless (a keyless
# signature is written to the public transparency log), and install.sh checks only the production keyless identity.
# Such a leg installs the draft through the routes that do not run that check (D2): the binary route (checksums.txt,
# which the train verified against the test key, then the archive) and, in the Linux container, the family's native
# package. Empty everywhere else.
release_key_signed=0

usage() {
	printf '%s\n' 'usage: installer-matrix-ci.sh --family NAME [--candidate ABSOLUTE_PATH] [--image IMAGE] [--release-version MAJOR.MINOR.PATCH] [--candidate-archive ABSOLUTE_PATH] [--release-assets ABSOLUTE_DIR [--release-repository OWNER/NAME [--release-key-signed]]]'
}

while [[ "$#" -gt 0 ]]; do
	case "$1" in
		--family) family="${2:-}"; shift 2 ;;
		--image) image="${2:-}"; shift 2 ;;
		--candidate) candidate="${2:-}"; shift 2 ;;
		--candidate-archive) candidate_archive="${2:-}"; shift 2 ;;
		--release-version) release_version="${2:-}"; shift 2 ;;
		--release-assets) release_assets="${2:-}"; shift 2 ;;
		--release-repository) release_repository="${2:-}"; shift 2 ;;
		--release-key-signed) release_key_signed=1; shift ;;
		--inside) inside=1; shift ;;
		-h|--help) usage; exit 0 ;;
		*) printf 'installer-matrix: unknown argument: %s\n' "$1" >&2; usage >&2; exit 2 ;;
	esac
done

[[ -n "$family" ]] || { usage >&2; exit 2; }
[[ "$release_version" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || {
	printf 'installer-matrix: invalid release version: %s\n' "$release_version" >&2
	exit 2
}

case "$family" in
	debian|ubuntu|fedora|opensuse-leap|alpine|macos) ;;
	*) bash "$lib" platform "$family"; exit $? ;;
esac

if [[ -n "$candidate_archive" ]]; then
	[[ "$candidate_archive" == /* && -f "$candidate_archive" ]] || {
		printf 'installer-matrix: PR archive must be an existing absolute path\n' >&2
		exit 1
	}
fi

if [[ -n "$release_assets" ]]; then
	[[ "$release_assets" == /* && -f "$release_assets/checksums.txt" && -z "$candidate_archive" ]] || {
		printf 'installer-matrix: --release-assets must be an absolute directory holding the draft'"'"'s checksums.txt, without --candidate-archive\n' >&2
		exit 2
	}
fi
if [[ -n "$release_repository" ]]; then
	# Another repository's draft (the private rehearsal of the release train) carries that repository's workflow
	# identity; the production identity, install.sh's default, is never overridden for olivaresai/olivares.
	[[ -n "$release_assets" && "$release_repository" =~ ^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$ && "$release_repository" != olivaresai/olivares ]] || {
		printf 'installer-matrix: --release-repository names another repository than olivaresai/olivares, with --release-assets\n' >&2
		exit 2
	}
	release_identity="^https://github\\.com/${release_repository//./\\.}/\\.github/workflows/release\\.yml@refs/tags/${release_version//./\\.}\$"
fi
if [[ "$release_key_signed" -eq 1 && "$inside" -eq 0 ]]; then
	# Only another repository's draft is key-signed: olivaresai/olivares is always signed keyless and always goes
	# through install.sh's identity check.
	[[ -n "$release_repository" ]] || {
		printf 'installer-matrix: --release-key-signed qualifies another repository'"'"'s draft: it needs --release-assets and --release-repository\n' >&2
		exit 2
	}
	release_identity=""
fi

if [[ "$inside" -eq 0 ]]; then
	if [[ -n "$candidate_archive" || "$release_key_signed" -eq 1 ]]; then
		[[ "$candidate" == /* && -x "$candidate" ]] || {
			printf 'installer-matrix: --candidate must be an absolute executable path when --candidate-archive or --release-key-signed is set\n' >&2
			exit 2
		}
	elif [[ -n "$candidate" ]]; then
		[[ "$candidate" == /* && -x "$candidate" ]] || {
			printf 'installer-matrix: --candidate must be an absolute executable path\n' >&2
			exit 2
		}
	fi
fi

if [[ "$inside" -eq 0 && "$family" != macos ]]; then
	[[ -n "$image" ]] || { printf 'installer-matrix: --image is required for Linux\n' >&2; exit 2; }
	command -v docker >/dev/null 2>&1 || {
		printf 'installer-matrix: COULD NOT LOOK — docker is unavailable\n' >&2
		exit 2
	}
	# The workflow isolates the reviewed cosign OUT of PATH (assert-cosign-binary.sh --isolate)
	# and hands its location in OLIVARES_COSIGN_BIN, so a PATH lookup alone fails on every
	# hosted leg (public PR #31, 2026-09-17: six legs "cosign is unavailable"). The isolated
	# binary is preferred; PATH is the fallback for a local run.
	if [ -n "${OLIVARES_COSIGN_BIN:-}" ]; then
		[ -x "$OLIVARES_COSIGN_BIN" ] || {
			printf 'installer-matrix: COULD NOT LOOK — OLIVARES_COSIGN_BIN=%s is not an executable file\n' "$OLIVARES_COSIGN_BIN" >&2
			exit 2
		}
	else
		command -v cosign >/dev/null 2>&1 || {
			printf 'installer-matrix: COULD NOT LOOK — cosign is unavailable (neither OLIVARES_COSIGN_BIN nor PATH)\n' >&2
			exit 2
		}
	fi
	# The family's container is the host the package installs on, and the installed engine starts a confined
	# session in it (scripts/session-journey-smoke.sh). Docker's default seccomp profile refuses the user, network
	# and PID namespaces that session's boundary needs, and covers the /proc a private view mounts: the container
	# gets the session profiles and the uncovered /proc that README.md's and Compose's engine container get.
	# systempaths=unconfined also lifts Docker's read-only /proc/sys, and the container runs as root: only the session
	# AppArmor profile, which refuses every write to /proc/sys but kernel/shm*, keeps the host's kernel settings
	# (kernel.core_pattern among them) out of the container's reach. So the container always runs under that profile,
	# a host without AppArmor or without olivares-sessions loaded cannot run this leg, and the container's first step
	# proves the write is refused.
	apparmor_dir="${OLIVARES_APPARMOR_DIR:-/sys/kernel/security/apparmor}"
	[[ -d "$apparmor_dir" ]] || {
		printf 'installer-matrix: COULD NOT LOOK — this host has no AppArmor, and only the session AppArmor profile keeps /proc/sys read-only in a container with systempaths=unconfined\n' >&2
		exit 2
	}
	if profiles_content="$(cat "$apparmor_dir/profiles" 2>/dev/null)" && ! grep -Eq '^olivares-sessions[[:space:]]+\(' <<<"$profiles_content"; then
		printf 'installer-matrix: COULD NOT LOOK — AppArmor profile olivares-sessions is not loaded on this host (load deploy/apparmor/olivares-sessions.conf with apparmor_parser --replace)\n' >&2
		exit 2
	fi
	host_scratch="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/olivares-installer-${family}.XXXXXX")"
	# The scratch is /matrix inside the container, where the engine and its confined session
	# run as root. mktemp makes it 0700 for the job user, and a root child without DAC override
	# cannot search a directory another user owns: the confinement helper refused to start the
	# session tool under /matrix ("cannot be traversed without DAC override"). Search only.
	chmod 0711 "$host_scratch"
	# The container writes into the bind-mounted scratch as root. On a hosted runner the job
	# user cannot remove those files, and a cleanup that fails inside the EXIT trap turned a
	# green leg red (public PR #32, 2026-09-17: "rm: cannot remove …/live/bin/olivares:
	# Permission denied", exit 1 after every assertion passed). The scratch is therefore
	# emptied from inside a container of the same image, and the cleanup never decides the
	# verdict: the assertions above it do.
	cleanup_scratch() {
		docker run --rm -v "$host_scratch:/scratch" "$image" sh -c 'rm -rf /scratch/live /scratch/candidate' >/dev/null 2>&1 || true
		rm -rf -- "$host_scratch" 2>/dev/null || true
	}
	trap cleanup_scratch EXIT
	container_candidate=""
	if [[ -n "$candidate" ]]; then
		mkdir -p "$host_scratch/candidate"
		install -m 0755 "$candidate" "$host_scratch/candidate/olivares"
		container_candidate=/matrix/candidate/olivares
	fi
	container_archive=""
	if [[ -n "$candidate_archive" ]]; then
		mkdir -p "$host_scratch/candidate"
		cp "$candidate_archive" "$host_scratch/candidate/archive.tar.gz"
		container_archive=/matrix/candidate/archive.tar.gz
	fi
	container_release_url=""
	container_key_signed=""
	if [[ "$release_key_signed" -eq 1 ]]; then container_key_signed=1; fi
	if [[ -n "$release_assets" ]]; then
		mkdir -p "$host_scratch/release/olivaresai/olivares/releases/download/$release_version"
		cp -- "$release_assets"/* "$host_scratch/release/olivaresai/olivares/releases/download/$release_version/"
		container_release_url=file:///matrix/release
	fi
	cosign_path="${OLIVARES_COSIGN_BIN:-$(command -v cosign)}"
	# python3 is on the list because the doctor predicate in installer-matrix-lib.sh reads the
	# doctor JSON with it, and the minimal images ship without it (the debian/fedora/opensuse/
	# alpine legs answered "required tool is unavailable: python3" after every install step
	# had passed, 2026-09-17).
	# This program is expanded by /bin/sh inside the container.
	# shellcheck disable=SC2016
	bootstrap='case "$MATRIX_FAMILY" in
debian|ubuntu) export DEBIAN_FRONTEND=noninteractive; apt-get update; apt-get install -y --no-install-recommends bash ca-certificates coreutils curl diffutils gzip procps python3 tar ;;
fedora) dnf install -y bash ca-certificates coreutils curl diffutils gzip procps-ng python3 tar ;;
opensuse-leap) zypper --non-interactive refresh; zypper --non-interactive install -y bash ca-certificates coreutils curl diffutils gzip procps python3 tar ;;
alpine) apk add --no-cache bash ca-certificates coreutils curl diffutils gzip procps python3 tar ;;
*) echo "installer-matrix: COULD NOT LOOK — bootstrap family $MATRIX_FAMILY" >&2; exit 2 ;;
esac
exec bash /repo/scripts/installer-matrix-ci.sh --inside --family "$MATRIX_FAMILY" --release-version "$MATRIX_RELEASE_VERSION" --candidate-archive "$MATRIX_CANDIDATE_ARCHIVE" ${MATRIX_CANDIDATE:+--candidate "$MATRIX_CANDIDATE"} ${MATRIX_RELEASE_KEY_SIGNED:+--release-key-signed}'
	apparmor=(--security-opt apparmor=olivares-sessions)
	docker_err="$host_scratch/docker.err"
	err_pipe="$host_scratch/docker.err.fifo"
	mkfifo "$err_pipe"
	tee "$docker_err" <"$err_pipe" >&2 &
	tee_pid=$!
	set +e
	docker run --rm \
		--security-opt seccomp="$root/deploy/seccomp/olivares-sessions.json" "${apparmor[@]}" \
		--security-opt systempaths=unconfined \
		--env MATRIX_FAMILY="$family" \
		--env MATRIX_RELEASE_VERSION="$release_version" \
		--env MATRIX_CANDIDATE="$container_candidate" \
		--env MATRIX_CANDIDATE_ARCHIVE="$container_archive" \
		--env MATRIX_RELEASE_KEY_SIGNED="$container_key_signed" \
		--env OLIVARES_GITHUB_URL="$container_release_url" \
		--env OLIVARES_CERT_IDENTITY="$release_identity" \
		--volume "$root:/repo:ro" \
		--volume "$host_scratch:/matrix" \
		--volume "$cosign_path:/usr/local/bin/cosign:ro" \
		"$image" /bin/sh -eu -c "$bootstrap" 2>"$err_pipe"
	rc=$?
	set -e
	wait "$tee_pid" || true
	rm -f "$err_pipe"
	if [[ "$rc" -ne 0 && -f "$docker_err" ]] && grep -Fq 'unable to apply apparmor profile' "$docker_err"; then
		printf 'installer-matrix: COULD NOT LOOK — Docker could not apply AppArmor profile olivares-sessions (load deploy/apparmor/olivares-sessions.conf on the host)\n' >&2
		exit 2
	fi
	exit "$rc"
fi

if [[ "$inside" -eq 1 ]]; then
	# The container's root must not reach the host's kernel settings. The probe writes core_pattern's own value
	# back, so it changes nothing where the write is allowed, and the leg stops there.
	core_pattern="$(cat /proc/sys/kernel/core_pattern)"
	if (printf '%s\n' "$core_pattern" >/proc/sys/kernel/core_pattern) 2>/dev/null; then
		printf 'installer-matrix: FAIL — the family container can write the host'"'"'s /proc/sys/kernel/core_pattern\n' >&2
		exit 1
	fi
	printf 'installer-matrix: /proc/sys/kernel/core_pattern is refused to the container\n'
	root=/repo
	lib="$root/scripts/installer-matrix-lib.sh"
	work=/matrix/live
	os_name=linux
	arch_name=amd64
	init_name=systemd
	draft_dir="/matrix/release/olivaresai/olivares/releases/download/$release_version"
	[[ -r /etc/os-release ]] || {
		printf 'installer-matrix: COULD NOT LOOK — container has no /etc/os-release\n' >&2
		exit 2
	}
	bash "$lib" platform "$family" /etc/os-release
else
	[[ "$family" == macos ]] || { printf 'installer-matrix: internal dispatch error\n' >&2; exit 2; }
	bash "$lib" platform macos
	work="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/olivares-installer-macos.XXXXXX")"
	os_name=darwin
	arch_name=arm64
	init_name=launchd
	draft_dir="$release_assets"
fi

mkdir -p "$work/bin" "$work/fakebin" "$work/home/.local/bin" "$work/tmp"
chmod 0700 "$work/home" "$work/tmp"
if [[ -n "$release_assets" && "$inside" -eq 0 ]]; then
	# macOS: the draft's assets are served from a directory of this runner, as the Linux legs serve them in /matrix.
	mkdir -p "$work/release/olivaresai/olivares/releases/download/$release_version"
	cp -- "$release_assets"/* "$work/release/olivaresai/olivares/releases/download/$release_version/"
	export OLIVARES_GITHUB_URL="file://$work/release"
	export OLIVARES_CERT_IDENTITY="$release_identity"
fi
export HOME="$work/home"
export XDG_CONFIG_HOME="$HOME/.config"
export XDG_DATA_HOME="$HOME/.local/share"
export TMPDIR="$work/tmp"
# The fake init adapters start the engine from MATRIX_BINARY; it must be the binary the
# service adapter installed and validated, $HOME/.local/bin/olivares (the leg log said
# "nohup: failed to run command '…/bin/olivares': No such file or directory" while the
# --start phase waited 60 s for /livez and /readyz, 2026-09-17).
export MATRIX_BINARY="$HOME/.local/bin/olivares"
export MATRIX_DATA="$XDG_DATA_HOME/olivares"
export MATRIX_CONFIG="$XDG_CONFIG_HOME/olivares/olivares.env"
if [[ "$init_name" == launchd ]]; then
	# The user-mode launchd tuple is the ONLY one the service adapter accepts on macOS
	# (install-service.sh, release-index install_layout): the XDG pair above is the systemd
	# tuple, and the macos leg refused it as "user config/unit tuple is outside the
	# release-index install_layout" (2026-09-17, read from the printed leg log).
	export MATRIX_DATA="$HOME/Library/Application Support/Olivares"
	export MATRIX_CONFIG="$HOME/Library/Preferences/dev.olivares.olivares.env"
fi
export MATRIX_PID_FILE="$work/engine.pid"
export MATRIX_ENGINE_LOG="$work/engine.log"
export MATRIX_INIT_TRACE="$work/init.trace"
sudo_sentinel="$work/sudo-invoked"
export SUDO_SENTINEL="$sudo_sentinel"
secret_value='matrix-config-value-never-emit-dist-24-05'
all_log="$work/installer-doctor.log"
: >"$all_log"

cat >"$work/fakebin/sudo" <<'FAKESUDO'
#!/bin/sh
: >"$SUDO_SENTINEL"
exit 97
FAKESUDO

if [[ "$init_name" == systemd ]]; then
	cat >"$work/fakebin/systemctl" <<'FAKESYSTEMCTL'
#!/bin/sh
set -eu
# install-service.sh asks the version to choose the unit's hardening: a question, not a start, so it is not recorded.
case "$*" in --version) echo 'systemd 257'; exit 0 ;; esac
printf '%s\n' "$*" >>"$MATRIX_INIT_TRACE"
case " $* " in
  *" is-active "*)
    [ -s "$MATRIX_PID_FILE" ] && kill -0 "$(cat "$MATRIX_PID_FILE")" 2>/dev/null
    ;;
  *" enable --now olivares "*)
    if [ -s "$MATRIX_PID_FILE" ] && kill -0 "$(cat "$MATRIX_PID_FILE")" 2>/dev/null; then exit 0; fi
    env -u OLIVARES_ASSET_ROOT -u OLIVARES_OS \
      nohup "$MATRIX_BINARY" serve --data-dir="$MATRIX_DATA" \
      --listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 \
      --checkpoint-interval=1h </dev/null >"$MATRIX_ENGINE_LOG" 2>&1 &
    printf '%s\n' "$!" >"$MATRIX_PID_FILE"
    ;;
  *" daemon-reload "*) exit 0 ;;
  *) exit 1 ;;
esac
FAKESYSTEMCTL
else
	cat >"$work/fakebin/launchctl" <<'FAKELAUNCHCTL'
#!/bin/sh
set -eu
printf '%s\n' "$*" >>"$MATRIX_INIT_TRACE"
case " $* " in
  *" print "*)
    [ -s "$MATRIX_PID_FILE" ] && kill -0 "$(cat "$MATRIX_PID_FILE")" 2>/dev/null
    ;;
  *" bootstrap "*)
    if [ -s "$MATRIX_PID_FILE" ] && kill -0 "$(cat "$MATRIX_PID_FILE")" 2>/dev/null; then exit 0; fi
    env -u OLIVARES_ASSET_ROOT -u OLIVARES_OS \
      nohup "$MATRIX_DATA/launchd-run.sh" </dev/null >"$MATRIX_ENGINE_LOG" 2>&1 &
    printf '%s\n' "$!" >"$MATRIX_PID_FILE"
    ;;
  *) exit 1 ;;
esac
FAKELAUNCHCTL
fi
chmod 0755 "$work/fakebin/"*
export PATH="$work/fakebin:/usr/local/bin:/usr/bin:/bin:$PATH"

cleanup_live() {
	# A red must say what it read. Every installer/service/doctor invocation below sends its
	# output to $all_log, so a failing one under `set -e` exits with nothing on the job log
	# (public PR #32 macos leg, 2026-09-17: two OK lines, then "exit code 1" and no cause).
	# On a non-zero exit the tail of both logs is printed before the scratch is removed.
	local rc=$?
	if [[ "$rc" -ne 0 ]]; then
		printf 'installer-matrix: exit %s — last 60 lines of %s:\n' "$rc" "$all_log" >&2
		tail -n 60 "$all_log" >&2 2>/dev/null || true
		if [[ -s "$MATRIX_ENGINE_LOG" ]]; then printf 'installer-matrix: last 30 lines of the engine log:\n' >&2; tail -n 30 "$MATRIX_ENGINE_LOG" >&2 2>/dev/null || true; fi
	fi
	if [[ -s "$MATRIX_PID_FILE" ]]; then
		pid="$(cat "$MATRIX_PID_FILE")"
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	fi
	if [[ "$inside" -eq 0 ]]; then rm -rf -- "$work"; fi
}
trap cleanup_live EXIT

# A missing network is not a false green: execute the promised dry-run, then return
# the explicit third answer because no real release bytes were measured.
# A release version is its bare tag.
release_tag() {
	printf '%s' "${1:?}"
}

installed="$HOME/.local/bin/olivares"
service_root="$root"
payload_label="public $release_version (published release)"
if [[ -n "${OLIVARES_GITHUB_URL:-}" ]]; then payload_label="draft $release_version (signed assets before publication)"; fi
if [[ "$release_key_signed" -eq 1 ]]; then
	# D2: the binary route, as INSTALL.md gives it (the archive checksums.txt lists, its olivares into the bindir).
	# install.sh would refuse a key-signed checksums.txt, whose signature the train verified against the test key.
	payload_label="draft $release_version (preprod test-key-signed assets: binary route, then the native package)"
	bash "$root/scripts/installer-matrix-draft-candidate.sh" "$draft_dir" "$release_version" "$os_name" "$arch_name" "$HOME/.local/bin" >>"$all_log" 2>&1
else
	bash "$lib" payload "$candidate" "$candidate_archive" "$work" "$(release_tag "$release_version")" "$os_name" >>"$all_log" 2>&1
fi
if [[ -n "$candidate_archive" ]]; then
	service_root="$work/archive"
	payload_label="PR archive $release_version (unsigned development payload)"
fi
# The user-mode service adapter accepts exactly one binary route, $HOME/.local/bin/olivares
# (install-service.sh, the release-index install_layout). The matrix used to install into
# $work/bin and every leg died at "user binary path is outside the release-index
# install_layout" — read for the first time on 2026-09-17 once the leg log was printed.
bash "$lib" binary "$installed" "$(id -u)"
"$installed" version >"$work/release-version.log" 2>&1
bash "$lib" version "$work/release-version.log" "$release_version" >>"$all_log" 2>&1 || {
	printf 'installer-matrix: installed binary did not report exact version %s\n' "$release_version" >&2
	cat "$work/release-version.log" >&2 || true
	exit 1
}
cat "$work/release-version.log" >>"$all_log"
[[ ! -e "$MATRIX_DATA" && ! -e "$MATRIX_CONFIG" ]] || {
	printf 'installer-matrix: binary-only release install created service state\n' >&2
	exit 1
}
[[ ! -e "$MATRIX_INIT_TRACE" ]] || {
	printf 'installer-matrix: binary-only release install touched the init manager\n' >&2
	exit 1
}

# Published runs keep the downloaded, cosign-verified binary through service, doctor,
# and session checks (never replacing it with a checkout build). Draft runs that also
# pass their extracted binary verify the installed bytes match it.
if [[ -z "$candidate_archive" && -n "$candidate" ]]; then
	cmp -s "$candidate" "$installed" || {
		printf 'installer-matrix: FAIL — installed binary differs from candidate %s\n' "$candidate" >&2
		exit 1
	}
fi
bash "$lib" binary "$installed" "$(id -u)"

service_args=(--user --init "$init_name" --binary "$installed" --data-dir "$MATRIX_DATA" --config "$MATRIX_CONFIG")
env OLIVARES_OS="$os_name" OLIVARES_ASSET_ROOT="$service_root" \
	/bin/sh "$service_root/scripts/install-service.sh" "${service_args[@]}" >>"$all_log" 2>&1
[[ -f "$MATRIX_DATA/install-manifest.json" && -f "$MATRIX_CONFIG" ]] || {
	printf 'installer-matrix: opt-in service did not create its manifest/config\n' >&2
	exit 1
}
[[ ! -e "$MATRIX_INIT_TRACE" ]] || {
	printf 'installer-matrix: service started without the explicit --start phase\n' >&2
	exit 1
}
printf '# DIST-24-05 secret value must never be rendered by installer, doctor or engine\nOLIVARES_INGEST_TOKEN=%s\n' \
	"$secret_value" >"$MATRIX_CONFIG"
chmod 0600 "$MATRIX_CONFIG"

env OLIVARES_OS="$os_name" OLIVARES_ASSET_ROOT="$service_root" \
	/bin/sh "$service_root/scripts/install-service.sh" "${service_args[@]}" --start >>"$all_log" 2>&1
grep -Eq 'enable --now olivares|bootstrap gui/[0-9]+' "$MATRIX_INIT_TRACE" || {
	printf 'installer-matrix: explicit --start did not reach the selected init adapter\n' >&2
	exit 1
}

doctor_json="$work/doctor.json"
env -u OLIVARES_ASSET_ROOT -u OLIVARES_OS \
	"$installed" doctor --mode user --init "$init_name" --binary "$installed" \
	--data-dir "$MATRIX_DATA" --config "$MATRIX_CONFIG" \
	--server https://127.0.0.1:8443 --ca-cert "$MATRIX_DATA/tls.crt" \
	--timeout 15s -o json >"$doctor_json" 2>>"$all_log" || {
	rc=$?
	printf 'installer-matrix: doctor exit %s:\n' "$rc" >&2
	cat "$doctor_json" >&2 || true
	exit "$rc"
}
cat "$doctor_json" >>"$all_log"
bash "$lib" doctor "$doctor_json" - - -
bash "$lib" redacted "$all_log" "$secret_value"
bash "$lib" redacted "$MATRIX_ENGINE_LOG" "$secret_value"
bash "$lib" no-sudo "$sudo_sentinel"
bash "$lib" binary "$installed" "$(id -u)"
# The core journey on the installed candidate: a session in a folder to a reply, a stop and
# a resume, with a protocol stub as the agent CLI; on Linux the session process must also be
# denied the engine data directory (scripts/session-journey-smoke.sh says what it measured).
bash "$root/scripts/session-journey-smoke.sh" --binary "$installed" --label "$family" 2>&1 | tee -a "$all_log"
if [[ "$release_key_signed" -eq 1 && "$inside" -eq 1 ]]; then
	# D2: the family's native package, installed as root by its package manager, outside the fake init and sudo above.
	env PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin HOME=/root \
		bash "$lib" package-route "$family" "$draft_dir" "$candidate" "$release_version" >>"$all_log" 2>&1
	grep -F 'installer-matrix: native package route OK' "$all_log"
fi
printf 'installer-matrix: LIVE OK — %s, %s service/doctor + session journey\n' "$family" "$payload_label"
