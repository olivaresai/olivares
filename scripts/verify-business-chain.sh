#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# WALK THE COMMERCIAL CHAIN THE WAY A CUSTOMER WALKS IT — up to the signed manifest.
#
# WHY THIS EXISTS, and it is not "one more check". Everything we already had verifies the
# chain from OUR side: `test:license-worker` drives the Worker with fakes, `e2e/live-e2e.mjs`
# drives it over real HTTP into workerd, `check-commerce-preflight.sh` asks whether an
# environment can deliver what it is about to charge, `verify-release.sh` verifies the release
# artefacts. All correct, all about the SERVER. On 2026-09-03 v26.8.0 was declared "verified
# end to end" while `olivares upgrade` could not verify the community channel at all: the
# client asks for `<channel>-manifest.json.sig` (core/release/channelurl.go:98) and the
# published release has no such asset. Every leg verified a signature; none verified THE ONE
# THE CLIENT ASKS FOR.
#
# So the instrument here is the CLIENT ITSELF. Not a curl that imitates it — the binary. A
# probe that re-derives the client's rules can drift from them (and did: a `curl` without -L
# reported a false red on a healthy channel because Go's http follows the 302 that
# `releases/latest/download` answers with, and the probe did not). The only probe that cannot
# drift from the client is the client.
#
# WHAT IT DOES NOT DO, said rather than implied:
#   - ⛔ IT DOES NOT FETCH OR VERIFY THE ARTEFACT BYTES. Every client call carries `--check`, and
#     the client RETURNS on that branch before `fetchArtifact` (cmd/olivares/cmd_upgrade.go). So a
#     channel whose manifest and signature are valid while the tarball is missing or corrupt comes
#     out clean here. What this walks is: licence installs · signed channel manifest verifies ·
#     anonymous download is refused. Calling that "pay-to-update, end to end" would be a label
#     wider than the measurement — the external contrast named it and it is corrected here rather
#     than argued with;
#   - it does not buy anything, ever. The enterprise client leg needs a licence and a download
#     token you already have; this script never touches money, and never writes to production;
#   - it does not replace the server-side legs above; it is the half they cannot cover;
#   - the LIVE legs are opt-in (--live) because their subject is a deployed environment. But
#     an OFF live leg is announced LOUDLY and the summary says the run was PARTIAL. That is
#     deliberate: the gate that would have caught the unsigned channel
#     (check-community-updates-prep.sh) has had a live half since d18c078f9 and it is opt-in
#     too — and nothing said so, so an offline green read as "the channel is fine".
#
# THREE ANSWERS, BY EXIT CODE, never by prose (canon §1.5):
#   0  clean          every leg that ran, passed
#   1  finding        a leg failed: the chain is broken where it says
#   2  could not look a precondition is missing (no binary, no network, no python3...)
#
# USAGE
#   scripts/verify-business-chain.sh --binary ./olivares [--live] [--endpoint URL]
#                                    [--enterprise-endpoint URL] [--license FILE]
#                                    [--download-token FILE] [--revoked-token FILE]
#                                    [--ota-pubkey B64]
#                                    [--current-version V] [--only LEG]
#
#   --revoked-token FILE  a credential whose entitlement was REVOKED or refunded. The brief asks
#         for three negative controls and this is the third: without it the run says so out loud
#         and exits 2, because "we did not try a revoked credential" is not "revoked credentials
#         are refused". In the sandbox it is the token of the refunded test purchase.
#
#   LEGs: channel-hermetic | channel-live | enterprise-denyclosed | enterprise-gate |
#         enterprise-client
set -u -o pipefail

RC_CLEAN=0
RC_FINDING=1
RC_BLIND=2

# Bench state, cleaned on EXIT (see the note in leg_channel_hermetic). Declared here so the trap
# below can read them under `set -u` even when the bench never ran.
VBC_BENCH_DIR=""
VBC_SRV_PID=""
# ⛔ A LIST, NOT A VARIABLE. `enterprise-denyclosed` and `enterprise-client` kept their temporary in the
# SAME variable, so a full walk that went through both left the first directory
# undeleted: the trap only saw the second one. One leak per full run.
VBC_TMPDIRS=()
vbc_cleanup() {
	[ -n "${VBC_SRV_PID}" ] && kill "${VBC_SRV_PID}" 2>/dev/null
	[ -n "${VBC_BENCH_DIR}" ] && rm -rf "${VBC_BENCH_DIR}"
	local d
	for d in "${VBC_TMPDIRS[@]:-}"; do
		[ -n "$d" ] && rm -rf "$d"
	done
	rm -rf -- "${B:-}" "${empty:-}" "${home:-}"
	return 0
}
B= empty= home=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap vbc_cleanup EXIT

say() { printf 'verify-business-chain: %s\n' "$*"; }
die_blind() { say "COULD NOT LOOK — $*"; exit "$RC_BLIND"; }

BINARY=""
LIVE=0
ENDPOINT=""                                    # empty = the client's own compiled default
ENT_ENDPOINT="https://licenses.olivares.ai"
LICENSE=""
DOWNLOAD_TOKEN_SRC=""
REVOKED_TOKEN_SRC=""
OTA_PUBKEY="${OLIVARES_OTA_PUBKEY:-}"
CURRENT_VERSION=""
ONLY=""

