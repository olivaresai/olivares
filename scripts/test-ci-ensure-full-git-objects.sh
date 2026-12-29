#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-ci-ensure-full-git-objects.sh — real-git regression battery for
# scripts/ci-ensure-full-git-objects.sh.

set -euo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$ROOT/scripts/ci-ensure-full-git-objects.sh"

TMP="$(mktemp -d)"
SERVER_PID=""
cleanup() {
  if [ -n "$SERVER_PID" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

PASS=0
FAIL=0

pass() {
  PASS=$((PASS + 1))
  echo "PASS: $1"
}

fail() {
  FAIL=$((FAIL + 1))
  echo "FAIL: $1" >&2
}

git_clean() {
  git -c user.name=Test -c user.email=test@example.invalid -c commit.gpgsign=false "$@"
}

# Build a small source repository and bare origin with partial-clone support.
SRC="$TMP/src"
mkdir -p "$SRC"
git_clean -C "$SRC" init -q -b main
printf 'line1\n' > "$SRC/file.txt"
git_clean -C "$SRC" add file.txt
git_clean -C "$SRC" commit -qm 'base-1'
C1="$(git -C "$SRC" rev-parse HEAD)"

printf 'line2\n' > "$SRC/file.txt"
git_clean -C "$SRC" commit -qam 'base-2'
C2="$(git -C "$SRC" rev-parse HEAD)"

git_clean -C "$SRC" checkout -qb feature
printf 'feat1\n' > "$SRC/file.txt"
printf 'extra1\n' > "$SRC/extra.txt"
git_clean -C "$SRC" add file.txt extra.txt
git_clean -C "$SRC" commit -qm 'feat-1'

printf 'feat2\n' > "$SRC/file.txt"
printf 'extra2\n' > "$SRC/extra.txt"
git_clean -C "$SRC" commit -qam 'feat-2'
F2="$(git -C "$SRC" rev-parse HEAD)"

BARE="$TMP/origin.git"
git clone -q --bare "$SRC" "$BARE"
git -C "$BARE" config uploadpack.allowfilter true
git -C "$BARE" config uploadpack.allowanysha1inwant true
# Also expose a PR-only commit that is NOT under refs/heads/* (simulates a fork PR).
git -C "$BARE" symbolic-ref HEAD refs/heads/main
git -C "$BARE" update-ref refs/pull/99/head "$F2"
git -C "$BARE" branch -D feature >/dev/null

GONE="file://$TMP/does-not-exist.git"

# Case 1: Healthy full clone hits fast path without needing the remote.
WS1="$TMP/ws1"
git clone -q "file://$BARE" "$WS1"
git -C "$WS1" fetch -q origin "$F2"
git -C "$WS1" remote set-url origin "$GONE"
if out="$(cd "$WS1" && OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)" \
  && grep -q "verified complete" <<<"$out"; then
  pass "healthy full clone verifies without remote access"
else
  fail "healthy full clone failed: ${out:-}"
fi

# Case 2: Replay sparse-checkout (--filter=blob:none --depth=1) followed by plain
# actions/checkout (fetch-depth: 0, no filter) on a kept runner workspace.
WS2="$TMP/ws2"
mkdir -p "$WS2"
git -C "$WS2" init -q
git -C "$WS2" remote add origin "file://$BARE"
# Earlier sparse checkout writes remote.origin.promisor=true and partialclonefilter=blob:none.
git -C "$WS2" -c protocol.version=2 fetch -q --no-tags --prune --no-recurse-submodules \
  --filter=blob:none --depth=1 origin "+${C1}:refs/remotes/origin/main"
# Next job runs plain actions/checkout with fetch-depth: 0 (no --filter, no --refetch).
git -C "$WS2" -c protocol.version=2 fetch -q --no-tags --prune --no-recurse-submodules \
  --unshallow origin "+refs/heads/*:refs/remotes/origin/*" "+${F2}:refs/remotes/pull/99/head"
git -C "$WS2" checkout -q --force refs/remotes/pull/99/head

# Confirm the failure mode before repair: with origin unreachable, git log -p fails.
git -C "$WS2" remote set-url origin "$GONE"
if git -C "$WS2" log -p "$C2..$F2" >/dev/null 2>&1; then
  fail "expected poisoned blob:none workspace to fail git log -p before repair"
else
  pass "poisoned blob:none workspace reproduces missing-blob failure before repair"
fi

# Restore origin and repair via script.
git -C "$WS2" remote set-url origin "file://$BARE"
if out="$(cd "$WS2" && OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)" \
  && grep -q "cleared partial-clone promisor state" <<<"$out"; then
  git -C "$WS2" remote set-url origin "$GONE"
  if git -C "$WS2" log -p "$C2..$F2" >/dev/null 2>&1 \
    && git -C "$WS2" fsck --connectivity-only >/dev/null 2>&1 \
    && ! git -C "$WS2" config --local --get-all remote.origin.promisor >/dev/null 2>&1 \
    && ! git -C "$WS2" config --local --get-all remote.origin.partialclonefilter >/dev/null 2>&1 \
    && ! git -C "$WS2" config --local --get-all extensions.partialclone >/dev/null 2>&1 \
    && ! git -C "$WS2" config --local --get-regexp 'extraheader' >/dev/null 2>&1; then
    pass "blob:none workspace with PR-only ref is repaired, de-promisored, and readable offline"
  else
    fail "blob:none workspace repair left promisor state or unreadable history"
  fi
else
  fail "blob:none workspace repair failed: ${out:-}"
fi

# Case 3: Single-commit range where BASE's blob is missing (HEAD's blob is present).
WS3="$TMP/ws3"
mkdir -p "$WS3"
git -C "$WS3" init -q
git -C "$WS3" remote add origin "file://$BARE"
git -C "$WS3" -c protocol.version=2 fetch -q --no-tags --filter=blob:none --depth=1 \
  origin "+${C2}:refs/remotes/origin/main"
git -C "$WS3" -c protocol.version=2 fetch -q --no-tags --unshallow \
  origin "+refs/heads/*:refs/remotes/origin/*"
git -C "$WS3" checkout -q --force refs/remotes/origin/main
if out="$(cd "$WS3" && OLIVARES_SECRETS_RANGE="$C1..$C2" bash "$SCRIPT" 2>&1)" \
  && git -C "$WS3" remote set-url origin "$GONE" \
  && git -C "$WS3" log -p "$C1..$C2" >/dev/null 2>&1; then
  pass "single-commit range repairs missing base blob needed for diff"
else
  fail "single-commit range repair failed: ${out:-}"
fi

# Case 4: Shallow + tree:0 partial clone in full-HEAD mode (secrets-weekly mode).
WS4="$TMP/ws4"
mkdir -p "$WS4"
git -C "$WS4" init -q
git -C "$WS4" remote add origin "file://$BARE"
git -C "$WS4" -c protocol.version=2 fetch -q --no-tags --filter=tree:0 --depth=1 \
  origin "+${C2}:refs/remotes/origin/main"
git -C "$WS4" checkout -q --force refs/remotes/origin/main
if out="$(cd "$WS4" && bash "$SCRIPT" 2>&1)" \
  && grep -q "cleared partial-clone promisor state" <<<"$out" \
  && git -C "$WS4" remote set-url origin "$GONE" \
  && git -C "$WS4" log -p HEAD >/dev/null 2>&1 \
  && [ ! -f "$WS4/.git/shallow" ]; then
  pass "shallow tree:0 workspace unshallows, refetches, and reads full HEAD history offline"
else
  fail "shallow tree:0 full-HEAD repair failed: ${out:-}"
fi

# Case 4b: Shallow + blob:none workspace where OLIVARES_SECRETS_RANGE base is outside depth=1.
WS4B="$TMP/ws4b"
mkdir -p "$WS4B"
git -C "$WS4B" init -q
git -C "$WS4B" remote add origin "file://$BARE"
git -C "$WS4B" -c protocol.version=2 fetch -q --no-tags --filter=blob:none --depth=1 \
  origin "+${C2}:refs/remotes/origin/main"
git -C "$WS4B" checkout -q --force refs/remotes/origin/main
if out="$(cd "$WS4B" && OLIVARES_SECRETS_RANGE="$C1..$C2" bash "$SCRIPT" 2>&1)" \
  && grep -q "cleared partial-clone promisor state" <<<"$out" \
  && git -C "$WS4B" remote set-url origin "$GONE" \
  && git -C "$WS4B" log -p "$C1..$C2" >/dev/null 2>&1 \
  && [ ! -f "$WS4B/.git/shallow" ]; then
  pass "shallow blob:none workspace resolves missing range base after unshallow and reads offline"
else
  fail "shallow blob:none range repair failed: ${out:-}"
fi

# Case 4c: OLIVARES_ALLOW_SHALLOW=1 (go-plan depth-2 mode) stays fast and shallow on a healthy
# non-promisor depth-2 clone, without contacting the remote.
WS4C="$TMP/ws4c"
git clone -q --depth=2 "file://$BARE" "$WS4C"
git -C "$WS4C" remote set-url origin "$GONE"
if out="$(cd "$WS4C" && OLIVARES_ALLOW_SHALLOW=1 OLIVARES_SECRETS_RANGE="$C1..$C2" bash "$SCRIPT" 2>&1)" \
  && grep -q "verified complete" <<<"$out" \
  && [ -f "$WS4C/.git/shallow" ]; then
  pass "OLIVARES_ALLOW_SHALLOW=1 verifies healthy shallow depth-2 clone offline without unshallowing"
else
  fail "OLIVARES_ALLOW_SHALLOW=1 fast path failed: ${out:-}"
fi

# Case 5: A kept workspace where objects are missing only behind an old reflog entry (a force-pushed
# branch's old tip, which the remote no longer has) and behind a ref that no branch fetch covers (an
# earlier pull request's merge ref). Neither may keep the repository a partial clone: in one,
# `git log --remerge-diff` (the secrets scan) asks the remote for conflicts it computed itself, and
# the scan fails although no object of its range is missing.
BARE_FP="$TMP/origin-fp.git"
SRC_FP="$TMP/src-fp"
cp -a "$SRC" "$SRC_FP"
git_clean -C "$SRC_FP" checkout -q main
git_clean -C "$SRC_FP" checkout -qb earlier-pull
printf 'earlier pull request\n' > "$SRC_FP/pull.txt"
git_clean -C "$SRC_FP" add pull.txt
git_clean -C "$SRC_FP" commit -qm 'earlier pull request'
PULL="$(git -C "$SRC_FP" rev-parse HEAD)"
git_clean -C "$SRC_FP" checkout -q main
git_clean -C "$SRC_FP" checkout -qb fp-branch
printf 'force-pushed-old-only-in-reflog\n' > "$SRC_FP/fp.txt"
git_clean -C "$SRC_FP" add fp.txt
git_clean -C "$SRC_FP" commit -qm 'fp-old'
OLD_TIP="$(git -C "$SRC_FP" rev-parse HEAD)"
git clone -q --bare "$SRC_FP" "$BARE_FP"
git -C "$BARE_FP" config uploadpack.allowfilter true
git -C "$BARE_FP" config uploadpack.allowanysha1inwant true
git -C "$BARE_FP" symbolic-ref HEAD refs/heads/main
git -C "$BARE_FP" update-ref refs/pull/7/merge "$PULL"
git -C "$BARE_FP" branch -D earlier-pull >/dev/null

WS_FP="$TMP/ws-fp"
git clone -q --filter=blob:none "file://$BARE_FP" "$WS_FP"
git -C "$WS_FP" fetch -q origin +refs/pull/7/merge:refs/remotes/pull/7/merge
# Force-push fp-branch on origin to an unrelated commit and drop the old tip there, so its blob is named only
# by WS_FP's reflog and cannot be fetched.
git_clean -C "$SRC_FP" reset -q --hard main
printf 'force-pushed-new\n' > "$SRC_FP/fp.txt"
git_clean -C "$SRC_FP" add fp.txt
git_clean -C "$SRC_FP" commit -qm 'fp-new'
git -C "$SRC_FP" push -q --force "file://$BARE_FP" fp-branch:fp-branch
git -C "$BARE_FP" reflog expire --expire=all --all
git -C "$BARE_FP" gc -q --prune=now
git -C "$WS_FP" fetch -q origin

if git -C "$BARE_FP" cat-file -e "$OLD_TIP" 2>/dev/null \
  || ! git -C "$WS_FP" rev-list --objects --missing=print --reflog | grep -q '^?' \
  || ! git -C "$WS_FP" rev-list --objects --missing=print refs/remotes/pull/7/merge --not origin/main | grep -q '^?'; then
  fail "the kept partial workspace was not reproduced"
elif out="$(cd "$WS_FP" && OLIVARES_SECRETS_RANGE="$C1..$C2" bash "$SCRIPT" 2>&1)" \
  && ! git -C "$WS_FP" config --local --get-regexp '^(remote\.origin\.(promisor|partialclonefilter)|extensions\.partialclone)$' >/dev/null 2>&1 \
  && git -C "$WS_FP" fsck >/dev/null 2>&1 \
  && git -C "$WS_FP" gc -q >/dev/null 2>&1; then
  git -C "$WS_FP" remote set-url origin "$GONE"
  if git -C "$WS_FP" log -p "$C1..$C2" >/dev/null 2>&1 \
    && [ "$(git -C "$WS_FP" show refs/remotes/pull/7/merge:pull.txt 2>/dev/null)" = 'earlier pull request' ] \
    && again="$(cd "$WS_FP" && OLIVARES_SECRETS_RANGE="$C1..$C2" bash "$SCRIPT" 2>&1)" \
    && grep -q 'verified complete' <<<"$again"; then
    pass "an old reflog and an earlier pull request's ref keep no workspace partial; the next job fetches nothing"
  else
    fail "the repaired workspace is not readable offline: ${again:-}"
  fi
else
  fail "a kept workspace stayed a partial clone: ${out:-}"
fi

# Case 6: Real HTTP Basic Auth path against a throwaway local git http-backend server (B2 + B3 + R3).
# Verifies:
#   - userinfo URLs, non-127.0.0.1 HTTP URLs, HTTP without OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1,
#     and foreign HTTPS hosts are refused with zero requests sent to the listener;
#   - with OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 on http://127.0.0.1:<port>/origin.git,
#     GIT_CONFIG_COUNT authenticates the refetch with zero token/base64/AUTHORIZATION in any
#     process argv (env/git PATH shims), under .git/, or in stdout/stderr.
HTTP_BACKEND="$(git --exec-path)/git-http-backend"
if [ ! -x "$HTTP_BACKEND" ]; then
  fail "git-http-backend not executable at $HTTP_BACKEND"
else
  TEST_TOKEN="ci-test-ephemeral-token-9f8e7d6c5b4a"
  TEST_TOKEN_B64="$(printf 'x-access-token:%s' "$TEST_TOKEN" | base64 | tr -d '\r\n')"
  PORT_FILE="$TMP/http-port.txt"
  REQ_LOG="$TMP/http-requests.log"
  : > "$REQ_LOG"
  python3 - "$TMP" "$HTTP_BACKEND" "$TEST_TOKEN_B64" "$PORT_FILE" "$REQ_LOG" <<'PY' &
import http.server
import os
import subprocess
import sys

project_root, backend, want_b64, port_file, req_log = sys.argv[1:6]
want_auth = f"Basic {want_b64}"

class GitAuthHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, format, *args):
        pass

    def _handle(self):
        auth = self.headers.get("Authorization", "")
        with open(req_log, "a", encoding="utf-8") as logf:
            logf.write(f"{self.command} {self.path} auth={'present' if auth else 'none'}\n")
        if auth.lower() != want_auth.lower():
            self.send_response(401)
            self.send_header("WWW-Authenticate", 'Basic realm="git-test"')
            self.end_headers()
            return
        path, _, query = self.path.partition("?")
        clen = int(self.headers.get("Content-Length", "0") or "0")
        body = self.rfile.read(clen) if clen else b""
        env = os.environ.copy()
        env.update({
            "GIT_PROJECT_ROOT": project_root,
            "GIT_HTTP_EXPORT_ALL": "1",
            "PATH_INFO": path,
            "QUERY_STRING": query,
            "REQUEST_METHOD": self.command,
            "CONTENT_TYPE": self.headers.get("Content-Type", ""),
            "CONTENT_LENGTH": str(len(body)),
            "REMOTE_USER": "x-access-token",
        })
        if self.headers.get("Git-Protocol"):
            env["HTTP_GIT_PROTOCOL"] = self.headers["Git-Protocol"]
        proc = subprocess.run([backend], input=body, capture_output=True, env=env)
        raw = proc.stdout
        sep = b"\r\n\r\n" if b"\r\n\r\n" in raw else b"\n\n"
        head, _, payload = raw.partition(sep)
        status = 200
        headers = []
        for line in head.decode("iso-8859-1").splitlines():
            if line.lower().startswith("status:"):
                status = int(line.split(":", 1)[1].strip().split()[0])
            elif ":" in line:
                k, v = line.split(":", 1)
                headers.append((k.strip(), v.strip()))
        self.send_response(status)
        for k, v in headers:
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(payload)

    do_GET = _handle
    do_POST = _handle

srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), GitAuthHandler)
with open(port_file, "w", encoding="utf-8") as fh:
    fh.write(str(srv.server_address[1]))
