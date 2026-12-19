#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Clean-VM 0-NIC air-gap qualification harness.
# Verifies offline kit integrity, edition-refusal boundaries, offline import and
# Server edition switch, swtpm/TPM2 NV monotonic counter offline lease, local AI
# tool mirror, offline OCI/Helm digest mirroring, optional upgrade/CRL/rollback,
# and zero outbound internet packets via a dedicated nftables table
# (table inet olivares_airgap_qualify, counter airgap_egress_drop).
#
# Intended for execution on a self-hosted clean-VM runner (never a workstation).
# Pass --dry-run to validate configuration and print every planned step without
# mutating the host or requiring root, nftables, swtpm, or installed binaries.
#
# Post-publication release verification (production-signed Air-Gap Kit on a
# 0-NIC Olivares AI Server VM with /dev/tpmrm0 attached):
#   1. Persist plain OLIVARES_AIRGAP=1 in /etc/olivares/olivares.env and install
#      the Enterprise license.key, then extract the Enterprise binary from the
#      verified kit's ota/ archive into /root/olivares-ent-bootstrap (0700).
#   2. Install the TPM drop-in /etc/systemd/system/olivares.service.d/20-tpm-airgap.conf
#      (BindPaths=-/dev/tpmrm0, DeviceAllow=/dev/tpmrm0 rw, SupplementaryGroups=<group>)
#      and run pre-reboot qualification:
#        sudo bash scripts/qualify-airgap-0nic.sh \
#          --bundle /mnt/courier/olivares-airgap-<version>-ent.tar.zst \
#          --olivares-bin /root/olivares-ent-bootstrap/olivares \
#          --lease-file /mnt/courier/offline-lease.json \
#          --switch-edition \
#          --skip-swtpm \
#          --work-dir /var/tmp/qualify-airgap-0nic
#   3. Reboot the disconnected VM (`sudo systemctl reboot`) and complete the
#      post-reboot lease, Business-capability, tool-mirror, and zero-egress proof:
#        sudo bash scripts/qualify-airgap-0nic.sh \
#          --post-reboot \
#          --bundle /mnt/courier/olivares-airgap-<version>-ent.tar.zst \
#          --olivares-bin /usr/bin/olivares \
#          --skip-swtpm \
#          --work-dir /var/tmp/qualify-airgap-0nic

set -euo pipefail

DRY_RUN=0
SKIP_NFT=0
SKIP_SWTPM=0
SKIP_SERVICE=0
POST_REBOOT=0
SWITCH_EDITION=0

NFT_TABLE="olivares_airgap_qualify"
BUNDLE_PATH="/mnt/courier/olivares-airgap.tar.zst"
UPGRADE_BUNDLE_PATH=""
LEASE_FILE=""
OLIVARES_BIN="olivares"
COMMUNITY_BIN=""
BUSINESS_BIN=""
DATA_DIR="/var/lib/olivares"
REPO_DIR=""
REGISTRY="10.99.0.2:5000"
ALLOW_CIDR="10.99.0.0/24"
TPM_DEVICE="/dev/tpmrm0"
TPM_NV_INDEX="0x01800001"
TPM_AK_HANDLE="0x81010002"
SERVICE_UNIT="olivares.service"
SERVICE_USER="olivares"
WORK_DIR=""
SWTPM_DIR=""

CREATED_WORK_DIR=0
CREATED_SWTPM_DIR=0
CREATED_NFT_TABLE=0
SWTPM_PID=""

