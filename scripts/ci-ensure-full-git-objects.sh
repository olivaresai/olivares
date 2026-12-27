#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# ci-ensure-full-git-objects.sh — guarantee that every git object needed to scan a commit
# range (or full HEAD history) is locally present, and clear any partial-clone promisor state
# left in a kept self-hosted runner workspace.
#
# Why this exists:
#   A self-hosted runner keeps its repository directory between jobs. If an earlier job ran a
#   filtered or sparse checkout at the workspace root, git wrote remote.<remote>.promisor=true
#   and remote.<remote>.partialclonefilter=<filter> into .git/config. Later plain checkouts
#   with `fetch-depth: 0` and `persist-credentials: false` obey that saved filter and skip
#   non-HEAD blobs, then strip credentials. History scanners and base-diff checks (such as
#   gitleaks via scripts/check-secrets.sh or export-public.sh --added-lines) then fail on
#   intermediate commit diffs with a promisor fetch error.
#
#   Unsetting partialclonefilter before actions/checkout is not sufficient by itself because
#   actions/checkout runs plain `git fetch` (never `--refetch`), so commits already in the
#   object store keep their missing blobs. Completing the repository requires `--no-filter`
#   and `--refetch` while an auth token is transiently available, without persisting
#   credentials to .git/config, disk, or process argv.
#
# Inputs (environment):
#   OLIVARES_SECRETS_RANGE           Optional git revision range (`BASE..HEAD` or `BASE...HEAD`).
#                                    When set, both endpoints and their reachable histories are
#                                    verified (diffing the first commit of `BASE..HEAD` needs
#                                    BASE's blobs). When unset, `HEAD` and its full history are
#                                    verified.
#   OLIVARES_ALLOW_SHALLOW           Optional (`1`). For depth-2 base-diff jobs (such as
#                                    `HEAD^1..HEAD`), allow a healthy non-promisor shallow clone
#                                    to pass the fast path without unshallowing when both target
#                                    commits and all of their local objects are present. Never
#                                    set for full-history scans.
#   GITHUB_TOKEN                     Optional token used only via exported subshell environment
#                                    variables (GIT_CONFIG_COUNT/KEY_0/VALUE_0; never in argv,
#                                    never written to disk or printed) when an HTTPS remote
#                                    matching GITHUB_SERVER_URL needs a refetch.
#   GITHUB_SERVER_URL                Expected HTTPS GitHub server URL (default: https://github.com).
#   OLIVARES_TEST_ALLOW_LOOPBACK_HTTP Test-only switch (`1`); forbidden in workflows by policy.
#                                    Allows http://127.0.0.1:<digits>/... in the self-test battery.
#   OLIVARES_GIT_REMOTE              Remote name (default: origin).

set -euo pipefail

remote="${OLIVARES_GIT_REMOTE:-origin}"
range="${OLIVARES_SECRETS_RANGE:-}"
allow_shallow=0
if [ "${OLIVARES_ALLOW_SHALLOW:-0}" = "1" ]; then
  allow_shallow=1
fi

die() {
  echo "ci-ensure-full-git-objects: $*" >&2
  exit 2
}

git_dir="$(git rev-parse --git-dir 2>/dev/null)" || die "not inside a git repository"
git_common_dir="$(git rev-parse --git-common-dir 2>/dev/null)" || die "cannot determine git common directory"

base_ref=""
head_ref=""
if [ -n "$range" ]; then
  case "$range" in
    *..*)
      base_ref="${range%%..*}"
      head_ref="${range##*..}"
      ;;
    *)
      die "malformed OLIVARES_SECRETS_RANGE (expected BASE..HEAD)"
      ;;
  esac
  if [ -z "$base_ref" ] || [ -z "$head_ref" ]; then
    die "empty endpoint in OLIVARES_SECRETS_RANGE"
  fi
fi

targets=()
try_resolve_targets() {
  targets=()
  if [ -n "$range" ]; then
    base_sha="$(git rev-parse --verify "${base_ref}^{commit}" 2>/dev/null)" || return 1
    head_sha="$(git rev-parse --verify "${head_ref}^{commit}" 2>/dev/null)" || return 1
    targets=("$base_sha")
    if [ "$head_sha" != "$base_sha" ]; then
      targets+=("$head_sha")
    fi
  else
    head_sha="$(git rev-parse --verify 'HEAD^{commit}' 2>/dev/null)" || return 1
    targets=("$head_sha")
  fi
  return 0
}