# ⛔ EVERY OPTION WITH A VALUE DEMANDS ITS VALUE, and that is not politeness: with `${2:-}` the variable was left
# empty without violating `set -u`, but `shift 2` FAILS when only one argument remains and, without `set -e`, the
# `while` consumed nothing and SPUN FOREVER. Measured by the contrast: `timeout 1s … --binary`
# ended in 124. A verification script that hangs on a truncated option is worse than one that
# refuses: the one that refuses says what is missing.
need_value() { [ "$1" -ge 2 ] || die_blind "the option $2 needs a value and none followed it."; }
while [ $# -gt 0 ]; do
	case "$1" in
	--binary) need_value $# "$1"; BINARY="$2"; shift 2 ;;
	--live) LIVE=1; shift ;;
	--endpoint) need_value $# "$1"; ENDPOINT="$2"; shift 2 ;;
	--enterprise-endpoint) need_value $# "$1"; ENT_ENDPOINT="$2"; shift 2 ;;
	--license) need_value $# "$1"; LICENSE="$2"; shift 2 ;;
	--download-token) need_value $# "$1"; DOWNLOAD_TOKEN_SRC="$2"; shift 2 ;;
	--revoked-token) need_value $# "$1"; REVOKED_TOKEN_SRC="$2"; shift 2 ;;
	--ota-pubkey) need_value $# "$1"; OTA_PUBKEY="$2"; shift 2 ;;
	--current-version) need_value $# "$1"; CURRENT_VERSION="$2"; shift 2 ;;
	--only) need_value $# "$1"; ONLY="$2"; shift 2 ;;
	# ⛔ THE END OF THE HELP IS DERIVED, NOT NUMBERED. It used to be `6,52p`, and when the header grew with the
	# third negative control the cut fell right in front of the list of LEGS: the help stopped
	# naming what the script measures. It is exactly the defect that was already cured once in this file
	# —the help did not name the option its enterprise leg requires— reappearing from the other end,
	# because a line number ages with the file it describes. Now it ends where the
	# header ends: at the first line that is already code.
	-h|--help) sed -n '6,/^set -u/p' "$0" | sed '$d'; exit 0 ;;
	*) die_blind "unknown argument: $1" ;;
	esac
done

[ -n "$BINARY" ] || die_blind "--binary is required: this script measures with the CLIENT, so there is nothing to measure without one."
[ -x "$BINARY" ] || die_blind "--binary $BINARY is not executable."
BINARY="$(cd "$(dirname "$BINARY")" && pwd)/$(basename "$BINARY")"

# A source-built binary has no version stamp, and `upgrade` REFUSES rather than guess (the
# anti-rollback and min-version guards are claims about the installed version). Declaring one
# keeps both guards armed; inventing a default here would hide the very refusal we want.
# ⛔ THE rc OF `version` IS OBSERVED. When going from a pipe to a command substitution the status was lost,
# so a binary that printed « dev » and exited non-zero was classified as a
# development build and received an invented version. Being unable to identify the binary is «could not
# look», not «it is dev».
BINARY_STAMPED=1
_ver_line="$("$BINARY" version 2>/dev/null)" || die_blind "\`$BINARY version\` failed: cannot identify the binary used for verification."
if grep -q ' dev ' <<<"$_ver_line"; then
	BINARY_STAMPED=0
	if [ -z "$CURRENT_VERSION" ]; then
		CURRENT_VERSION="0.0"
		say "note: the binary is an unstamped dev build, so --current-version defaults to ${CURRENT_VERSION} (both upgrade guards stay armed)."
	fi
fi
# ⛔ A STAMPED BINARY IS NOT DECLARED A VERSION, and the client is right to refuse it:
# «--current-version says X but <binary> reports Y — refusing to act on a declaration the target
# contradicts». Measured exercising the enterprise leg against the sandbox: passing the flag «just in case»
# turned a HEALTHY channel into a red that looked like the deployment's. The flag exists for the binary
# that does not know its version, not to contradict the one that does.
if [ "$BINARY_STAMPED" -eq 1 ] && [ -n "$CURRENT_VERSION" ]; then
	say "note: the binary reports its own version, so --current-version is dropped (the client refuses a declaration that contradicts the target)."
	CURRENT_VERSION=""
fi

runs=0
findings=0
partial=0
FAILED_LEGS=""

want_leg() { [ -z "$ONLY" ] || [ "$ONLY" = "$1" ]; }
pass() { runs=$((runs + 1)); say "  ok   · $1"; }
fail() { runs=$((runs + 1)); findings=$((findings + 1)); FAILED_LEGS="${FAILED_LEGS} $1"; say "  FAIL · $1 — $2"; }
skip_loud() { partial=$((partial + 1)); say "  SKIPPED (not measured) · $1 — $2"; }

client() {
	# The client, with the declared version and the key under test. stdout+stderr together:
	# the refusals we assert on are printed on stderr.
	local args=("upgrade" "--check")
	[ -n "$CURRENT_VERSION" ] && args+=("--current-version" "$CURRENT_VERSION")
	[ -n "$OTA_PUBKEY_ARG" ] && args+=("--pubkey" "$OTA_PUBKEY_ARG")
	"$BINARY" "${args[@]}" "$@" 2>&1
}