srv.serve_forever()
PY
  SERVER_PID=$!
  for _ in $(seq 1 50); do
    [ -s "$PORT_FILE" ] && break
    sleep 0.05
  done
  HTTP_PORT="$(cat "$PORT_FILE")"
  HTTP_URL="http://127.0.0.1:${HTTP_PORT}/origin.git"

  WS_HTTP="$TMP/ws-http"
  mkdir -p "$WS_HTTP"
  git -C "$WS_HTTP" init -q
  git -C "$WS_HTTP" remote add origin "file://$BARE"
  git -C "$WS_HTTP" -c protocol.version=2 fetch -q --no-tags --filter=blob:none \
    origin "+refs/heads/*:refs/remotes/origin/*" "+${F2}:refs/remotes/pull/99/head"
  git -C "$WS_HTTP" checkout -q --force refs/remotes/pull/99/head

  # B3 negative 1: userinfo spoof URL must exit 2 and send zero requests even with test switch on.
  : > "$REQ_LOG"
  git -C "$WS_HTTP" remote set-url origin "http://127.0.0.1:x@localhost:${HTTP_PORT}/origin.git"
  set +e
  out="$(cd "$WS_HTTP" && OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 GITHUB_TOKEN="$TEST_TOKEN" OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" = 2 ] && grep -q "userinfo" <<<"$out" && [ ! -s "$REQ_LOG" ]; then
    pass "B3: userinfo URL is refused (exit 2) with zero requests sent to listener"
  else
    fail "B3 userinfo URL check failed: rc=$rc reqs=$(wc -l < "$REQ_LOG") out=${out:-}"
  fi

  # B3 negative 2: plain HTTP without OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 must exit 2 and send zero requests.
  : > "$REQ_LOG"
  git -C "$WS_HTTP" remote set-url origin "$HTTP_URL"
  set +e
  out="$(cd "$WS_HTTP" && env -u OLIVARES_TEST_ALLOW_LOOPBACK_HTTP GITHUB_TOKEN="$TEST_TOKEN" OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" = 2 ] && grep -q "OLIVARES_TEST_ALLOW_LOOPBACK_HTTP" <<<"$out" && [ ! -s "$REQ_LOG" ]; then
    pass "B3: plain HTTP without test switch is refused (exit 2) with zero requests sent"
  else
    fail "B3 HTTP-without-switch check failed: rc=$rc reqs=$(wc -l < "$REQ_LOG") out=${out:-}"
  fi

  # B3 negative 3: non-127.0.0.1 HTTP host (localhost) must exit 2 even with test switch on, zero requests sent.
  : > "$REQ_LOG"
  git -C "$WS_HTTP" remote set-url origin "http://localhost:${HTTP_PORT}/origin.git"
  set +e
  out="$(cd "$WS_HTTP" && OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 GITHUB_TOKEN="$TEST_TOKEN" OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" = 2 ] && grep -q "127.0.0.1" <<<"$out" && [ ! -s "$REQ_LOG" ]; then
    pass "B3: non-127.0.0.1 HTTP host is refused (exit 2) with zero requests sent"
  else
    fail "B3 non-127.0.0.1 HTTP host check failed: rc=$rc reqs=$(wc -l < "$REQ_LOG") out=${out:-}"
  fi

  # B3 negative 4: HTTPS host not matching GITHUB_SERVER_URL must exit 2 without fetching.
  git -C "$WS_HTTP" remote set-url origin "https://evil.example.invalid/org/repo.git"
  set +e
  out="$(cd "$WS_HTTP" && GITHUB_SERVER_URL="https://github.com" GITHUB_TOKEN="$TEST_TOKEN" OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" = 2 ] && grep -q "unexpected host" <<<"$out"; then
    pass "B3: HTTPS host mismatch against GITHUB_SERVER_URL is refused (exit 2)"
  else
    fail "B3 foreign HTTPS host check failed: rc=$rc out=${out:-}"
  fi

  # Now point to strict loopback URL and verify unauthenticated promisor fetch fails.
  git -C "$WS_HTTP" remote set-url origin "$HTTP_URL"
  if GIT_TERMINAL_PROMPT=0 git -C "$WS_HTTP" log -p "$C2..$F2" >/dev/null 2>&1; then
    fail "expected unauthenticated HTTP promisor fetch to fail before repair"
  else
    pass "auth-protected local git-http-backend rejects unauthenticated promisor fetch"
  fi

  # R13: a configured credential.helper must never be invoked (or see GIT_CONFIG_VALUE_0) on 401.
  CRED_HELPER="$TMP/cred-helper.sh"
  CRED_LOG="$TMP/cred-helper.log"
  : > "$CRED_LOG"
  cat > "$CRED_HELPER" <<EOF