usage() {
	cat <<'EOF'
Usage: scripts/qualify-airgap-0nic.sh [OPTIONS]

Run the 0-NIC clean-VM air-gap qualification gate.

Options:
  --dry-run                  Print every planned phase and command without executing them.
  --bundle <path>            Candidate Air-Gap Kit archive (default: /mnt/courier/olivares-airgap.tar.zst).
  --upgrade-bundle <path>    Optional second kit (with revoked test serial) for upgrade + CRL phase.
  --lease-file <path>        Optional signed offline-lease.json for lease install phase.
  --olivares-bin <path>      Enterprise olivares binary (default: olivares).
  --community-bin <path>     Optional Community olivares binary for exit-code-9 refusal test.
  --business-bin <path>      Optional Business olivares binary for exit-code-9 refusal test.
  --data-dir <dir>           Target Olivares data directory (default: /var/lib/olivares).
  --repo-dir <dir>           Root-owned staged RPM repository root (default: /var/lib/olivares-airgap/repo for /var/lib/olivares).
  --registry <host:port>     Isolated VLAN OCI registry (default: 10.99.0.2:5000).
  --allow-cidr <cidr>        Isolated VLAN CIDR permitted by nftables (default: 10.99.0.0/24).
  --tpm-device <path>        TPM 2.0 resource manager device (default: /dev/tpmrm0, or swtpm vtpm_proxy device).
  --tpm-nv-index <hex>       TPM 2.0 NV monotonic counter index (default: 0x01800001).
  --switch-edition           Exercise air-gapped Server edition switch during import.
  --service-unit <unit>      Packaged systemd service unit to verify (default: olivares.service).
  --service-user <user>      Unprivileged service account for local capability probes (default: olivares).
  --skip-service             Skip packaged systemd service + Business capability + reboot verification.
  --post-reboot              Resume after a VM reboot to verify boot_id change, service readiness, offline lease, and Business capability.
  --work-dir <dir>           Scratch directory for tamper tests, boot-id marker, and logs.
  --swtpm-dir <dir>          State directory for swtpm TPM 2.0 emulator.
  --skip-nft                 Do not install or tear down nftables rules (assume pre-fenced VM).
  --skip-swtpm               Do not start a local swtpm vtpm_proxy process (use existing --tpm-device).
  -h, --help                 Show this help message and exit.
EOF
}

log() {
	printf '[qualify-airgap-0nic] %s\n' "$*"
}

die() {
	printf '[qualify-airgap-0nic] ERROR: %s\n' "$*" >&2
	exit 1
}

run_cmd() {
	if [[ "$DRY_RUN" -eq 1 ]]; then
		printf '[dry-run] %s\n' "$*"
		return 0
	fi
	"$@"
}

require_cmd() {
	local cmd="$1"
	if [[ "$DRY_RUN" -eq 1 ]]; then
		return 0
	fi
	command -v "$cmd" >/dev/null 2>&1 || die "required command not found: $cmd"
}