# ─────────────────────────────────────────────────────────────────────────────────────────
# LEG 1 · channel-hermetic — the client over a channel WE build, so the four verdicts are
# known in advance. This is the leg that can run anywhere, with no network and no deployment,
# and it is the one that pins the client's contract: a valid pair verifies, a tampered
# manifest is refused, a MISSING SIGNATURE is refused (the exact shape of the v26.8.0 defect),
# and a wrong key is refused. Without the last two, "it verifies" proves nothing: a client
# that accepts everything passes the first case too.
# ─────────────────────────────────────────────────────────────────────────────────────────
leg_channel_hermetic() {
	command -v python3 >/dev/null 2>&1 || die_blind "python3 is needed to serve the hermetic channel."
	command -v node >/dev/null 2>&1 || die_blind "node is needed to mint the throwaway OTA key."
	command -v tar >/dev/null 2>&1 || die_blind "tar is needed to build the throwaway artefact."

	local B; B="$(mktemp -d "${TMPDIR:-/tmp}/vbc.XXXXXX")" || die_blind "mktemp failed."
	[ -d "$B" ] || die_blind "mktemp returned no directory."
	# ⛔ THE CLEANER GOES ON `EXIT`, NOT ON `RETURN`, and the difference is not stylistic: this function
	# calls `die_blind`, which does `exit 2`, and a `trap … RETURN` does NOT fire when the
	# script exits — it fires when the function RETURNS. With the cleaner on RETURN, any «could not
	# look» in the middle of the leg left an HTTP server and its temporary directory alive, one
	# leak per failed run. The state lives in script variables (not `local`) so that the
	# EXIT trap sees them.
	VBC_BENCH_DIR="$B"
	VBC_SRV_PID=""

	mkdir -p "$B/dist" "$B/mirror/stable" || die_blind "cannot write under $B."
	printf 'not a real binary\n' > "$B/dist/olivares"
	# Keep the fixture above current shipped versions so the valid control proves
	# an upgrade is available, rather than taking the "already installed" branch.
	# The archive and manifest share the same bare MAJOR.MINOR.PATCH identity.
	tar -czf "$B/dist/olivares_24.12.0_linux_amd64.tar.gz" -C "$B/dist" olivares 2>/dev/null ||
		die_blind "tar could not build the throwaway artefact."

	# Key material is FRESH per run, on purpose: a committed key would make the green
	# reproducible from a secret in the tree, which is the opposite of what this proves.
	node -e '
const c=require("crypto");const {privateKey}=c.generateKeyPairSync("ed25519");
const j=privateKey.export({format:"jwk"});
const seed=Buffer.from(j.d,"base64url"), pub=Buffer.from(j.x,"base64url");
process.stdout.write(Buffer.concat([seed,pub]).toString("base64")+"\n"+pub.toString("base64")+"\n");
' > "$B/keys.txt" || die_blind "node could not mint an Ed25519 key."
	# 0600 even though it is ephemeral: a private key readable by the whole container teaches the wrong
	# habit, and whoever writes the next battery copies it.
	( umask 077; sed -n '1p' "$B/keys.txt" > "$B/priv.key" )
	local pub; pub="$(sed -n '2p' "$B/keys.txt")"
	[ -n "$pub" ] || die_blind "the minted key has no public half."

	"$BINARY" release manifest --version 24.12.0 --dir "$B/dist" --channel stable \
		--out "$B/mirror/stable/manifest.json" --sign-key "@$B/priv.key" >"$B/mk.log" 2>&1 ||
		die_blind "the client could not build its own signed manifest: $(tail -1 "$B/mk.log")"
	[ -s "$B/mirror/stable/manifest.json.sig" ] || die_blind "no signature was written beside the manifest."

	local port; port="$(python3 - <<'PY'
import socket
s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()
PY
)" || die_blind "could not pick a free port."
	( cd "$B/mirror" && exec python3 -m http.server "$port" --bind 127.0.0.1 >/dev/null 2>&1 ) &
	VBC_SRV_PID=$!
	local base="http://127.0.0.1:${port}/"
	local i=0
	while [ "$i" -lt 50 ]; do
		curl -fsS -m 2 -o /dev/null "${base}stable/manifest.json" 2>/dev/null && break
		i=$((i + 1)); sleep 0.1
	done
	[ "$i" -lt 50 ] || die_blind "the local channel never came up on port ${port}."

	local out rc
	OTA_PUBKEY_ARG="$pub"

	# A · a valid pair MUST verify. Without this the three refusals below prove only that the
	# client refuses everything.
	out="$(client --endpoint "$base")"; rc=$?
	if [ "$rc" -eq 0 ] && grep -q 'manifest verifies' <<<"$out"; then
		pass "channel-hermetic/valid: the client verifies a well-formed signed channel"
	else
		fail "channel-hermetic/valid" "a correctly signed channel was NOT accepted (rc=$rc): $(printf '%s' "$out" | tail -1)"
	fi

	# B · a TAMPERED manifest must be refused by signature, not by shape.
	cp "$B/mirror/stable/manifest.json" "$B/manifest.orig"
	python3 - "$B/mirror/stable/manifest.json" <<'PY'