#!/usr/bin/env bash
printf 'CALLED args=%s auth_env=%s\n' "\$*" "\${GIT_CONFIG_VALUE_0:-unset}" >> "$CRED_LOG"
EOF
  chmod +x "$CRED_HELPER"
  git -C "$WS_HTTP" config --local credential.helper "$CRED_HELPER"
  set +e
  out="$(cd "$WS_HTTP" && OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 GITHUB_TOKEN="wrong-token-triggers-401" OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)"
  rc=$?
  set -e
  git -C "$WS_HTTP" config --local --unset-all credential.helper || true
  if [ "$rc" = 2 ] && [ ! -s "$CRED_LOG" ]; then
    pass "R13: configured credential.helper is disabled on fetch and never sees auth header env on 401"
  else
    fail "R13 credential.helper check failed: rc=$rc log=$(cat "$CRED_LOG") out=${out:-}"
  fi

  # B2 + R3: PATH shims for `env` and `git` record every argv invocation; verify token/base64/AUTHORIZATION
  # never appear in any argv, under .git/, or in stdout/stderr.
  SHIM_DIR="$TMP/shim-bin"
  ARGV_LOG="$TMP/argv.log"
  mkdir -p "$SHIM_DIR"
  : > "$ARGV_LOG"
  REAL_ENV="$(command -v env)"
  REAL_GIT="$(command -v git)"
  cat > "$SHIM_DIR/env" <<EOF
