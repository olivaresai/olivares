#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for scripts/verify-business-chain.sh — and it is a MUTATION battery, because a
# chain-walker that only ever sees a healthy chain proves nothing about what it would do with
# a broken one. Each case replaces the CLIENT with a faithful fake, breaks exactly one thing
# in it, and requires the walker to go red NAMING THAT LEG. A mutant that survives means the
# corresponding assertion is decorative.
#
# HERMETIC: no network, no real binary, no deployment. The fake client speaks the four
# sub-commands the walker uses (`version`, `release manifest`, `upgrade --check`,
# `upgrade --enterprise --check`) against the walker's own local channel, so the file
# manipulation being tested (tamper the manifest, take the .sig away, swap the key) is real
# even though the cryptography is modelled.
#
# WHY A FAKE AND NOT THE REAL BINARY: the real one is exercised by the walker itself in every
# live run and by hand in the census; here the subject under test is the WALKER'S JUDGEMENT,
# and a real binary cannot be made to lie on demand. The fake can — that is the whole point.
#
# Exit: 0 all cases behaved · 1 a mutant survived (or a control failed) · 2 could not look.
set -u -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
SUT="$ROOT/scripts/verify-business-chain.sh"
[ -f "$SUT" ] || { echo "test-verify-business-chain: COULD NOT CHECK: cannot find $SUT" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "test-verify-business-chain: COULD NOT CHECK: missing python3" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "test-verify-business-chain: COULD NOT CHECK: missing curl" >&2; exit 2; }

T="$(mktemp -d "${TMPDIR:-/tmp}/tvbc.XXXXXX")" || exit 2
[ -d "$T" ] || exit 2
trap 'rm -rf "$T"' EXIT

fails=0
cases=0

# ── The fake client ──────────────────────────────────────────────────────────────────────
# It models the contract the walker depends on. OLIVARES_FAKE_MUTANT names the single lie.
cat > "$T/fake-olivares" <<'FAKE'
#!/usr/bin/env bash
set -u -o pipefail
MUT="${OLIVARES_FAKE_MUTANT:-none}"
sub="${1:-}"; shift || true

if [ "$sub" = "version" ]; then
	echo "olivares dev (commit none, built unknown, linux/amd64)"
	exit 0
fi