import json,sys
p=sys.argv[1]; d=json.load(open(p)); d["version"]="24.13.0"; open(p,"w").write(json.dumps(d))
PY
	out="$(client --endpoint "$base")"; rc=$?
	if [ "$rc" -ne 0 ] && grep -q 'signature does not verify' <<<"$out"; then
		pass "channel-hermetic/tampered: a rewritten manifest is refused against the OTA key"
	else
		fail "channel-hermetic/tampered" "a manifest whose version was rewritten was NOT refused for its signature (rc=$rc)"
	fi
	cp "$B/manifest.orig" "$B/mirror/stable/manifest.json"

	# C · THE v26.8.0 SHAPE: manifest present, signature absent. This is the case that was
	# live in production while every other leg was green.
	mv "$B/mirror/stable/manifest.json.sig" "$B/sig.away"
	out="$(client --endpoint "$base")"; rc=$?
	if [ "$rc" -ne 0 ] && grep -q 'fetch manifest signature' <<<"$out"; then
		pass "channel-hermetic/unsigned: a channel serving a manifest with NO .sig is refused"
	else
		fail "channel-hermetic/unsigned" "a channel with a 404 signature was NOT refused (rc=$rc) — this is exactly the v26.8.0 shape"
	fi
	mv "$B/sig.away" "$B/mirror/stable/manifest.json.sig"

	# D · the RIGHT signature under the WRONG key. Presence is not verification.
	local other; other="$(node -e '
const c=require("crypto");const {privateKey}=c.generateKeyPairSync("ed25519");
process.stdout.write(Buffer.from(privateKey.export({format:"jwk"}).x,"base64url").toString("base64"));')"
	OTA_PUBKEY_ARG="$other"
	out="$(client --endpoint "$base")"; rc=$?
	if [ "$rc" -ne 0 ] && grep -q 'signature does not verify' <<<"$out"; then
		pass "channel-hermetic/wrong-key: a valid signature under another key is refused"
	else
		fail "channel-hermetic/wrong-key" "a signature made by a DIFFERENT key was accepted (rc=$rc)"
	fi
	# And the shared state is RETURNED clean on leaving the leg, for the same reason that
	# `channel-live` mints its key in a local: what one leg leaves set is inherited by the next,
	# and that coupling is only visible in the full walk.
	OTA_PUBKEY_ARG=""
}

# ─────────────────────────────────────────────────────────────────────────────────────────
# LEG 2 · channel-live — the same client against the real community channel. This is the leg
# whose absence let an unsigned channel ship.
# ─────────────────────────────────────────────────────────────────────────────────────────
leg_channel_live() {
	if [ "$LIVE" -ne 1 ]; then
		skip_loud "channel-live" "--live not given, so the DEPLOYED community channel was not measured at all"
		return
	fi
	# WITHOUT THE REAL KEY THIS LEG STILL SAYS SOMETHING — but only one thing, and it says
	# which. The client fetches the manifest AND its signature BEFORE verifying either, so a
	# MISSING SIGNATURE is a verdict that does not depend on the key at all. What does depend
	# on it is the opposite verdict: "the channel is good" cannot be reached with a throwaway
	# key, and claiming it would be the false green this whole script exists to prevent.
	# ⛔ THIS LEG'S KEY IS **LOCAL**. The first version minted it in the GLOBAL variable
	# `OTA_PUBKEY`, so the `enterprise-client` leg, which runs AFTER, handed it to the client and
	# came out «signature does not verify against the OTA key» — green with `--only enterprise-client` and
	# red in the full walk. A leg that contaminates the next one's state is only seen by
	# running the whole chain, which is exactly what this script exists for.
	local keyed=1 livekey="$OTA_PUBKEY"
	if [ -z "$livekey" ]; then
		keyed=0
		command -v node >/dev/null 2>&1 || die_blind "node is needed to mint the throwaway key for the live channel leg."
		livekey="$(node -e '
const c=require("crypto");const {privateKey}=c.generateKeyPairSync("ed25519");
process.stdout.write(Buffer.from(privateKey.export({format:"jwk"}).x,"base64url").toString("base64"));')" ||
			die_blind "node could not mint a throwaway key."
		say "  note: no --ota-pubkey given, so this leg can only prove ABSENCE (a missing signature), never presence."
	fi
	OTA_PUBKEY_ARG="$livekey"
	local out rc args=()
	[ -n "$ENDPOINT" ] && args+=(--endpoint "$ENDPOINT")
	out="$(client "${args[@]}")"; rc=$?
	if [ "$rc" -eq 0 ] && [ "$keyed" -eq 0 ]; then
		# ⛔ THIS BRANCH WAS A FALSE GREEN AND IT IS THE MOST EXPENSIVE ONE IN THE SCRIPT. With a key MINTED AT RANDOM
		# no healthy channel can verify, so an rc=0 here does not say «the channel is fine»: it says
		# that the client accepted under a key that signed nothing. The contrast reproduced it with
		# `--binary /bin/true`: a client that accepts everything turned a dead endpoint green.
		fail "channel-live/unkeyed-rc0-is-a-finding" "the client returned 0 under a RANDOM key: it is not verifying the channel signature"
	elif [ "$rc" -eq 0 ]; then
		pass "channel-live: the deployed community channel verifies for the client"
	elif grep -q 'fetch manifest signature' <<<"$out"; then
		fail "channel-live" "the channel serves a manifest with NO signature under the name the client composes: $(grep -m1 -o 'GET [^ ]* returned [0-9]*' <<<"$out")"
	elif grep -q 'fetch manifest http' <<<"$out"; then
		# ⛔ THE MANIFEST ITSELF IS MISSING, which is a DIFFERENT defect from the absent signature and must be named
		# separately: the client is asking for the channel at the endpoint it carries COMPILED IN, so a 404
		# here says «this binary points at a channel that does not exist», not «the channel is unsigned».
		# Measured with the sandbox artifact (rehearsal build of 2026-08-27): it asks for
		# `https://olivares.ai/updates/stable/manifest.json`, the community endpoint RETIRED that same
		# day, and therefore its channel is dead even though today's is healthy.
		fail "channel-live/no-manifest" "the channel does not exist at the endpoint this binary carries: $(grep -m1 -o 'GET [^ ]* returned [0-9]*' <<<"$out")"
	elif grep -q 'signature does not verify' <<<"$out"; then
		if [ "$keyed" -eq 1 ]; then
			fail "channel-live" "the channel's signature does not verify against the key given"
		else
			skip_loud "channel-live" "the channel serves BOTH files, but with a throwaway key nothing can be verified — re-run with --ota-pubkey to get a verdict"
		fi
	# The list of transport signatures is OPEN and that is a known limit, not an oversight: a new
	# client message would land as a FINDING instead of as «could not look». As long as the
	# client does not expose a machine-readable error class, this is what there is, and it is said.
	elif grep -qiE 'no such host|connection refused|network is unreachable|i/o timeout|timeout|EOF|tls: |certificate' <<<"$out"; then
		# Same reason as in `enterprise-gate`: an `exit 2` here buries the findings of the legs
		# that already ran. It is counted as not measured and the run goes on.
		skip_loud "channel-live" "the endpoint was unreachable, which is not the same as broken"
	else
		fail "channel-live" "the client refused for another reason (rc=$rc): $(printf '%s' "$out" | tail -1)"
	fi
}