#!/usr/bin/env bash
printf 'ENV_ARGV: %s\n' "\$*" >> "$ARGV_LOG"
exec "$REAL_ENV" "\$@"
EOF
  cat > "$SHIM_DIR/git" <<EOF
#!/usr/bin/env bash
printf 'GIT_ARGV: %s\n' "\$*" >> "$ARGV_LOG"
exec "$REAL_GIT" "\$@"
EOF
  chmod +x "$SHIM_DIR/env" "$SHIM_DIR/git"

  if out="$(cd "$WS_HTTP" && PATH="$SHIM_DIR:$PATH" OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 GITHUB_TOKEN="$TEST_TOKEN" OLIVARES_SECRETS_RANGE="$C2..$F2" bash "$SCRIPT" 2>&1)" \
    && grep -q "cleared partial-clone promisor state" <<<"$out" \
    && grep -q "GIT_ARGV: .*fetch" "$ARGV_LOG" \
    && ! grep -qF "$TEST_TOKEN" "$ARGV_LOG" \
    && ! grep -qF "$TEST_TOKEN_B64" "$ARGV_LOG" \
    && ! grep -qi "AUTHORIZATION" "$ARGV_LOG" \
    && ! grep -qF "$TEST_TOKEN" <<<"$out" \
    && ! grep -qF "$TEST_TOKEN_B64" <<<"$out" \
    && ! grep -rqF "$TEST_TOKEN" "$WS_HTTP/.git" \
    && ! grep -rqF "$TEST_TOKEN_B64" "$WS_HTTP/.git" \
    && ! grep -rq "extraheader" "$WS_HTTP/.git"; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
    SERVER_PID=""
    if git -C "$WS_HTTP" log -p "$C2..$F2" >/dev/null 2>&1 \
      && git -C "$WS_HTTP" fsck >/dev/null 2>&1; then
      pass "B2 + R3: HTTP Basic Auth refetch succeeds with zero token/AUTHORIZATION in argv, .git, or output"
    else
      fail "repaired HTTP workspace failed offline git log -p or fsck after server shutdown"
    fi
  else
    fail "B2 + R3 HTTP Basic Auth refetch failed or leaked token: out=${out:-} argv=$(cat "$ARGV_LOG")"
  fi