if [ "$sub" = "release" ] && [ "${1:-}" = "manifest" ]; then
	shift
	out=""; ver=""
	while [ $# -gt 0 ]; do
		case "$1" in
		--out) out="$2"; shift 2 ;;
		--version) ver="$2"; shift 2 ;;
		*) shift ;;
		esac
	done
	[[ "$ver" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { echo "fake: manifest version must be MAJOR.MINOR.PATCH" >&2; exit 2; }
	[ -n "$out" ] || { echo "fake: no --out" >&2; exit 1; }
	mkdir -p "$(dirname "$out")"
	printf '{"channel":"stable","version":"%s"}\n' "$ver" > "$out"
	# The "signature" is the digest of the bytes it signs, which is enough to model the only
	# property the walker asserts: it stops matching when the manifest changes.
	sha256sum < "$out" | cut -d' ' -f1 > "$out.sig"
	echo "wrote $out"
	exit 0
fi

# `license install` is part of the contract the walker uses in the enterprise leg, so the fake
# speaks it: without this, the transport case died at the installation and never got to measure what it
# wants to measure. It accepts any readable file; what that case exercises is the TRANSPORT.
if [ "$sub" = "license" ] && [ "${1:-}" = "install" ]; then
	# ⛔ AND IT LEAVES A RECORD IN ITS `--data-dir`, which is what it was missing: without that the fake said
	# «no license installed» EVEN IF one had just been installed, so the positive half of the enterprise
	# leg could not come out green with this battery and the battery could not exercise it. The real client
	# stores the licence there; the fake stores a marker, which is what the walker observes.
	fdd=""
	while [ $# -gt 0 ]; do
		case "$1" in --data-dir) fdd="$2"; shift 2 ;; *) shift ;; esac
	done
	[ -n "$fdd" ] && { mkdir -p "$fdd" && : > "$fdd/installed.marker"; }
	echo '{"status":"valid"}'
	exit 0
fi

if [ "$sub" = "upgrade" ]; then
	ent=0; base=""; pubkey=""; ddir=""
	while [ $# -gt 0 ]; do
		case "$1" in
		--enterprise) ent=1; shift ;;
		--endpoint) base="$2"; shift 2 ;;
		--pubkey) pubkey="$2"; shift 2 ;;
		--data-dir) ddir="$2"; shift 2 ;;
		--current-version)
			[[ "$2" =~ ^(0\.(0|[1-9][0-9]*)|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$ ]] || { echo "fake: current version must be 0.MINOR or MAJOR.MINOR.PATCH" >&2; exit 2; }
			shift 2 ;;
		--check|--token) [ "$1" = "--check" ] && shift || shift 2 ;;
		*) shift ;;
		esac
	done
	if [ "$ent" -eq 1 ]; then
		if [ "$MUT" = "enterprise-open" ]; then
			echo "check OK: manifest verifies"; exit 0
		fi
		# The fake knows how to simulate a downed endpoint, because the walker has to distinguish «could not
		# look» from «the channel is broken» in this leg too. It is requested by sentinel and not by port:
		# the lesson of the live mutant.
		if [ -n "${OLIVARES_FAKE_DEAD_ENDPOINT:-}" ] && [ "${OLIVARES_FAKE_DEAD_ENDPOINT}" = "$base" ]; then
			echo "Error: fetch manifest: dial tcp 127.0.0.1:1: connect: connection refused" >&2
			exit 1
		fi
		if [ -z "$ddir" ] || [ ! -f "$ddir/installed.marker" ]; then
			echo "Error: no license installed: run \`olivares license install <file>\` first" >&2
			exit 1
		fi
		# With a licence installed the fake does what the client does: ask for the channel's manifest
		# at its endpoint and verify its signature. It falls through to the common path below on purpose, so that the
		# enterprise leg is measured with the SAME code as the community one and not with a lenient branch.
	fi
	# The LIVE mutant answers BEFORE looking at anything: a client broken in production accepts without
	# checking, and if it ran after the `curl` it would die of the transport instead of its
	# own permissiveness — which is exactly the defect the `channel-live` leg has to catch.
	# ⛔ EXPLICIT SENTINEL, NOT A PORT RANGE. The first version discriminated with
	# `:8[0-9][0-9][0-9][0-9]*/` believing it recognized «the high port of the hermetic bench», and that pattern
	# only matches 80000-89999: impossible TCP ports. So the mutant also accepted on the
	# bench, and the battery did not see it because it only exercised it with `--only channel-live`. It was caught by the
	# external contrast: «it does not meet the claim of breaking exactly one thing».
	if [ "$MUT" = "live-accepts-anything" ] && [ "${OLIVARES_FAKE_LIVE_SENTINEL:-}" = "$base" ]; then
		echo "check OK: manifest verifies"; exit 0; fi
	murl="${base%/}/stable/manifest.json"
	body="$(curl -fsS -m 5 "$murl" 2>/dev/null)" || { echo "Error: fetch manifest $murl" >&2; exit 1; }
	sig="$(curl -fsS -m 5 "$murl.sig" 2>/dev/null)" || {
		if [ "$MUT" = "accept-unsigned" ]; then echo "check OK: manifest verifies"; exit 0; fi
		echo "Error: fetch manifest signature: $murl.sig: GET $murl.sig returned 404" >&2
		exit 1; }
	want="$(printf '%s\n' "$body" | sha256sum | cut -d' ' -f1)"
	# The key is modelled as a domain separator: a different key cannot produce this signature.
	# `accept-anything` is the mutant that makes verification decorative.
	if [ "$MUT" = "accept-anything" ]; then echo "check OK: manifest verifies"; exit 0; fi
	if [ "$MUT" = "refuse-everything" ]; then
		echo "Error: REFUSING to upgrade: release: signature does not verify against the OTA key" >&2; exit 1; fi
	if [ "$want" != "$sig" ]; then
		echo "Error: REFUSING to upgrade: release: signature does not verify against the OTA key" >&2; exit 1; fi
	if [ "$MUT" = "ignore-key" ]; then echo "check OK: manifest verifies"; exit 0; fi
	if [ -n "${OLIVARES_FAKE_KEY:-}" ] && [ "$pubkey" != "${OLIVARES_FAKE_KEY}" ]; then
		echo "Error: REFUSING to upgrade: release: signature does not verify against the OTA key" >&2; exit 1; fi
	echo "check OK: manifest verifies and an upgrade is available"
	exit 0