# ─────────────────────────────────────────────────────────────────────────────────────────
# LEG 3 · enterprise-denyclosed — no licence, no enterprise upgrade, and the refusal happens
# BEFORE the network. Offline by construction.
# ─────────────────────────────────────────────────────────────────────────────────────────
leg_enterprise_denyclosed() {
	local out rc key
	# A KEY IS NEEDED TO GET AS FAR AS THE LICENCE CHECK, and it does not have to be the real
	# one: a build with no embedded key refuses for THAT first ("no OTA-verification key"),
	# which would make this leg red for the wrong reason. So a throwaway key is minted unless
	# the caller gave one. The assertion is unchanged — it is about the LICENCE — and if the
	# client ever refused for the key instead, the message would not match and this leg fails.
	key="$OTA_PUBKEY"
	if [ -z "$key" ]; then
		command -v node >/dev/null 2>&1 || die_blind "node is needed to mint the throwaway key for the deny-closed leg."
		key="$(node -e '
const c=require("crypto");const {privateKey}=c.generateKeyPairSync("ed25519");
process.stdout.write(Buffer.from(privateKey.export({format:"jwk"}).x,"base64url").toString("base64"));')" ||
			die_blind "node could not mint a throwaway key."
	fi
	# ⛔ WITH AN EXPLICIT AND EMPTY DATA-DIR. Without it the leg read the operator's default data-dir:
	# on a machine with a licence installed the client passes the local check and goes out to the network with the
	# fictitious token, so the leg measured the machine instead of the scenario it labels. It did not give a false
	# green, it gave a false RED — and it contradicted its own «offline by construction».
	local empty; empty="$(mktemp -d "${TMPDIR:-/tmp}/vbc-empty.XXXXXX")" || die_blind "mktemp failed."
	VBC_TMPDIRS+=("$empty")
	out="$("$BINARY" upgrade --enterprise --check --endpoint "$ENT_ENDPOINT" --token "not-a-real-token" \
		--data-dir "$empty" --pubkey "$key" 2>&1)"; rc=$?
	if [ "$rc" -ne 0 ] && grep -q 'no license installed' <<<"$out"; then
		pass "enterprise-denyclosed: without an installed licence the client refuses, even WITH a token"
	else
		fail "enterprise-denyclosed" "the client did not refuse an enterprise upgrade without a licence (rc=$rc)"
	fi
}