fi

# Case 7: Fail closed when HTTPS remote needs repair and GITHUB_TOKEN is unset.
WS5="$TMP/ws5"
mkdir -p "$WS5"
git -C "$WS5" init -q
git -C "$WS5" remote add origin "file://$BARE"
git -C "$WS5" -c protocol.version=2 fetch -q --no-tags --filter=blob:none \
  origin "+refs/heads/*:refs/remotes/origin/*"
git -C "$WS5" checkout -q --force refs/remotes/origin/main
git -C "$WS5" remote set-url origin "https://github.com/example/private-repo.git"
set +e
out="$(cd "$WS5" && env -u GITHUB_TOKEN OLIVARES_SECRETS_RANGE="$C1..$C2" bash "$SCRIPT" 2>&1)"
rc=$?
set -e
if [ "$rc" = 2 ] && grep -q "GITHUB_TOKEN is unset" <<<"$out"; then
  pass "HTTPS promisor workspace without GITHUB_TOKEN fails closed (exit 2)"
else
  fail "expected exit 2 for unset GITHUB_TOKEN on HTTPS remote; got rc=$rc out=${out:-}"
fi

# Case 8: Fail closed on malformed OLIVARES_SECRETS_RANGE.
set +e
out="$(cd "$WS1" && OLIVARES_SECRETS_RANGE="not-a-range" bash "$SCRIPT" 2>&1)"
rc=$?
set -e
if [ "$rc" = 2 ] && grep -q "malformed OLIVARES_SECRETS_RANGE" <<<"$out"; then
  pass "malformed OLIVARES_SECRETS_RANGE fails closed (exit 2)"
else
  fail "expected exit 2 for malformed range; got rc=$rc out=${out:-}"
fi

echo "test-ci-ensure-full-git-objects: $PASS passed, $FAIL failed"
[ "$FAIL" = 0 ]