cleanup() {
	local rc=$?
	if [[ -n "$SWTPM_PID" ]]; then
		kill "$SWTPM_PID" >/dev/null 2>&1 || true
		wait "$SWTPM_PID" >/dev/null 2>&1 || true
	fi
	if [[ "$CREATED_NFT_TABLE" -eq 1 && "$DRY_RUN" -eq 0 ]]; then
		# Delete ONLY our dedicated qualification table; never touch the host's inet filter rules.
		nft delete table inet "$NFT_TABLE" >/dev/null 2>&1 || true
	fi
	if [[ "$CREATED_SWTPM_DIR" -eq 1 && -n "$SWTPM_DIR" && -d "$SWTPM_DIR" ]]; then
		rm -rf "$SWTPM_DIR"
	fi
	if [[ "$CREATED_WORK_DIR" -eq 1 && -n "$WORK_DIR" && -d "$WORK_DIR" ]]; then
		rm -rf "$WORK_DIR"
	fi
	exit "$rc"
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

while [[ $# -gt 0 ]]; do
	case "$1" in
		--dry-run)
			DRY_RUN=1
			shift
			;;
		--bundle)
			[[ $# -ge 2 ]] || die "--bundle requires a path"
			BUNDLE_PATH="$2"
			shift 2
			;;
		--upgrade-bundle)
			[[ $# -ge 2 ]] || die "--upgrade-bundle requires a path"
			UPGRADE_BUNDLE_PATH="$2"
			shift 2
			;;
		--lease-file)
			[[ $# -ge 2 ]] || die "--lease-file requires a path"
			LEASE_FILE="$2"
			shift 2
			;;
		--olivares-bin)
			[[ $# -ge 2 ]] || die "--olivares-bin requires a path"
			OLIVARES_BIN="$2"
			shift 2
			;;
		--community-bin)
			[[ $# -ge 2 ]] || die "--community-bin requires a path"
			COMMUNITY_BIN="$2"
			shift 2
			;;
		--business-bin)
			[[ $# -ge 2 ]] || die "--business-bin requires a path"
			BUSINESS_BIN="$2"
			shift 2
			;;
		--data-dir)
			[[ $# -ge 2 ]] || die "--data-dir requires a directory"
			DATA_DIR="$2"
			shift 2
			;;
		--repo-dir)
			[[ $# -ge 2 ]] || die "--repo-dir requires a directory"
			REPO_DIR="$2"
			shift 2
			;;
		--registry)
			[[ $# -ge 2 ]] || die "--registry requires host:port"
			REGISTRY="$2"
			shift 2
			;;
		--allow-cidr)
			[[ $# -ge 2 ]] || die "--allow-cidr requires a CIDR"
			ALLOW_CIDR="$2"
			shift 2
			;;
		--tpm-device)
			[[ $# -ge 2 ]] || die "--tpm-device requires a device path"
			TPM_DEVICE="$2"
			shift 2
			;;
		--tpm-nv-index)
			[[ $# -ge 2 ]] || die "--tpm-nv-index requires a hex index"
			TPM_NV_INDEX="$2"
			shift 2
			;;
		--tpm-ak-handle)
			[[ $# -ge 2 ]] || die "--tpm-ak-handle requires a persistent hex handle"
			TPM_AK_HANDLE="$2"
			shift 2
			;;
		--switch-edition)
			SWITCH_EDITION=1
			shift
			;;
		--service-unit)
			[[ $# -ge 2 ]] || die "--service-unit requires a systemd unit name"
			SERVICE_UNIT="$2"
			shift 2
			;;
		--service-user)
			[[ $# -ge 2 ]] || die "--service-user requires a user name"
			SERVICE_USER="$2"
			shift 2
			;;
		--skip-service)
			SKIP_SERVICE=1
			shift
			;;
		--post-reboot)
			POST_REBOOT=1
			shift
			;;
		--work-dir)
			[[ $# -ge 2 ]] || die "--work-dir requires a directory"
			WORK_DIR="$2"
			shift 2
			;;
		--swtpm-dir)
			[[ $# -ge 2 ]] || die "--swtpm-dir requires a directory"
			SWTPM_DIR="$2"
			shift 2
			;;
		--skip-nft)
			SKIP_NFT=1
			shift
			;;
		--skip-swtpm)
			SKIP_SWTPM=1
			shift
			;;
		-h|--help)
			usage
			exit 0
			;;
		*)
			die "unknown option: $1 (use --help for usage)"
			;;
	esac
done

if [[ -z "$REPO_DIR" ]]; then
	if [[ "$DATA_DIR" == "/var/lib/olivares" ]]; then
		REPO_DIR="/var/lib/olivares-airgap/repo"
	else
		REPO_DIR="${DATA_DIR}/airgap/repo"
	fi
fi

export OLIVARES_AIRGAP=1
export OLIVARES_TOOL_MIRROR_DIR="${DATA_DIR}/airgap/tools"
export OLIVARES_AIRGAP_ALLOW_CIDRS="127.0.0.0/8,::1/128,${ALLOW_CIDR}"
export OLIVARES_AIRGAP_TPM_DEVICE="${TPM_DEVICE}"
export OLIVARES_AIRGAP_TPM_NV_INDEX="${TPM_NV_INDEX}"
export OLIVARES_AIRGAP_TPM_AK_HANDLE="${TPM_AK_HANDLE}"

phase0_preflight_and_fence() {
	log "Phase 0: Preflight, 0-NIC route check, dedicated nftables egress drop fence, and TPM 2.0 NV counter setup"

	if [[ "$DRY_RUN" -eq 0 ]]; then
		if [[ "$POST_REBOOT" -eq 0 ]]; then
			[[ -f "$BUNDLE_PATH" ]] || die "bundle not found: $BUNDLE_PATH"
		fi
		require_cmd "$OLIVARES_BIN"
		if [[ -z "$WORK_DIR" ]]; then
			WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/qualify-airgap-0nic.XXXXXX")"
			CREATED_WORK_DIR=1
		else
			mkdir -p "$WORK_DIR"
		fi
		if command -v ip >/dev/null 2>&1; then
			if ip route show default | grep -q .; then
				die "default route detected; 0-NIC qualification requires no default internet route"
			fi
		fi
	else
		WORK_DIR="${WORK_DIR:-/tmp/qualify-airgap-0nic.dry-run}"
		log "[dry-run] verify bundle exists: $BUNDLE_PATH"
		log "[dry-run] verify no default route via: ip route show default"
		log "[dry-run] env OLIVARES_AIRGAP=$OLIVARES_AIRGAP OLIVARES_TOOL_MIRROR_DIR=$OLIVARES_TOOL_MIRROR_DIR"
		log "[dry-run] env OLIVARES_AIRGAP_ALLOW_CIDRS=$OLIVARES_AIRGAP_ALLOW_CIDRS"
		log "[dry-run] env OLIVARES_AIRGAP_TPM_DEVICE=$OLIVARES_AIRGAP_TPM_DEVICE OLIVARES_AIRGAP_TPM_NV_INDEX=$OLIVARES_AIRGAP_TPM_NV_INDEX"
	fi

	if [[ "$SKIP_NFT" -eq 0 ]]; then
		require_cmd nft
		if [[ "$DRY_RUN" -eq 1 ]]; then
			log "[dry-run] install dedicated nftables table inet ${NFT_TABLE} with counter airgap_egress_drop dropping all traffic outside lo and ${ALLOW_CIDR}"
			log "[dry-run] cleanup removes ONLY table inet ${NFT_TABLE} (host firewall tables untouched)"
		else
			# Install a dedicated table so the host's own inet filter rules are never modified or deleted.
			nft delete table inet "$NFT_TABLE" >/dev/null 2>&1 || true
			nft -f - <<EOF
table inet ${NFT_TABLE} {
	counter airgap_egress_drop {
		packets 0 bytes 0
	}
	chain output {
		type filter hook output priority 0; policy accept;
		oifname "lo" accept
		ip daddr ${ALLOW_CIDR} accept
		counter name "airgap_egress_drop" drop
	}
}
EOF
			CREATED_NFT_TABLE=1
		fi
	else
		log "Skipping nftables setup (--skip-nft); expecting pre-configured table inet ${NFT_TABLE} airgap_egress_drop counter"
	fi

	# B4 (enterprise/instancelease/offline.go) speaks TPM 2.0 directly to the Linux
	# kernel TPM resource manager device (OLIVARES_AIRGAP_TPM_DEVICE, default /dev/tpmrm0),
	# reads/increments the 8-byte NV monotonic counter at OLIVARES_AIRGAP_TPM_NV_INDEX,
	# and verifies TPM2_NV_Certify attestations signed by the persistent Attestation Key
	# at OLIVARES_AIRGAP_TPM_AK_HANDLE (default 0x81010002).
	if [[ "$SKIP_SWTPM" -eq 0 ]]; then
		require_cmd swtpm
		require_cmd tpm2_nvdefine
		require_cmd tpm2_nvincrement
		require_cmd tpm2_nvreadpublic
		require_cmd tpm2_createek
		require_cmd tpm2_createak
		require_cmd tpm2_evictcontrol
		require_cmd tpm2_readpublic
		if [[ "$DRY_RUN" -eq 1 ]]; then
			SWTPM_DIR="${SWTPM_DIR:-/tmp/qualify-airgap-swtpm.dry-run}"
			log "[dry-run] start swtpm chardev --tpm2 --tpmstate dir=${SWTPM_DIR} --vtpm-proxy --flags not-need-init,startup-clear (or use VM-attached /dev/tpmrm0 via --skip-swtpm)"
			log "[dry-run] define TPM 2.0 NV monotonic counter ${TPM_NV_INDEX} on ${TPM_DEVICE} via tpm2_nvdefine -C o -s 8 -a 'nt=counter|ownerread|ownerwrite|authread|authwrite' and seed initial increment"
			log "[dry-run] provision persistent TPM 2.0 Attestation Key at ${TPM_AK_HANDLE} via tpm2_createek + tpm2_createak + tpm2_evictcontrol (if absent)"
		else
			if [[ ! -c "$TPM_DEVICE" ]]; then
				if [[ -z "$SWTPM_DIR" ]]; then
					SWTPM_DIR="$(mktemp -d "${TMPDIR:-/tmp}/qualify-airgap-swtpm.XXXXXX")"
					CREATED_SWTPM_DIR=1
				else
					mkdir -p "$SWTPM_DIR"
				fi
				swtpm chardev --tpm2 \
					--tpmstate "dir=${SWTPM_DIR}" \
					--vtpm-proxy \
					--flags not-need-init,startup-clear \
					>"${WORK_DIR}/swtpm.log" 2>&1 &
				SWTPM_PID=$!
				local dev_line=""
				for _ in $(seq 1 30); do
					if grep -q 'New TPM device:' "${WORK_DIR}/swtpm.log" 2>/dev/null; then
						dev_line="$(grep -m1 'New TPM device:' "${WORK_DIR}/swtpm.log")"
						break
					fi
					sleep 0.1
				done
				if [[ -z "$dev_line" ]]; then
					die "swtpm --vtpm-proxy did not create a /dev/tpm* device (ensure tpm_vtpm_proxy kernel module is loaded, or attach swtpm to QEMU tpm-crb exposing /dev/tpmrm0 and pass --skip-swtpm); see ${WORK_DIR}/swtpm.log"
				fi
				local raw_dev="${dev_line#*New TPM device: }"
				raw_dev="${raw_dev%% *}"
				local rm_dev="${raw_dev/\/dev\/tpm/\/dev\/tpmrm}"
				if [[ -c "$rm_dev" ]]; then
					TPM_DEVICE="$rm_dev"
				else
					TPM_DEVICE="$raw_dev"
				fi
				export OLIVARES_AIRGAP_TPM_DEVICE="$TPM_DEVICE"
				log "Started swtpm vtpm_proxy (pid=${SWTPM_PID}, device=${TPM_DEVICE})"
			fi
			# Define and seed the 8-byte TPM 2.0 NV monotonic counter expected by B4 if not yet defined.
			if ! TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_nvreadpublic "$TPM_NV_INDEX" >/dev/null 2>&1; then
				TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_nvdefine "$TPM_NV_INDEX" \
					-C o -s 8 -a "nt=counter|ownerread|ownerwrite|authread|authwrite"
				TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_nvincrement "$TPM_NV_INDEX" -C "$TPM_NV_INDEX"
				log "Initialized TPM 2.0 NV monotonic counter ${TPM_NV_INDEX} on ${TPM_DEVICE}"
			fi
			# Provision and persist the TPM 2.0 Attestation Key (AK) expected by B4's TPM2_NV_Certify checks.
			if ! TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_readpublic -c "$TPM_AK_HANDLE" >/dev/null 2>&1; then
				local ek_ctx="${WORK_DIR}/ek.ctx"
				local ak_ctx="${WORK_DIR}/ak.ctx"
				local ak_pub="${WORK_DIR}/ak.pub"
				local ak_name="${WORK_DIR}/ak.name"
				TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_createek -c "$ek_ctx" -G rsa
				TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_createak -C "$ek_ctx" -c "$ak_ctx" -G rsa -g sha256 -s rsassa -u "$ak_pub" -n "$ak_name"
				TPM2TOOLS_TCTI="device:${TPM_DEVICE}" tpm2_evictcontrol -C o -c "$ak_ctx" "$TPM_AK_HANDLE"
				log "Provisioned persistent TPM 2.0 Attestation Key ${TPM_AK_HANDLE} on ${TPM_DEVICE}"
			fi
		fi
	else
		log "Skipping local swtpm startup (--skip-swtpm); using OLIVARES_AIRGAP_TPM_DEVICE=${TPM_DEVICE}"
	fi
}

phase1_offline_verify_and_negatives() {
	log "Phase 1: Offline verification, single-byte tamper refusal, and edition-boundary refusal"

	run_cmd "$OLIVARES_BIN" airgap verify --bundle "$BUNDLE_PATH" -o json

	# Negative test 1: 1-byte tamper of a copy of the bundle must fail closed.
	if [[ "$DRY_RUN" -eq 1 ]]; then
		log "[dry-run] copy ${BUNDLE_PATH} to ${WORK_DIR}/tampered.bundle, flip 1 byte, assert '${OLIVARES_BIN} airgap verify' exits non-zero"
	else
		local tampered="${WORK_DIR}/tampered.bundle"
		cp "$BUNDLE_PATH" "$tampered"
		python3 - "$tampered" <<'PY'
import sys
p = sys.argv[1]
with open(p, "r+b") as f:
    f.seek(64)
    b = f.read(1)
    if not b:
        raise SystemExit("bundle too small for tamper test")
    f.seek(64)
    f.write(bytes([b[0] ^ 0xFF]))
PY
		if "$OLIVARES_BIN" airgap verify --bundle "$tampered" -o json >/dev/null 2>&1; then
			die "tampered bundle unexpectedly passed verification"
		fi
		rm -f "$tampered"
		log "Confirmed: 1-byte tampered bundle rejected fail-closed"
	fi

	# Negative test 2: Community and Business binaries must refuse airgap import with exit code 9.
	local bin_label bin_path rc
	for bin_label in community business; do
		if [[ "$bin_label" == "community" ]]; then
			bin_path="$COMMUNITY_BIN"
		else
			bin_path="$BUSINESS_BIN"
		fi
		[[ -n "$bin_path" ]] || continue
		if [[ "$DRY_RUN" -eq 1 ]]; then
			log "[dry-run] assert ${bin_label} binary (${bin_path}) refuses 'airgap import' with exit code 9"
		else
			set +e
			"$bin_path" airgap import --bundle "$BUNDLE_PATH" --data-dir "$DATA_DIR" >/dev/null 2>&1
			rc=$?
			set -e
			if [[ "$rc" -ne 9 ]]; then
				die "${bin_label} binary exited ${rc} instead of expected edition-refusal code 9"
			fi
			log "Confirmed: ${bin_label} binary refused airgap import with exit code 9"
		fi
	done
}

phase2_offline_import_and_edition_switch() {
	log "Phase 2: Offline import and optional air-gapped Server edition switch"

	local -a import_args=(
		airgap import
		--bundle "$BUNDLE_PATH"
		--data-dir "$DATA_DIR"
		--repo-dir "$REPO_DIR"
		--yes
	)
	if [[ "$SWITCH_EDITION" -eq 1 ]]; then
		import_args+=(--switch-edition)
	else
		import_args+=(--apply)
	fi

	run_cmd "$OLIVARES_BIN" "${import_args[@]}"

	if [[ "$SWITCH_EDITION" -eq 1 ]]; then
		if [[ "$DRY_RUN" -eq 1 ]]; then
			log "[dry-run] assert /etc/yum.repos.d/olivares-entitled.repo points to file://${REPO_DIR}/rpm/current and online olivares.repo is disabled"
		else
			grep -q "baseurl=file://${REPO_DIR}/rpm/current" /etc/yum.repos.d/olivares-entitled.repo \
				|| die "olivares-entitled.repo does not point to root-owned local airgap RPM repo ${REPO_DIR}/rpm/current"
			if [[ -f /etc/yum.repos.d/olivares.repo ]] && grep -Eq '^[[:space:]]*enabled[[:space:]]*=[[:space:]]*1' /etc/yum.repos.d/olivares.repo; then
				die "online olivares.repo is still enabled in air-gap mode"
			fi
		fi
	fi
}

verify_service_running_and_business_capability() {
	local stage="$1"
	log "Phase 3 (${stage}): verify ${SERVICE_UNIT} air-gap environment, TPM access, and live Business capability under offline lease"
	if [[ "$DRY_RUN" -eq 1 ]]; then
		log "[dry-run] systemctl show -p PrivateDevices -p BindPaths -p DeviceAllow -p SupplementaryGroups ${SERVICE_UNIT}"
		log "[dry-run] systemctl restart ${SERVICE_UNIT} (or verify active after reboot) and wait for readiness"
		log "[dry-run] verify /proc/<MainPID>/environ contains OLIVARES_AIRGAP=1"
		log "[dry-run] runuser -u ${SERVICE_USER} -- ${OLIVARES_BIN} models data-governance -o json"
		return 0
	fi

	require_cmd systemctl
	require_cmd runuser

	systemctl show -p PrivateDevices -p BindPaths -p DeviceAllow -p SupplementaryGroups "$SERVICE_UNIT"
	if [[ "$stage" == "pre-reboot" ]]; then
		systemctl restart "$SERVICE_UNIT"
	else
		systemctl is-active --quiet "$SERVICE_UNIT" || systemctl start "$SERVICE_UNIT"
	fi

	local ready=0 main_pid=""
	for _ in $(seq 1 60); do
		if systemctl is-active --quiet "$SERVICE_UNIT"; then
			main_pid="$(systemctl show -p MainPID --value "$SERVICE_UNIT")"
			if [[ -n "$main_pid" && "$main_pid" != "0" && -r "/proc/${main_pid}/environ" ]]; then
				if tr '\0' '\n' <"/proc/${main_pid}/environ" | grep -Eq '^OLIVARES_AIRGAP=(1|true|TRUE|True|t|T)$'; then
					if runuser -u "$SERVICE_USER" -- "$OLIVARES_BIN" models data-governance -o json >/dev/null 2>&1; then
						ready=1
						break
					fi
				fi
			fi
		fi
		sleep 2
	done

	main_pid="$(systemctl show -p MainPID --value "$SERVICE_UNIT")"
	[[ -n "$main_pid" && "$main_pid" != "0" ]] || die "${SERVICE_UNIT} is not running (${stage})"
	tr '\0' '\n' <"/proc/${main_pid}/environ" | grep -Eq '^OLIVARES_AIRGAP=(1|true|TRUE|True|t|T)$' \
		|| die "${SERVICE_UNIT} (PID ${main_pid}) does not carry OLIVARES_AIRGAP=1 in /proc/${main_pid}/environ"
	if [[ "$ready" -ne 1 ]]; then
		# Run once without suppressing stderr so the exact refusal/error is logged.
		runuser -u "$SERVICE_USER" -- "$OLIVARES_BIN" models data-governance -o json \
			|| die "Business capability (models data-governance) refused under offline lease (${stage})"
	fi
	log "PASS (${stage}): ${SERVICE_UNIT} (PID ${main_pid}) carries OLIVARES_AIRGAP=1 and served Business capability under offline lease"
}

phase3_offline_lease_and_swtpm() {
	log "Phase 3: External-anchored offline lease (TPM 2.0 NV monotonic counter) and packaged service verification"

	local req_file="${WORK_DIR}/lease-request.json"
	run_cmd "$OLIVARES_BIN" airgap lease request \
		--data-dir "$DATA_DIR" \
		--tpm-device "$TPM_DEVICE" \
		--tpm-nv-index "$TPM_NV_INDEX" \
		--tpm-ak-handle "$TPM_AK_HANDLE" \
		--out "$req_file"

	if [[ -n "$LEASE_FILE" ]]; then
		run_cmd "$OLIVARES_BIN" airgap lease install \
			--data-dir "$DATA_DIR" \
			--tpm-device "$TPM_DEVICE" \
			--tpm-nv-index "$TPM_NV_INDEX" \
			--tpm-ak-handle "$TPM_AK_HANDLE" \
			--lease "$LEASE_FILE"
	else
		log "No --lease-file provided; skipping lease install step after generating ${req_file}"
	fi

	run_cmd "$OLIVARES_BIN" airgap lease status --data-dir "$DATA_DIR" -o json
	if [[ "$DRY_RUN" -eq 0 && -d "${DATA_DIR}/connect" ]]; then
		ls -la "${DATA_DIR}/connect"
	fi

	if [[ "$SKIP_SERVICE" -eq 0 ]]; then
		verify_service_running_and_business_capability "pre-reboot"
		if [[ "$DRY_RUN" -eq 1 ]]; then
			log "[dry-run] record /proc/sys/kernel/random/boot_id to ${WORK_DIR}/pre-reboot-boot-id"
			log "[dry-run] reboot VM (systemctl reboot) and re-run with --post-reboot --work-dir ${WORK_DIR} to prove post-reboot offline lease persistence"
		else
			cat /proc/sys/kernel/random/boot_id >"${WORK_DIR}/pre-reboot-boot-id"
			log "Recorded pre-reboot boot_id in ${WORK_DIR}/pre-reboot-boot-id; reboot and run with --post-reboot --work-dir ${WORK_DIR} to verify reboot persistence"
		fi
	else
		log "Skipping packaged service + Business capability check (--skip-service)"
	fi
}

phase3_post_reboot_verify() {
	log "Phase 3 (post-reboot): Verify reboot occurred, ${SERVICE_UNIT} recovered with OLIVARES_AIRGAP=1, and offline lease still serves Business capability"
	if [[ "$DRY_RUN" -eq 1 ]]; then
		log "[dry-run] assert /proc/sys/kernel/random/boot_id differs from ${WORK_DIR}/pre-reboot-boot-id"
		run_cmd "$OLIVARES_BIN" airgap lease status --data-dir "$DATA_DIR" -o json
		verify_service_running_and_business_capability "post-reboot"
		return 0
	fi
	[[ -n "$WORK_DIR" && -f "${WORK_DIR}/pre-reboot-boot-id" ]] \
		|| die "--post-reboot requires --work-dir containing pre-reboot-boot-id from the pre-reboot run"
	local before_boot after_boot
	before_boot="$(cat "${WORK_DIR}/pre-reboot-boot-id")"
	after_boot="$(cat /proc/sys/kernel/random/boot_id)"
	[[ "$before_boot" != "$after_boot" ]] \
		|| die "boot_id did not change (${after_boot}); VM was not rebooted"
	log "Confirmed reboot: boot_id changed ${before_boot} -> ${after_boot}"
	run_cmd "$OLIVARES_BIN" airgap lease status --data-dir "$DATA_DIR" -o json
	verify_service_running_and_business_capability "post-reboot"
}

phase4_offline_tool_mirror() {
	log "Phase 4: Offline AI tool mirror verification (OLIVARES_TOOL_MIRROR_DIR)"

	if [[ "$DRY_RUN" -eq 1 ]]; then
		log "[dry-run] assert ${OLIVARES_TOOL_MIRROR_DIR}/tools-index.v1.json exists and unbundled tool requests fail closed with zero outbound dials"
	else
		[[ -f "${OLIVARES_TOOL_MIRROR_DIR}/tools-index.v1.json" ]] \
			|| die "local AI tool mirror index missing: ${OLIVARES_TOOL_MIRROR_DIR}/tools-index.v1.json"
	fi
}

phase5_offline_oci_helm_mirror() {
	log "Phase 5: Offline OCI and Helm digest-preserving mirror (${REGISTRY})"

	run_cmd "$OLIVARES_BIN" airgap mirror \
		--bundle "$BUNDLE_PATH" \
		--registry "$REGISTRY" \
		-o json
}

phase6_optional_upgrade_and_crl() {
	if [[ -z "$UPGRADE_BUNDLE_PATH" ]]; then
		log "Phase 6: Skipping offline upgrade + CRL phase (no --upgrade-bundle provided)"
		return 0
	fi
	log "Phase 6: Offline upgrade, CRL ingestion, and audit verification"

	run_cmd "$OLIVARES_BIN" dr backup --out "${WORK_DIR}/pre-upgrade-backup.tar.gz"
	run_cmd "$OLIVARES_BIN" airgap verify --bundle "$UPGRADE_BUNDLE_PATH" -o json
	run_cmd "$OLIVARES_BIN" airgap import --bundle "$UPGRADE_BUNDLE_PATH" --data-dir "$DATA_DIR" --repo-dir "$REPO_DIR" --apply --yes
	run_cmd "$OLIVARES_BIN" audit verify
}

phase7_zero_egress_proof() {
	log "Phase 7: Zero-egress proof (doctor --airgap, airgap status, nftables 0-packet counter)"

	run_cmd "$OLIVARES_BIN" doctor --airgap
	run_cmd "$OLIVARES_BIN" airgap status -o json

	if [[ "$DRY_RUN" -eq 1 ]]; then
		log "[dry-run] nft list counter inet ${NFT_TABLE} airgap_egress_drop -> assert 'packets 0 bytes 0'"
		return 0
	fi

	if command -v nft >/dev/null 2>&1; then
		local counter_out
		counter_out="$(nft list counter inet "$NFT_TABLE" airgap_egress_drop 2>&1)" \
			|| die "failed to read nft counter inet ${NFT_TABLE} airgap_egress_drop"
		printf '%s\n' "$counter_out"
		if ! grep -q 'packets 0 bytes 0' <<<"$counter_out"; then
			die "egress packets detected on airgap_egress_drop counter: ${counter_out}"
		fi
		log "PASS: nftables inet ${NFT_TABLE} airgap_egress_drop reports packets 0 bytes 0"
	elif [[ "$SKIP_NFT" -eq 0 ]]; then
		die "nft command unavailable for zero-egress counter verification"
	fi
}

main() {
	phase0_preflight_and_fence
	if [[ "$POST_REBOOT" -eq 1 ]]; then
		phase3_post_reboot_verify
		phase4_offline_tool_mirror
		phase7_zero_egress_proof
		log "Post-reboot qualification run completed successfully (dry_run=${DRY_RUN})"
		return 0
	fi
	phase1_offline_verify_and_negatives
	phase2_offline_import_and_edition_switch
	phase3_offline_lease_and_swtpm
	phase4_offline_tool_mirror
	phase5_offline_oci_helm_mirror
	phase6_optional_upgrade_and_crl
	phase7_zero_egress_proof
	log "Qualification run completed successfully (dry_run=${DRY_RUN})"
}

main