# ─────────────────────────────────────────────────────────────────────────────────────────
# LEG 4 · enterprise-gate — the licensed download gate, unauthenticated, from outside. The
# positive control matters more than the 403: a deployment that answered 403 to EVERYTHING
# would pass a bare "is it 403" check while serving nothing at all.
# ─────────────────────────────────────────────────────────────────────────────────────────
# ⛔ THIS LEG LEFT THE WHOLE SCRIPT WITH `exit 2` IN ITS THREE TRANSPORT BRANCHES, and that BURIES
# the findings of the earlier legs: `findings` could already be 1 —a channel that does not verify, for
# example— and a network drop here turned the run into «could not look», which is a softer verdict
# on something that HAD ALREADY been measured. A finding is a measured fact and later blindness
# does not erase it. The three branches now use `skip_loud` + `return`, so the run ends
# and the final count decides in the right order: findings first, then partiality.
leg_enterprise_gate() {
	if [ "$LIVE" -ne 1 ]; then
		skip_loud "enterprise-gate" "--live not given, so the deployed download gate was not measured"
		return
	fi
	command -v curl >/dev/null 2>&1 || die_blind "curl is needed for the gate leg."
	local code_health code_dl code_ghost
	# -L because the client follows redirects; a probe that does not follow them measures
	# something other than the client (measured 2026-09-03: a 302 read as a false red).
	code_health="$(curl -sS -L -m 20 -o /dev/null -w '%{http_code}' "${ENT_ENDPOINT%/}/health" 2>/dev/null)" || code_health="000"
	code_dl="$(curl -sS -L -m 20 -o /dev/null -w '%{http_code}' "${ENT_ENDPOINT%/}/download?os=linux&arch=amd64" 2>/dev/null)" || code_dl="000"
	[ "$code_dl" = "000" ] && { skip_loud "enterprise-gate/no-credential" "/download did not answer at all (transport)"; return; }
	code_ghost="$(curl -sS -L -m 20 -o /dev/null -w '%{http_code}' "${ENT_ENDPOINT%/}/this-route-does-not-exist" 2>/dev/null)" || code_ghost="000"

	if [ "$code_health" = "000" ]; then
		skip_loud "enterprise-gate" "${ENT_ENDPOINT} did not answer at all (transport)"
		return
	fi
	if [ "$code_health" != "200" ]; then
		fail "enterprise-gate/health" "the worker's /health answered ${code_health}, so the rest of this leg would measure a dead deployment"
		return
	fi
	pass "enterprise-gate/health: the deployment answers (200)"

	if [ "$code_dl" = "403" ]; then
		pass "enterprise-gate/no-credential: an unauthenticated download is refused (403)"
	else
		fail "enterprise-gate/no-credential" "an unauthenticated /download answered ${code_dl}, not 403 — without a credential there must be no bytes"
	fi

	# The control demands the DOCUMENTED 404 (`src/index.ts`, route not found), not «anything
	# but 403»: with that lax form, a TRANSPORT failure (000) passed for a valid control and
	# announced that the gate discriminates when in fact nothing had been measured.
	if [ "$code_ghost" = "000" ]; then
		skip_loud "enterprise-gate/control" "the invented route did not answer at all (transport), so the 403 above is unproven"
	elif [ "$code_ghost" = "404" ]; then
		pass "enterprise-gate/control: an invented route answers 404, so the 403 is the gate and not a blanket"
	else
		fail "enterprise-gate/control" "an invented route answers ${code_ghost} (want 404): the 403 above does not prove the gate discriminates"
	fi
}