fi

echo "fake: unsupported: $sub $*" >&2
exit 64
FAKE
chmod +x "$T/fake-olivares"
# ⛔ A noexec `TMPDIR` IS «COULD NOT LOOK», NOT NINE FAILURES. In this container `/tmp` is
# mounted noexec: the `chmod` works, the file CANNOT be executed, and the script under test
# rejected it as «not executable» — the battery exited 1 with 9 of 11 cases red because of a property of the
# MOUNT, not of the subject. The external contrast uncovered it by running it with the default TMPDIR.
"$T/fake-olivares" version >/dev/null 2>&1 || {
	echo "test-verify-business-chain: COULD NOT CHECK: cannot EXECUTE files under ${TMPDIR:-/tmp} (mounted noexec?); export an executable TMPDIR" >&2
	exit 2; }
for _tool in node tar sha256sum cut timeout; do
	command -v "$_tool" >/dev/null 2>&1 || {
		echo "test-verify-business-chain: COULD NOT CHECK: missing $_tool" >&2; exit 2; }
done

# The walker mints a fresh key per run and passes it to the client; the fake pins the FIRST
# key it is shown, so the wrong-key case can differ from it. That pinning happens in a wrapper
# so the fake itself stays stateless.
cat > "$T/olivares" <<WRAP
#!/usr/bin/env bash
set -u
KEYFILE="$T/pinned.key"
for a in "\$@"; do :; done
prev=""
for a in "\$@"; do
	if [ "\$prev" = "--pubkey" ] && [ ! -s "\$KEYFILE" ]; then printf '%s' "\$a" > "\$KEYFILE"; fi
	prev="\$a"
done
[ -s "\$KEYFILE" ] && export OLIVARES_FAKE_KEY="\$(cat "\$KEYFILE")"
exec "$T/fake-olivares" "\$@"
WRAP
chmod +x "$T/olivares"

run_walker() { # $1 = mutant, rest = extra args
	local mut="$1"; shift
	rm -f "$T/pinned.key"
	OLIVARES_FAKE_MUTANT="$mut" bash "$SUT" --binary "$T/olivares" --only channel-hermetic "$@" 2>&1
}

check() { # name, expected-rc, actual-rc, output, must-contain
	local name="$1" want="$2" got="$3" out="$4" needle="${5:-}"
	cases=$((cases + 1))
	if [ "$got" != "$want" ]; then
		echo "FAIL · $name: expected rc=$want, got rc=$got"
		printf '%s\n' "$out" | sed 's/^/       /' | tail -6
		fails=$((fails + 1)); return
	fi
	if [ -n "$needle" ] && ! grep -q -- "$needle" <<<"$out"; then
		echo "FAIL · $name: rc was right but the reason was not named (missing: $needle)"
		printf '%s\n' "$out" | sed 's/^/       /' | tail -6
		fails=$((fails + 1)); return
	fi
	echo "ok   · $name"
}