resolve_targets() {
  if ! try_resolve_targets; then
    if [ -n "$range" ]; then
      die "cannot resolve OLIVARES_SECRETS_RANGE endpoints: ${base_ref}..${head_ref}"
    fi
    die "cannot resolve HEAD commit"
  fi
}

count_missing() {
  local n
  n="$(git rev-list --objects --missing=print "$@" | awk '/^\?/ { c++ } END { print c + 0 }')" || return 2
  printf '%s\n' "$n"
}

has_promisor_state() {
  if git config --local --get-all "remote.${remote}.promisor" 2>/dev/null | grep -qx 'true'; then
    return 0
  fi
  if git config --local --get-all "remote.${remote}.partialclonefilter" 2>/dev/null | grep -q .; then
    return 0
  fi
  if git config --local --get-all extensions.partialclone 2>/dev/null | grep -q .; then
    return 0
  fi
  shopt -s nullglob
  local promisor_files=("${git_common_dir}/objects/pack/"*.promisor)
  shopt -u nullglob
  [ "${#promisor_files[@]}" -gt 0 ]
}

is_promisor=0
if has_promisor_state; then
  is_promisor=1
fi

is_shallow=0
if [ -f "${git_dir}/shallow" ] || [ -f "${git_common_dir}/shallow" ]; then
  is_shallow=1
fi

missing_count="unknown"
if [ "$is_shallow" = 0 ]; then
  resolve_targets
  missing_count="$(count_missing "${targets[@]}")" || die "git rev-list failed while checking local object completeness"
elif [ "$allow_shallow" = 1 ]; then
  if try_resolve_targets; then
    missing_count="$(count_missing "${targets[@]}")" || die "git rev-list failed while checking local object completeness"
  fi
fi

if [ "$is_promisor" = 0 ] && [ "$missing_count" = 0 ] && { [ "$is_shallow" = 0 ] || [ "$allow_shallow" = 1 ]; }; then
  echo "ci-ensure-full-git-objects: verified complete (${#targets[@]} target rev(s), 0 missing objects, not a partial clone)"
  exit 0
fi

echo "ci-ensure-full-git-objects: incomplete or partial-clone workspace detected (promisor=${is_promisor}, shallow=${is_shallow}, missing=${missing_count}); refetching without filter"

remote_url="$(git config --local --get "remote.${remote}.url" 2>/dev/null || true)"
[ -n "$remote_url" ] || die "remote ${remote} has no configured URL"

# Validate remote URL strictly before sending GITHUB_TOKEN.
# - Local file:// and filesystem paths need no token.
# - Any HTTP(S) URL with userinfo (`@` in authority) is refused.
# - Production HTTPS remotes must match the host of GITHUB_SERVER_URL (default: github.com).
# - Plain HTTP is allowed only for strict loopback `http://127.0.0.1:<digits>/...` when the
#   test-only switch OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1 is set (refused in workflows by policy).
auth_config_key=""
auth_config_val=""

parsed_authority=""
parsed_host=""
parsed_port=""

parse_http_authority() {
  local raw="$1"
  local rest="${raw#*://}"
  local authority="${rest%%[/?#]*}"
  case "$authority" in
    *@*)
      die "refusing URL containing userinfo"
      ;;
  esac
  [ -n "$authority" ] || die "empty host in URL"
  local host port=""
  if [[ "$authority" == *:* ]]; then
    host="${authority%%:*}"
    port="${authority#*:}"
    [[ "$port" =~ ^[0-9]+$ ]] || die "invalid port in URL"
  else
    host="$authority"
  fi
  [ -n "$host" ] || die "empty host in URL"
  parsed_authority="$authority"
  parsed_host="$host"
  parsed_port="$port"
}