# ─────────────────────────────────────────────────────────────────────────────────────────
# LEG 5 · enterprise-client — the paying customer's own path, end to end. Needs a licence
# that ALREADY exists (this script never buys anything).
# ─────────────────────────────────────────────────────────────────────────────────────────
leg_enterprise_client() {
	if [ "$LIVE" -ne 1 ] || [ -z "$LICENSE" ] || [ -z "$DOWNLOAD_TOKEN_SRC" ]; then
		skip_loud "enterprise-client" "needs --live, --license <file> AND --download-token <file>; the customer path with a real entitlement was NOT exercised"
		return
	fi
	[ -r "$LICENSE" ] || die_blind "--license $LICENSE is not readable."
	# ⛔ THE TOKEN IS MANDATORY EVEN IF THE LICENCE IS INSTALLED, and the first version of this leg
	# did not pass it: `upgrade --enterprise` refuses with «--token is required for --enterprise (it is in
	# your license/fulfillment email)» BEFORE looking at the licence (`cmd/olivares/cmd_upgrade.go`), so
	# the ONLY positive leg of the enterprise path could NEVER come out green. A permanent red
	# is learned to be ignored, which is worse than not having the leg. Measured exercising the path by hand.
	#
	# It is read from a FILE, and that keeps the token out of THIS script's argv and out of the shell
	# history. ⚠ It does NOT keep it out of everything: below it travels in the client's `--token` and in curl's URL,
	# both visible in `ps` and the second also in any access log. It is said because the
	# previous label promised secrecy against `ps` and did not deliver; closing it for real requires the
	# client to accept the token by file or by standard input, and that is a change to the client.
	[ -r "$DOWNLOAD_TOKEN_SRC" ] || die_blind "--download-token takes the PATH of a file holding the token; $DOWNLOAD_TOKEN_SRC is not readable."
	local token; token="$(tr -d '\n\r' < "$DOWNLOAD_TOKEN_SRC")"
	[ -n "$token" ] || die_blind "--download-token $DOWNLOAD_TOKEN_SRC is empty."

	local home; home="$(mktemp -d "${TMPDIR:-/tmp}/vbc-home.XXXXXX")" || die_blind "mktemp failed."
	VBC_TMPDIRS+=("$home")
	local out rc
	out="$("$BINARY" license install "$LICENSE" --data-dir "$home" 2>&1)"; rc=$?
	if [ "$rc" -ne 0 ]; then
		fail "enterprise-client/install" "the licence did not install: $(printf '%s' "$out" | tail -1)"
		return
	fi
	pass "enterprise-client/install: the licence installs and verifies against this build's own key"
	# ⛔ OPTIONAL ARGUMENTS ARE BUILT IN AN ARRAY, NOT WITH `${VAR:+--flag "$VAR"}`. Inside
	# that expansion the quotes are CHARACTERS, so the value arrived quoted and the client
	# rejected it asking for the very flag it had just been passed — a red that looked like the
	# deployment's and was the script's. Measured exercising the leg against the sandbox.
	local eargs=(upgrade --enterprise --check --data-dir "$home" --endpoint "$ENT_ENDPOINT" --token "$token")
	[ -n "$CURRENT_VERSION" ] && eargs+=(--current-version "$CURRENT_VERSION")
	[ -n "$OTA_PUBKEY" ] && eargs+=(--pubkey "$OTA_PUBKEY")
	out="$("$BINARY" "${eargs[@]}" 2>&1)"; rc=$?
	# ⛔ AND AN AUTHENTICATED POSITIVE AGAINST THE GATE, which is what the whole script was missing: up to
	# here it only proved that WITHOUT a credential there are no bytes. A deployment that answered 403 to EVERYTHING
	# met that half. A 1 KiB RANGE is requested with the buyer's token —not the 99 MB: what
	# this leg can assert is that the gate SERVES whoever is entitled, not that the bytes match
	# the manifest, and the latter requires the whole download and is not faked here.
	# ⛔ THREE IDENTICAL REQUESTS THAT DIFFER ONLY IN THE CREDENTIAL, and the first version of
	# this was not: it sent `Range` ONLY on the authenticated one and no credential on the other, so
	# «206 with a token and 403 without» was satisfied by a server that routed on `Range` and ignored the
	# token entirely. The contrast reproduced it with a server that returned an EMPTY 206 to any
	# request with a range and 403 to any without: three `ok` and exit 0, without authorizing or delivering.
	#
	# Now it varies ONE thing: the token. And the positive demands what a 206 means —`Content-Range` and
	# 1024 bytes served—, because an empty 206 is not a delivery. A 200 is no longer accepted: a
	# range is answered with 206, and admitting 200 was admitting «any page at all».
	local q="os=linux&arch=amd64"
	local gate="${ENT_ENDPOINT%/}/download"
	local auth_meta anon_code bogus_code auth_code auth_size auth_range
	auth_meta="$(curl -sS -L -m 60 -r 0-1023 -o /dev/null -D - -w '\n%{http_code} %{size_download}' \
		"${gate}?token=${token}&${q}" 2>/dev/null)" || auth_meta=""
	anon_code="$(curl -sS -L -m 30 -r 0-1023 -o /dev/null -w '%{http_code}' "${gate}?${q}" 2>/dev/null)" || anon_code="000"
	bogus_code="$(curl -sS -L -m 30 -r 0-1023 -o /dev/null -w '%{http_code}' "${gate}?token=not-this-holders-token&${q}" 2>/dev/null)" || bogus_code="000"
	auth_code="$(printf '%s' "$auth_meta" | tail -1 | awk '{print $1}')"
	auth_size="$(printf '%s' "$auth_meta" | tail -1 | awk '{print $2}')"
	auth_range="$(grep -ci '^content-range:' <<<"$auth_meta" || true)"
	if [ -z "$auth_code" ] || [ "$auth_code" = "000" ] || [ "$anon_code" = "000" ] || [ "$bogus_code" = "000" ]; then
		skip_loud "enterprise-client/bytes" "the gate did not answer one of the three requests (transport): auth=${auth_code:-000} anon=${anon_code} bogus=${bogus_code}"
	elif [ "$auth_code" != "206" ]; then
		fail "enterprise-client/bytes" "the entitled ranged request answered ${auth_code} (want 206): a paid holder is not being served its bytes"
	elif [ "$auth_size" != "1024" ] || [ "$auth_range" -eq 0 ]; then
		fail "enterprise-client/bytes" "the 206 carried ${auth_size} byte(s) and ${auth_range} Content-Range header(s): a 206 without the range or without bytes is not a delivery"
	elif [ "$anon_code" != "403" ] || [ "$bogus_code" != "403" ]; then
		fail "enterprise-client/bytes" "the SAME request without a token answered ${anon_code} and with a bogus token ${bogus_code} (want 403 both): the credential is not what decides"
	else
		pass "enterprise-client/bytes: same ranged request — real token 206 with 1024 bytes and Content-Range, no token 403, bogus token 403"
	fi
	# ⛔ THE THIRD NEGATIVE CONTROL THAT THE BRIEF ASKS FOR, and that was missing: «revoked licence → refusal».
	# The other two were there —no entitlement means no bytes (above), a tampered manifest is refused
	# (`channel-hermetic/tampered`)— and this one was not, so the script said «negative controls» while being
	# two out of three.
	#
	# ⚠ AND IT IS NOT FAKED WITH AN INVENTED TOKEN. `bogus_code` above proves something else: that a string
	# that NEVER was a credential is rejected. A REVOKED credential was valid and stopped being so, which
	# is the path where the interesting defect lives — a cache, a registry that is not re-queried,
	# a signature that still verifies. Without a token of that class, this has NOT been measured: it is said and the
	# run exits 2, instead of letting a `bogus` serve as an alibi.
	if [ -z "$REVOKED_TOKEN_SRC" ]; then
		skip_loud "enterprise-client/revoked" "no --revoked-token: 'a revoked entitlement is refused' was NOT exercised (a bogus token proves something else)"
	else
		[ -r "$REVOKED_TOKEN_SRC" ] || die_blind "--revoked-token takes the PATH of a file holding the token; $REVOKED_TOKEN_SRC is not readable."
		local revoked; revoked="$(tr -d '\n\r' < "$REVOKED_TOKEN_SRC")"
		[ -n "$revoked" ] || die_blind "--revoked-token $REVOKED_TOKEN_SRC is empty."
		if [ "$revoked" = "$token" ]; then
			die_blind "--revoked-token and --download-token hold the SAME credential: this control would compare a token with itself."
		fi
		# The BODY is kept as well as the code, and not as decoration: a 403 that says nothing and a 403 that
		# says «purchase refunded <instant>» are the same number and two different products for whoever
		# receives it. The text is not required —a deny-closed deployment may refuse flatly without being
		# broken— but it is PRINTED, because it is the evidence of WHY it refused, and without it the leg
		# does not distinguish a revocation from an expiry or from a token that never existed.
		local rev_body rev_code
		rev_body="$(curl -sS -L -m 30 -r 0-1023 -w '\n%{http_code}' "${gate}?token=${revoked}&${q}" 2>/dev/null)" || rev_body=""
		rev_code="$(printf '%s' "$rev_body" | tail -1)"
		[ -n "$rev_code" ] || rev_code="000"
		local rev_why; rev_why="$(printf '%s' "$rev_body" | sed '$d' | head -1 | cut -c1-160)"
		if [ "$rev_code" = "000" ]; then
			skip_loud "enterprise-client/revoked" "the gate did not answer the revoked-credential request (transport), so the revocation was NOT measured"
		elif [ "$rev_code" = "403" ]; then
			pass "enterprise-client/revoked: the SAME ranged request with a REVOKED credential is refused (403)${rev_why:+ — ${rev_why}}"
		else
			fail "enterprise-client/revoked" "a REVOKED entitlement answered ${rev_code} to the same request the live one answers 206: revocation is not reaching the download gate"
		fi
	fi
	if [ "$rc" -eq 0 ]; then
		pass "enterprise-client/check: the licensed client reads and VERIFIES its channel manifest"
	elif grep -qiE 'no such host|connection refused|network is unreachable|i/o timeout|timeout|EOF|tls: |certificate' <<<"$out"; then
		# ⛔ THIS BRANCH WAS MISSING, and its absence turned a downed endpoint into «the client could not
		# verify the channel» — a FINDING against the deployment for a transport failure. The `channel-live`
		# leg already distinguished the two things; this one did not, and it was the same class of error that this
		# script exists not to commit.
		skip_loud "enterprise-client/check" "the endpoint did not answer (transport), so the licensed path was NOT measured: $(printf '%s' "$out" | tail -1)"
	elif grep -q 'purchase refunded' <<<"$out"; then
		# A refunded entitlement is NOT a broken chain: it is the gate working. It is named so that
		# a cleanup purchase is not read as red.
		skip_loud "enterprise-client/check" "this entitlement is REFUNDED and the gate cut it, which is the gate working: $(printf '%s' "$out" | tail -1)"
	else
		fail "enterprise-client/check" "the licensed client could not verify the enterprise channel (rc=$rc): $(printf '%s' "$out" | tail -1)"
	fi
}