# ── POSITIVE CONTROL: a faithful client must come out CLEAN ─────────────────────────────
# Without this every mutant below could be passing for the wrong reason (a walker that always
# says "finding" catches every mutant and is worthless).
out="$(run_walker none)"; rc=$?
check "positive control: a faithful client passes the four hermetic cases" 0 "$rc" "$out" "4 check(s)"
check "and a scoped run says so instead of claiming the chain" 0 "$rc" "$out" "THE CHAIN WAS NOT EVALUATED"

# ── MUTANTS ─────────────────────────────────────────────────────────────────────────────
out="$(run_walker accept-anything)"; rc=$?
check "mutant accept-anything: a client that verifies nothing is caught" 1 "$rc" "$out" "channel-hermetic/tampered"

out="$(run_walker accept-unsigned)"; rc=$?
check "mutant accept-unsigned: a client that accepts a channel with NO .sig is caught (the v26.8.0 shape)" 1 "$rc" "$out" "channel-hermetic/unsigned"

out="$(run_walker ignore-key)"; rc=$?
check "mutant ignore-key: a client that ignores WHICH key signed is caught" 1 "$rc" "$out" "channel-hermetic/wrong-key"

out="$(run_walker refuse-everything)"; rc=$?
check "mutant refuse-everything: a client that refuses even a valid channel is caught" 1 "$rc" "$out" "channel-hermetic/valid"

rm -f "$T/pinned.key"
out="$(OLIVARES_FAKE_MUTANT=enterprise-open bash "$SUT" --binary "$T/olivares" --only enterprise-denyclosed 2>&1)"; rc=$?
check "mutant enterprise-open: an enterprise upgrade WITHOUT a licence is caught" 1 "$rc" "$out" "enterprise-denyclosed"

# ── THE MUTANT THE CONTRAST MISSED, and it is the one that closes the most expensive false green ──
# `accept-live-with-random-key`: a client that is correct on the hermetic channel and, in the LIVE leg,
# returns 0 no matter what. It used to survive the whole battery because the four channel mutants
# are exercised with `--only channel-hermetic` and nobody exercised `channel-live`. It dies under the assertion
# `channel-live/unkeyed-rc0-is-a-finding`: with a key MINTED AT RANDOM, an rc=0 cannot be a pass.
rm -f "$T/pinned.key"
out="$(OLIVARES_FAKE_MUTANT=live-accepts-anything OLIVARES_FAKE_LIVE_SENTINEL="http://127.0.0.1:1/" \
	bash "$SUT" --binary "$T/olivares" --live --only channel-live --endpoint "http://127.0.0.1:1/" 2>&1)"; rc=$?
check "mutant accept-live-with-random-key: a client that returns 0 in the LIVE leg under a random key is caught" 1 "$rc" "$out" "unkeyed-rc0-is-a-finding"

# And the control that was missing: that mutant must leave the hermetic leg INTACT. Without it, «it breaks
# exactly one thing» was a claim of the label and not a measured property.
rm -f "$T/pinned.key"
out="$(OLIVARES_FAKE_MUTANT=live-accepts-anything OLIVARES_FAKE_LIVE_SENTINEL="http://127.0.0.1:1/" \
	bash "$SUT" --binary "$T/olivares" --only channel-hermetic 2>&1)"; rc=$?
check "and the same mutant does NOT affect the hermetic leg: it remains clean" 0 "$rc" "$out" "4 check(s)"

# And its no-fire, which is the half that stops the guard above from being «always rejects»: an honest
# client against a dead endpoint CANNOT exit 0, and that has to be read as a channel finding,
# never as the mutant above.
rm -f "$T/pinned.key"
out="$(bash "$SUT" --binary "$T/olivares" --live --only channel-live --endpoint "http://127.0.0.1:1/" 2>&1)"; rc=$?
cases=$((cases + 1))
if [ "$rc" != "0" ] && ! grep -q "unkeyed-rc0-is-a-finding" <<<"$out"; then
	echo "ok   · no-fire: an honest client against a dead endpoint is NOT reported as the unkeyed mutant"