case "$remote_url" in
  file://*|/*)
    # Local filesystem remote (unit tests): no HTTP token needed.
    ;;
  https://*)
    [[ "$remote_url" == https://*/* ]] || die "malformed HTTPS remote ${remote} URL (missing path)"
    parse_http_authority "$remote_url"
    url_authority="$parsed_authority"
    url_host="$parsed_host"

    server_url="${GITHUB_SERVER_URL:-https://github.com}"
    case "$server_url" in
      https://*) ;;
      *) die "GITHUB_SERVER_URL must use https://" ;;
    esac
    parse_http_authority "$server_url"
    expected_authority="$parsed_authority"
    expected_host="$parsed_host"

    url_host_lc="${url_host,,}"
    expected_host_lc="${expected_host,,}"
    url_auth_lc="${url_authority,,}"
    expected_auth_lc="${expected_authority,,}"
    if [ "$url_host_lc" != "$expected_host_lc" ] || [ "$url_auth_lc" != "$expected_auth_lc" ]; then
      die "refusing to send GITHUB_TOKEN to unexpected host '${url_authority}' (expected '${expected_authority}')"
    fi
    if [ -z "${GITHUB_TOKEN:-}" ]; then
      die "remote ${remote} uses HTTPS and repository needs object completion, but GITHUB_TOKEN is unset"
    fi
    basic_auth="$(printf 'x-access-token:%s' "$GITHUB_TOKEN" | base64 | tr -d '\r\n')"
    auth_config_key="http.https://${url_authority}/.extraheader"
    auth_config_val="AUTHORIZATION: basic ${basic_auth}"
    ;;
  http://*)
    [[ "$remote_url" == http://*/* ]] || die "malformed HTTP remote ${remote} URL (missing path)"
    parse_http_authority "$remote_url"
    url_host="$parsed_host"
    url_port="$parsed_port"
    if [ "${OLIVARES_TEST_ALLOW_LOOPBACK_HTTP:-0}" != "1" ]; then
      die "refusing plain HTTP remote ${remote} URL (loopback HTTP requires OLIVARES_TEST_ALLOW_LOOPBACK_HTTP=1)"
    fi
    if [ "$url_host" != "127.0.0.1" ] || [ -z "$url_port" ]; then
      die "refusing plain HTTP remote ${remote} URL: only strict http://127.0.0.1:<port>/... is permitted in test mode"
    fi
    if [ -z "${GITHUB_TOKEN:-}" ]; then
      die "remote ${remote} uses HTTP and repository needs object completion, but GITHUB_TOKEN is unset"
    fi
    basic_auth="$(printf 'x-access-token:%s' "$GITHUB_TOKEN" | base64 | tr -d '\r\n')"
    auth_config_key="http.http://127.0.0.1:${url_port}/.extraheader"
    auth_config_val="AUTHORIZATION: basic ${basic_auth}"
    ;;
  *)
    die "unsupported remote ${remote} URL scheme for authenticated refetch"
    ;;
esac

# Pass auth config only via exported environment variables in a bash subshell so the token
# never appears on any process's argv (/proc/<pid>/cmdline) and never touches .git/config.
# Disable hooks and credential helpers so neither can inherit the auth header env.
fetch_config=()
run_git_fetch() {
  (
    export GIT_TERMINAL_PROMPT=0
    if [ -n "$auth_config_key" ]; then
      export GIT_CONFIG_COUNT=1
      export GIT_CONFIG_KEY_0="$auth_config_key"
      export GIT_CONFIG_VALUE_0="$auth_config_val"
    fi
    exec git -c protocol.version=2 -c core.hooksPath=/dev/null -c credential.helper= "${fetch_config[@]}" fetch "$@"
  )
}

# Remove any persisted partial-clone filter before refetching so git does not re-apply it.
git config --local --unset-all "remote.${remote}.partialclonefilter" 2>/dev/null || true

# Separate --unshallow from --refetch: on git 2.39/2.43 combining them can leave objects
# promised for already-present tips. Pass --no-auto-maintenance so background gc cannot race
# with promisor cleanup, and -c core.hooksPath=/dev/null so hooks never inherit the fetch env.
if [ "$is_shallow" = 1 ]; then
  run_git_fetch \
    --no-tags --no-recurse-submodules --no-auto-maintenance --no-filter --unshallow \
    "$remote" "+refs/heads/*:refs/remotes/${remote}/*" \
    || die "git fetch --no-filter --unshallow failed"
fi

run_git_fetch \
  --no-tags --prune --no-recurse-submodules --no-auto-maintenance --no-filter --refetch \
  "$remote" "+refs/heads/*:refs/remotes/${remote}/*" \
  || die "git fetch --no-filter --refetch failed"

resolve_targets
missing_count="$(count_missing "${targets[@]}")" || die "git rev-list failed after branch refetch"

# If any target commit is only reachable through a pull-request ref (not under refs/heads/*),
# explicitly refetch the target commits (and HEAD if distinct) without any filter.
if [ "$missing_count" != 0 ]; then
  extra_refs=("${targets[@]}")
  current_head="$(git rev-parse --verify 'HEAD^{commit}' 2>/dev/null || true)"
  if [ -n "$current_head" ]; then
    seen=0
    for ref in "${extra_refs[@]}"; do
      if [ "$ref" = "$current_head" ]; then
        seen=1
        break
      fi
    done
    if [ "$seen" = 0 ]; then
      extra_refs+=("$current_head")
    fi
  fi
  run_git_fetch \
    --no-tags --no-recurse-submodules --no-auto-maintenance --no-filter --refetch \
    "$remote" "${extra_refs[@]}" \
    || die "git fetch --no-filter --refetch failed for target commits"
  missing_count="$(count_missing "${targets[@]}")" || die "git rev-list failed after target commit refetch"
fi

if [ "$missing_count" != 0 ]; then
  sample="$(git rev-list --objects --missing=print "${targets[@]}" | awk '/^\?/ { print; c++; if (c >= 10) exit }')"
  die "${missing_count} git object(s) are still missing after refetch; sample: ${sample//$'\n'/ }"
fi

# Clear the partial-clone state once every object that a ref, the index or HEAD reaches is here, so clearing never
# breaks fsck or gc. It has to go: in a partial clone `git log --remerge-diff` (check-secrets.sh) asks the remote for
# conflicts it computed itself, which no remote has, and the scan fails with nothing missing in its range.
missing_all="$(count_missing --all --reflog --indexed-objects HEAD)" || die "git rev-list --all --reflog --indexed-objects failed after refetch"
if [ "$missing_all" != 0 ]; then
  # The reflogs of a runner's workspace name commits that no branch holds any more (a force-pushed tip), and the remote
  # may have dropped them; nothing reads them.
  git reflog expire --expire=all --expire-unreachable=all --all || die "git reflog expire failed"
  # What another ref still lacks (an earlier pull request's merge) is fetched by its id, as git's own lazy fetch does:
  # without negotiation, or the remote takes the objects of a commit that is here for present too. A filter leaves out
  # nothing asked for by id. A missing tree names its blobs once it is here, hence the passes.
  fetch_config=(-c fetch.negotiationAlgorithm=noop)
  for _ in 1 2 3; do
    wanted="$(git rev-list --objects --missing=print --all --indexed-objects HEAD | sed -n 's/^?//p')" || die "git rev-list failed after git reflog expire"
    [ -n "$wanted" ] || break
    run_git_fetch \
      --no-tags --no-recurse-submodules --no-auto-maintenance --no-write-fetch-head --filter=blob:none --stdin \
      "$remote" <<<"$wanted" || break   # what stays missing is counted below
  done
  git config --local --unset-all "remote.${remote}.partialclonefilter" 2>/dev/null || true
  missing_all="$(count_missing --all --indexed-objects HEAD)" || die "git rev-list failed after fetching the missing objects"
fi
if [ "$missing_all" = 0 ]; then
  git config --local --unset-all "remote.${remote}.promisor" 2>/dev/null || true
  git config --local --unset-all "remote.${remote}.partialclonefilter" 2>/dev/null || true
  git config --local --unset-all extensions.partialclone 2>/dev/null || true
  shopt -s nullglob
  for promisor_file in "${git_common_dir}/objects/pack/"*.promisor; do
    rm -f "$promisor_file"
  done
  shopt -u nullglob
  echo "ci-ensure-full-git-objects: refetched and cleared partial-clone promisor state (0 missing objects)"
else
  echo "::warning title=partial-clone promisor state kept::ci-ensure-full-git-objects: target scan objects complete (0 missing), but kept remote.${remote}.promisor because ${missing_all} object(s) of other refs or the index could not be fetched (every job here refetches, and a secrets scan of merges fails, until they are)"
fi