OTA_PUBKEY_ARG=""

say "binary=$BINARY live=$LIVE endpoint=${ENDPOINT:-<client default>} enterprise=${ENT_ENDPOINT}"
want_leg channel-hermetic && leg_channel_hermetic
want_leg channel-live && leg_channel_live
want_leg enterprise-denyclosed && leg_enterprise_denyclosed
want_leg enterprise-gate && leg_enterprise_gate
want_leg enterprise-client && leg_enterprise_client

[ "$runs" -gt 0 ] || die_blind "no leg ran (--only ${ONLY} matched nothing): a run that measured nothing is not clean."

# A FINDING beats blindness: it is a measured fact, and another leg not being lookable does not
# erase it. But the summary has to say BOTH things, or whoever reads an rc=1 assumes the
# whole chain was measured and that only this failed.
if [ "$findings" -gt 0 ]; then
	say "FINDINGS: ${findings} of ${runs} checks failed —${FAILED_LEGS}"
	[ "$partial" -gt 0 ] && say "  …and ${partial} check(s) were NOT measured either (see SKIPPED above): this run is a finding AND incomplete."
	exit "$RC_FINDING"
fi
# ⛔ A CHAIN SUMMARY CAN ONLY BE PRINTED BY A RUN THAT HAS LOOKED AT THE CHAIN. With `--only`
# ONE leg is exercised on purpose: that is legitimate and exits 0, but with its own label. Reusing
# «all measured with the client itself» for a single leg is exactly the surplus green that this
# script exists not to give.
# ⛔ AND `partial` IS CONSULTED BEFORE `--only`, not after. The other way round —which is how it was— a
# selected leg that declared «COULD NOT LOOK» in one of its halves exited 0 with its «clean»
# label, because the `--only` return was above the partiality one. The contrast reproduced it:
# `--only enterprise-client` against a dead endpoint, rc=0.
if [ "$partial" -gt 0 ]; then
	if [ -n "$ONLY" ]; then
		say "PARTIAL: selected leg '${ONLY}' passed ${runs} check(s) and ${partial} were NOT measured (see SKIPPED above): exit 2."
	else
		say "PARTIAL: ${runs} check(s) passed and ${partial} leg(s) were NOT measured (see SKIPPED above). This is not a verified chain: exit 2."
	fi
	exit "$RC_BLIND"
fi
if [ -n "$ONLY" ]; then
	say "OK — selected leg '${ONLY}' clean over ${runs} check(s). THE CHAIN WAS NOT EVALUATED."
	exit "$RC_CLEAN"
fi
say "OK — ${runs} checks, all measured with the client itself."
exit "$RC_CLEAN"