else
	echo "FAIL · an honest client against a dead endpoint was misread (rc=$rc)"
	printf '%s\n' "$out" | sed 's/^/       /' | tail -4
	fails=$((fails + 1))
fi

# ── #13 · a truncated option has to REFUSE, not spin forever ──────────────────────────────
out="$(timeout 10s bash "$SUT" --binary 2>&1)"; rc=$?
check "a value-taking option with no value exits 2 instead of looping" 2 "$rc" "$out" "needs a value"

# ── #1 · AN UNMEASURED HALF INSIDE A SELECTED LEG IS ALSO rc=2 ──────────────────────────
# The contrast reproduced it: `--only enterprise-client` against a dead endpoint printed «COULD NOT
# LOOK» and exited 0, because the `--only` return sat above the partiality one. The
# licence file and the token file exist on purpose: what has to fail here is the transport,
# not the precondition.
printf 'not-a-license\n' > "$T/fake.license"
printf 'not-a-token\n' > "$T/fake.token"
out="$(OLIVARES_FAKE_DEAD_ENDPOINT="http://127.0.0.1:1" bash "$SUT" --binary "$T/olivares" --live \
	--only enterprise-client --enterprise-endpoint "http://127.0.0.1:1" --license "$T/fake.license" \
	--download-token "$T/fake.token" 2>&1)"; rc=$?
check "a selected leg with one half unmeasured exits 2, not 0" 2 "$rc" "$out" "PARTIAL"

# ── THE THIRD NEGATIVE CONTROL: A REVOKED CREDENTIAL ────────────────────────────────────
# The brief asks for three negative controls and the script had two: no entitlement means no bytes, and a
# tampered manifest is refused. «Revoked licence -> refusal» was missing, which is NOT the same as an
# invented token: a revoked credential WAS valid, and that is where the cache that does not expire,
# the registry that is not re-queried and the signature that still verifies live.
#
# That is why these cases bring a truly hostile download gate, instead of just a dead endpoint:
# it is the first time the POSITIVE half of the enterprise leg is exercised in the battery.
rm -f "$T/pinned.key"
printf 'buyer-token\n' > "$T/good.token"
printf 'refunded-token\n'  > "$T/revoked.token"
cat > "$T/gate.py" <<'GATE'
import hashlib, os, sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse, parse_qs

GOOD = os.environ["GATE_GOOD"]
REVOKED = os.environ["GATE_REVOKED"]
MODE = os.environ.get("GATE_MODE", "honest")
ARTIFACT = b"x" * 4096
MANIFEST = b'{"channel":"stable","version":"29.12"}'
# The fake client does `body="$(curl ...)"` and then `printf '%s\n' "$body" | sha256sum`, so it
# signs the body PLUS a newline. The signature is computed the same way or the verification would not match.
SIG = hashlib.sha256(MANIFEST + b"\n").hexdigest().encode()

class Gate(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def _send(self, code, body=b"", headers=()):
        self.send_response(code)
        for k, v in headers:
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if body:
            self.wfile.write(body)

    def do_GET(self):
        u = urlparse(self.path)
        if u.path.endswith("/stable/manifest.json"):
            return self._send(200, MANIFEST)
        if u.path.endswith("/stable/manifest.json.sig"):
            return self._send(200, SIG)
        token = (parse_qs(u.query).get("token") or [""])[0]
        entitled = token == GOOD or (token == REVOKED and MODE == "serves-revoked")
        if not entitled:
            return self._send(403)
        if self.headers.get("Range"):
            return self._send(206, ARTIFACT[:1024],
                              (("Content-Range", "bytes 0-1023/%d" % len(ARTIFACT)),))
        return self._send(200, ARTIFACT)

HTTPServer(("127.0.0.1", int(sys.argv[1])), Gate).serve_forever()
GATE

gate_port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
GATE_PID=""
start_gate() { # $1 = honest | serves-revoked
	GATE_GOOD="buyer-token" GATE_REVOKED="refunded-token" GATE_MODE="$1" \
		python3 "$T/gate.py" "$gate_port" >/dev/null 2>&1 &
	GATE_PID=$!
	local i=0
	while [ "$i" -lt 50 ]; do
		curl -fsS -m 2 -o /dev/null "http://127.0.0.1:${gate_port}/stable/manifest.json" 2>/dev/null && return 0
		i=$((i + 1)); sleep 0.1
	done
	return 1
}
stop_gate() { [ -n "${GATE_PID:-}" ] && kill "$GATE_PID" 2>/dev/null; GATE_PID=""; true; }
trap 'stop_gate; rm -rf "$T"' EXIT

run_client_leg() { # $@ = extra args
	bash "$SUT" --binary "$T/olivares" --live --only enterprise-client \
		--enterprise-endpoint "http://127.0.0.1:${gate_port}" \
		--license "$T/fake.license" --download-token "$T/good.token" "$@" 2>&1
}

if ! start_gate honest; then
	echo "FAIL - the fake gate did not start on port ${gate_port}: these three cases were not measured"
	fails=$((fails + 1)); cases=$((cases + 3))
else
	# POSITIVE CONTROL of the whole leg: with an honest gate and all four credentials, the enterprise
	# leg passes. Without it, the two cases below would be approved by a leg that always fails.
	out="$(run_client_leg --revoked-token "$T/revoked.token")"; rc=$?
	check "honest gate: the entire enterprise leg passes (installs, serves the buyer, rejects others)" 0 "$rc" "$out" "enterprise-client/revoked"

	# THE MUTANT: the SAME gate, changing ONE thing - it keeps serving the revoked credential.
	stop_gate
	if ! start_gate serves-revoked; then
		echo "FAIL - the mutant gate did not start: the decisive case was not measured"
		fails=$((fails + 1)); cases=$((cases + 1))
	else
		out="$(run_client_leg --revoked-token "$T/revoked.token")"; rc=$?
		check "serves-revoked mutant: serving bytes to a REVOKED entitlement is a FINDING" 1 "$rc" "$out" "enterprise-client/revoked"
	fi
	stop_gate

	# AND WITHOUT THE OPTION, IT HAS NOT BEEN MEASURED: rc=2 and named, never a green that claims a control
	# nobody exercised.
	if start_gate honest; then
		out="$(run_client_leg)"; rc=$?
		check "without --revoked-token: the unmeasured revocation control returns rc=2, not a pass" 2 "$rc" "$out" "enterprise-client/revoked"
		stop_gate
	else
		echo "FAIL - the honest gate did not restart: the missing-option case was not measured"
		fails=$((fails + 1)); cases=$((cases + 1))
	fi
fi

# ── THE HELP NAMES WHAT THE SCRIPT MEASURES, AND THAT IS CHECKED ───────────────────────
# This walker's help has been broken twice for the same reason and from opposite ends: first it
# did not name `--download-token`, without which its enterprise leg cannot come out green; then its
# cut was a LINE NUMBER (`6,52p`) and when the header grew it left out the list of legs. A
# line number ages with the file it describes, so the help now ends where the code starts
# — and this case checks it by deriving the two lists from the script itself instead of copying them.
out="$(bash "$SUT" --help 2>&1)"; rc=$?
cases=$((cases + 1))
help_missing=""
for _leg in channel-hermetic channel-live enterprise-denyclosed enterprise-gate enterprise-client; do
	grep -q -- "$_leg" <<<"$out" || help_missing="$help_missing $_leg"
done
# The options with values come out of the script's own parser: if tomorrow someone adds one and does not
# document it, this case says so without anyone maintaining a second list.
while read -r _opt; do
	grep -q -- "$_opt" <<<"$out" || help_missing="$help_missing $_opt"
done < <(grep -oE '^[[:space:]]*--[a-z-]+\) need_value' "$SUT" | grep -oE '\-\-[a-z-]+')
# ⛔ AND THE DERIVATION HAS TO RETURN SOMETHING. A `grep` that stops matching turns this case into an
# empty green: it would check zero options and say «the help names them all». It happened to me while writing it
# —the anchor was `^\t` and matched nothing—, so the absence of options is a failure, not a pass.
if [ "$(grep -cE '^[[:space:]]*--[a-z-]+\) need_value' "$SUT")" -lt 5 ]; then
	help_missing="$help_missing (option derivation did not find the parser: empty case)"
fi
if [ "$rc" -ne 0 ]; then
	echo "FAIL - --help exited with rc=$rc"; fails=$((fails + 1))
elif [ -n "$help_missing" ]; then
	echo "FAIL - help does not name:$help_missing"; fails=$((fails + 1))
else
	echo "ok   - help names the five legs and all value-taking parser options"
fi

# ── A FINDING IS NOT BURIED UNDER A LATER BLINDNESS ───────────────────────────────────
# Three transport branches of `enterprise-gate` and one of `channel-live` left the whole script with
# `exit 2`. If an earlier leg had already found something, that exit turned the run into «could not
# look» — a SOFTER verdict on something that was already measured. Here the client lies
# (accepts any channel, that is a FINDING in the hermetic leg) and in addition the enterprise endpoint is
# dead (later blindness): the verdict has to be 1, and the summary has to say both
# things.
rm -f "$T/pinned.key"
out="$(OLIVARES_FAKE_MUTANT=accept-anything bash "$SUT" --binary "$T/olivares" --live \
	--enterprise-endpoint "http://127.0.0.1:1" 2>&1)"; rc=$?
check "a finding followed by an unmeasured leg exits 1, not 2" 1 "$rc" "$out" "FINDINGS"
cases=$((cases + 1))
if grep -q "NOT measured either" <<<"$out"; then
	echo "ok   - the finding summary also declares what was not measured"
else
	echo "FAIL - rc=1 with unmeasured legs does not say so: the reader assumes everything was measured"
	fails=$((fails + 1))
fi

# ── THE THIRD ANSWER: could-not-look must not be reported as clean ──────────────────────
out="$(bash "$SUT" --binary "$T/does-not-exist" 2>&1)"; rc=$?
check "no binary is rc=2 (could not look), never 0" 2 "$rc" "$out" "COULD NOT LOOK"

out="$(bash "$SUT" --binary "$T/olivares" --only no-such-leg 2>&1)"; rc=$?
check "a run where NO leg matched is rc=2, not a green" 2 "$rc" "$out" "no leg ran"

out="$(bash "$SUT" 2>&1)"; rc=$?
check "no --binary at all is rc=2" 2 "$rc" "$out" "--binary is required"

# ── The skips must be LOUD, which is the defect this walker was written against ─────────
rm -f "$T/pinned.key"
out="$(bash "$SUT" --binary "$T/olivares" 2>&1)"; rc=$?
check "an offline run with unmeasured legs is rc=2 (could not look), NOT a green" 2 "$rc" "$out" "PARTIAL"
cases=$((cases + 1))
if grep -q "SKIPPED (not measured) · channel-live" <<<"$out"; then
	echo "ok   · the unmeasured live channel is named, not silently dropped"
else
	echo "FAIL · an unmeasured live leg was not announced"; fails=$((fails + 1))
fi

echo
if [ "$fails" -gt 0 ]; then
	echo "test-verify-business-chain: $fails of $cases cases FAILED"
	exit 1
fi
echo "test-verify-business-chain: $cases cases, all behaved (7 mutants: 5 client + 1 enterprise + 1 download gate · 3 no-fire · 6 could-not-look · 6 summary/skip · 1 help-completeness)"
exit 0
