#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# This deliberately caches an old official :latest and builds the candidate under the
# release tag, so it runs only in GitHub Actions: on a hosted runner's disposable daemon,
# or on a shared self-hosted daemon, where those two tags are daemon-wide and one run owns
# them at a time (the lock below). Container names, ports, volumes and the network are the
# run's own either way (deploy/compose/docker-compose.first-hour.ci.yml and the project name).
set -euo pipefail

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
[[ $# == 0 ]] || { echo 'release-first-hour takes no arguments' >&2; exit 2; }
[[ ${GITHUB_ACTIONS:-} == true ]] || {
  echo 'release-first-hour runs only in GitHub Actions: it retags the daemon'\''s official :latest' >&2
  exit 2
}
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
# Wait for one prior run instead of racing for daemon-wide tags. Released with the process.
# Default to a directory opened read-only rather than a regular file in /tmp: Linux
# fs.protected_regular=2 refuses O_CREAT on a /tmp file owned by another account, whereas
# flock(2) on a 0755 directory works across accounts sharing one Docker daemon.
if [[ -n ${FIRST_HOUR_LOCK:-} ]]; then
  if [[ -d $FIRST_HOUR_LOCK ]]; then
    [[ ! -L $FIRST_HOUR_LOCK ]] || {
      echo "release-first-hour lock path $FIRST_HOUR_LOCK must not be a symlink" >&2
      exit 2
    }
    exec 9<"$FIRST_HOUR_LOCK"
  else
    exec 9>"$FIRST_HOUR_LOCK"
  fi
else
  lock_dir=/tmp/olivares-first-hour.lock.d
  if mkdir -m 0755 "$lock_dir" 2>/dev/null; then
    chmod 0755 "$lock_dir"
  elif [[ ! -d $lock_dir || -L $lock_dir ]]; then
    echo "release-first-hour lock path $lock_dir is not a directory" >&2
    exit 2
  fi
  exec 9<"$lock_dir"
fi
flock -w 3600 9 || {
  echo 'another release-first-hour run owns this Docker daemon'\''s image tags after waiting 60 minutes' >&2
  exit 1
}
version=$(sed '/^#/d; /^$/d' RELEASE-VERSION)
[[ $version =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || exit 2
[[ ${GITHUB_RUN_ID:-} =~ ^[0-9]+$ && ${GITHUB_RUN_ATTEMPT:-} =~ ^[0-9]+$ ]] || exit 2
prebuilt_image=${FIRST_HOUR_PREBUILT_IMAGE:-}
if [[ -n $prebuilt_image ]]; then
  [[ $prebuilt_image =~ ^[a-z0-9][a-z0-9._/-]*@sha256:[0-9a-f]{64}$ ]] || {
    echo "FAIL: FIRST_HOUR_PREBUILT_IMAGE must be pinned by sha256 digest: $prebuilt_image" >&2
    exit 2
  }
fi
pull_delay=${FIRST_HOUR_PULL_DELAY:-5}
docker_pull_retry() {
  local attempt=1 rc=0
  while true; do
    rc=0
    docker pull "$@" || rc=$?
    if ((rc == 0)); then
      return 0
    fi
    if ((attempt >= 3)); then
      return "$rc"
    fi
    echo "release-first-hour: docker pull attempt $attempt failed (exit $rc); retrying in $((pull_delay * attempt))s" >&2
    sleep "$((pull_delay * attempt))"
    attempt=$((attempt + 1))
  done
}
project=first-hour-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}
work=$(mktemp -d "${RUNNER_TEMP:?}/first-hour.XXXXXX")
chmod 700 "$work"
export FIRST_HOUR_SECRETS_FILE="$work/browser-secrets.json"
printf '[]\n' > "$FIRST_HOUR_SECRETS_FILE"
chmod 600 "$FIRST_HOUR_SECRETS_FILE"
export FIRST_HOUR_ARTIFACTS="$RUNNER_TEMP/first-hour-artifacts-candidate"
mkdir -p "$FIRST_HOUR_ARTIFACTS"
unset OLIVARES_IMAGE COMPOSE_FILE COMPOSE_PROFILES
image=docker.io/olivaresai/olivares:$version
latest=docker.io/olivaresai/olivares:latest
owned_tags=()
browser=$project-browser
browser_created=false
nobody_dir=''
# The host leg's engine on a runner with sudo (below): a directory root makes, and the AppArmor profile the
# installer offers for its binary where the host restricts user namespaces. Both belong to this run.
engine_root=${FIRST_HOUR_ENGINE_ROOT:-/opt}
userns_switch=${FIRST_HOUR_USERNS_SWITCH:-/proc/sys/kernel/apparmor_restrict_unprivileged_userns}
nobody_by_root=false
engine_profile=''
# The session AppArmor profile of the daemon's host (below): untouched, new, replaced or the same.
# Both paths are the kernel's and AppArmor's own; the variables let the orchestration's test use its own.
apparmor_mask=${FIRST_HOUR_APPARMOR_MASK:-/sys/kernel/security/apparmor/features/namespaces/mask}
apparmor_profile=${FIRST_HOUR_APPARMOR_PROFILE:-/etc/apparmor.d/olivares-sessions}
apparmor_state=untouched
declare -A previous=()
compose=(docker compose -p "$project" -f deploy/compose/docker-compose.yml
  -f deploy/compose/docker-compose.first-hour.ci.yml)
# The host leg's engine as it came: its profile unloaded and removed, then its directory.
remove_host_leg() {
  local rc=0
  if [[ -n $engine_profile ]]; then
    sudo -n apparmor_parser -R "$engine_profile" >/dev/null || rc=1
    sudo -n rm -f "$engine_profile" || rc=1
    engine_profile=''
  fi
  if [[ -n $nobody_dir && $nobody_by_root == true ]]; then
    sudo -n rm -rf "$nobody_dir" || rc=1
  elif [[ -n $nobody_dir ]]; then
    rm -rf "$nobody_dir" || rc=1
  fi
  nobody_dir=''
  return "$rc"
}
cleanup() {
  local rc=$?
  trap - EXIT
  remove_host_leg || rc=1
  if [[ $browser_created == true ]]; then
    docker rm --force "$browser" >/dev/null || rc=1
  fi
  # Capture the entire engine lifetime before down, including failures after
  # startup. Raw logs and browser credentials never enter the upload directory.
  if ! "${compose[@]}" logs --no-color --timestamps olivares > "$work/engine.log" 2>&1; then
    echo 'FAIL: engine log collection failed' >&2
    rc=1
  fi
  python3 scripts/sanitize-first-hour.py "$work/engine.log" \
    "$FIRST_HOUR_ARTIFACTS/engine.log" "$FIRST_HOUR_SECRETS_FILE" || rc=1
  # A 500 is a server fault whether or not the browser saw it: a request the console
  # abandons is answered 408, so it never reaches the console's error watch.
  # "No 500" counts only on a log that holds the walk: one sessions request in the
  # engine's access log at least. grep's 1 is "none"; its 2 is a log it could not read.
  local faults='' found=0 walked=0
  faults=$(grep -E 'msg="api request" .*status=500( |$)' "$FIRST_HOUR_ARTIFACTS/engine.log") || found=$?
  grep -qE 'msg="api request" .*path=/v1/m/sessions/' "$FIRST_HOUR_ARTIFACTS/engine.log" || walked=$?
  if ((found > 1 || walked > 1)); then
    echo 'FAIL: the sanitized engine log could not be read' >&2
    rc=1
  elif ((found == 0)); then
    echo 'FAIL: the engine answered 500 during the first hour:' >&2
    grep -oE 'method=[A-Z]+ path=[^ ]+ status=500' <<<"$faults" >&2 || true
    rc=1
  elif ((walked == 1 && rc == 0)); then
    echo 'FAIL: the final engine log holds no request of the first-hour walk' >&2
    rc=1
  fi
  "${compose[@]}" down --volumes --remove-orphans >/dev/null || rc=1
  # The host's session profile as it was: the one it had, back in place, or none.
  case $apparmor_state in
  new)
    sudo -n apparmor_parser -R "$apparmor_profile" >/dev/null || rc=1
    sudo -n rm -f "$apparmor_profile" || rc=1
    ;;
  replaced)
    { sudo -n tee "$apparmor_profile" <"$work/apparmor-host" >/dev/null &&
      sudo -n apparmor_parser -r "$apparmor_profile"; } || rc=1
    ;;
  esac
  # Only the tags this run changed, after its containers are gone; no force, no prune. A tag
  # that existed before is put back on its image, so another workload's :latest survives the
  # run; one the run left on the same image is not this run's to remove (on a shared daemon
  # another workload's container may run it, and the removal is then refused).
  local changed=() tag now
  for tag in "${owned_tags[@]}"; do
    now=$(docker image inspect --format '{{.Id}}' "$tag" 2>/dev/null || true)
    [[ -n ${previous[$tag]:-} && $now == "${previous[$tag]}" ]] || changed+=("$tag")
  done
  if ((${#changed[@]})); then
    docker image rm "${changed[@]}" >/dev/null || rc=1
    for tag in "${changed[@]}"; do
      [[ -z ${previous[$tag]:-} ]] || docker tag "${previous[$tag]}" "$tag" || rc=1
    done
  fi
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# A Compose that ignores the layer's tags would keep the fixed container name and publish both
# ports on every interface. Read the effective configuration before anything is pulled or started.
"${compose[@]}" config --format json | python3 -c '
import json, sys
service = json.load(sys.stdin)["services"]["olivares"]
ports = service.get("ports") or []
if (service.get("container_name") or len(ports) != 1 or ports[0].get("host_ip") != "127.0.0.1"
        or str(ports[0].get("target")) != "8443" or ports[0].get("published")):
    raise SystemExit("FAIL: effective Compose config is not the run-private layer: "
                     + json.dumps({"container_name": service.get("container_name"), "ports": ports}))
'
# Check clean checkout before touching any daemon tags or building/pulling.
[[ $(git rev-parse HEAD) == "${GITHUB_SHA:?}" ]]
status=$(git status --porcelain)
[[ -z $status ]]
# Remember what the two daemon-wide tags pointed at, if anything.
for tag in "$latest" "$image"; do
  previous[$tag]=$(docker image inspect --format '{{.Id}}' "$tag" 2>/dev/null || true)
done

if [[ -n $prebuilt_image ]]; then
  # Prebuilt mode (release.yml): pull the exact multi-arch image the tag just built and pushed,
  # verify its digest, and tag it under the README Compose coordinate without rebuilding from source.
  docker_pull_retry --platform linux/amd64 "$prebuilt_image"
  docker image inspect --format '{{range .RepoDigests}}{{.}}{{"\n"}}{{end}}' "$prebuilt_image" \
    > "$FIRST_HOUR_ARTIFACTS/prebuilt-digests.txt"
  grep -Fxq "$prebuilt_image" "$FIRST_HOUR_ARTIFACTS/prebuilt-digests.txt" || {
    echo "FAIL: pulled image digests do not match requested $prebuilt_image" >&2
    exit 1
  }
  docker image inspect --format '{{.Id}}' "$prebuilt_image" > "$FIRST_HOUR_ARTIFACTS/prebuilt-image-id.txt"
  printf '%s\n' "$prebuilt_image" > "$FIRST_HOUR_ARTIFACTS/prebuilt-image.txt"
  docker tag "$prebuilt_image" "$image"
  owned_tags+=("$image")
else
  # No tag or publication: reuse every canonical build setting and hook. Only
  # snapshot's version template changes so the pre-tag binary has RELEASE-VERSION.
  export FIRST_HOUR_VERSION="$version"
  # Replace the one version_template of the existing snapshot section; a second
  # snapshot key is invalid YAML, and a changed shape must fail here, not in goreleaser.
  python3 -B - .goreleaser.yaml "$work/goreleaser.yaml" <<'PYSNAPSHOT'
import pathlib, re, sys
text = pathlib.Path(sys.argv[1]).read_text(encoding='utf-8')
text, count = re.subn(r"^(snapshot:\n  version_template: ).*$", r"\1'{{ .Env.FIRST_HOUR_VERSION }}'",
                      text, flags=re.M)
if count != 1:
    raise SystemExit("FAIL: .goreleaser.yaml needs exactly one snapshot version_template, found %d" % count)
pathlib.Path(sys.argv[2]).write_text(text, encoding='utf-8')
PYSNAPSHOT
  mkdir -p "$work/runtime"
  goreleaser build --snapshot --clean --single-target --id olivares \
    --config "$work/goreleaser.yaml" --output "$work/runtime/olivares"
  sha256sum "$work/runtime/olivares" | cut -d ' ' -f1 > "$FIRST_HOUR_ARTIFACTS/build-sha256.txt"
  cp packaging/container/Dockerfile.release "$work/runtime/Dockerfile"
  # The build's before hooks generated the release notice.
  bash scripts/assemble-runtime-context.sh "$work/runtime" .license-notices/NOTICE-community
  docker build -t "$image" "$work/runtime"
  owned_tags+=("$image")
fi
# Exactly the cached-image condition of a returning user, with zero Docker Hub network dependency:
# ensure a local :latest exists with a distinct image ID from the release image, so Compose must
# honor its pinned :version tag rather than falling back to :latest. Leave an existing distinct
# :latest on a shared daemon untouched so another workload's container is never disturbed.
candidate_id=$(docker image inspect --format '{{.Id}}' "$image")
if [[ -z ${previous[$latest]:-} || ${previous[$latest]} == "$candidate_id" ]]; then
  mkdir -p "$work/decoy"
  printf 'stale-latest-decoy\n' > "$work/decoy/decoy"
  printf 'FROM scratch\nCOPY decoy /decoy\n' > "$work/decoy/Dockerfile"
  docker build -t "$latest" "$work/decoy"
  owned_tags+=("$latest")
fi
# No engine overrides: same image selection, command, policy, TLS, mounts and
# limits as the README, except the run-private container name and ports of the CI layer.
# Empty project volume; no seeded user, profile or passkey.
# Session confinement on AppArmor hosts, as deploy/compose/README.md says before `up`: where the
# kernel mediates userns_create, Docker's docker-default profile refuses the user namespace of a
# session's boundary and of its route to the network, and no session starts. The run loads the
# candidate image's own profile and selects it, and puts the host's copy back when it ends. A
# runner without sudo selects the profile its host already loaded (installed at boot from
# /etc/apparmor.d), and only when that file is the candidate's own: the run never measures a
# session under a profile the release does not ship.
if grep -qsw userns_create "$apparmor_mask"; then
  docker run --rm --entrypoint cat "$image" /usr/share/olivares/olivares-sessions.conf > "$work/apparmor-candidate"
  if ! sudo -n true 2>/dev/null; then
    if [[ ! -e $apparmor_profile ]]; then
      echo "FAIL: this host mediates userns_create and has no $apparmor_profile; loading the session AppArmor profile as the Compose README does needs sudo" >&2
      exit 1
    fi
    cmp -s "$apparmor_profile" "$work/apparmor-candidate" || {
      echo "FAIL: this host's $apparmor_profile is not the candidate's session AppArmor profile, and loading the candidate's needs sudo" >&2
      exit 1
    }
    apparmor_state=same
  elif [[ ! -e $apparmor_profile ]]; then
    apparmor_state=new
  elif cmp -s "$apparmor_profile" "$work/apparmor-candidate"; then
    apparmor_state=same
  else
    cp "$apparmor_profile" "$work/apparmor-host"
    apparmor_state=replaced
  fi
  if [[ $apparmor_state != same ]]; then
    sudo -n install -m 0644 "$work/apparmor-candidate" "$apparmor_profile"
    sudo -n apparmor_parser -r "$apparmor_profile"
  fi
  export OLIVARES_APPARMOR_PROFILE=olivares-sessions
fi
"${compose[@]}" up --wait --wait-timeout 120
cid=$("${compose[@]}" ps -q olivares)
test -n "$cid"
# The daemon's own record of every published port, not only the console's: loopback or fail.
# No published port is not a port beyond loopback: an empty list must not reach `grep -v` as one empty line.
published_ports="$(docker port "$cid" || true)"
if [ -n "$published_ports" ] && grep -qv -- '-> 127\.0\.0\.1:' <<<"$published_ports"; then
  echo 'FAIL: the engine publishes a port beyond loopback' >&2
  exit 1
fi
# Identity probes use no optional image utilities. Cleanup publishes redacted logs.
docker cp "$cid:/usr/local/bin/olivares" "$work/olivares"
sha256sum "$work/olivares" | tee "$FIRST_HOUR_ARTIFACTS/engine-sha256.txt"
for tool in claude codex opencode; do
  docker exec "$cid" /usr/local/bin/olivares agent tool detect --driver "$tool" --output json |
    python3 -c 'import json, sys; candidates = json.load(sys.stdin); assert isinstance(candidates, list); print(sys.argv[1] + (": present" if candidates else ": absent"))' "$tool"
done | tee "$FIRST_HOUR_ARTIFACTS/tools-before-setup.txt"
docker inspect --format '{{.Image}}' "$cid" | tee "$FIRST_HOUR_ARTIFACTS/running-image.txt"
docker image inspect --format '{{.Id}}' "$image" > "$FIRST_HOUR_ARTIFACTS/candidate-image.txt"
docker exec "$cid" /usr/local/bin/olivares version --output json | tee "$FIRST_HOUR_ARTIFACTS/binary-version.json"
# Stop before the browser if Compose selected stale bytes or the binary was
# stamped incorrectly. A source tag or image label alone cannot prove identity.
if ! python3 - "$FIRST_HOUR_ARTIFACTS" "$version" <<'PY'
import base64, hashlib, json, os, re, sys
from pathlib import Path
evidence, version = Path(sys.argv[1]), sys.argv[2]
def require(condition, message):
    if not condition:
        raise SystemExit(message)
require(evidence.joinpath('running-image.txt').read_text() == evidence.joinpath('candidate-image.txt').read_text(), 'Compose selected a different image')
binary = json.loads(evidence.joinpath('binary-version.json').read_text())
require(binary['version'] == version, 'binary version differs from release')
prebuilt_ref = os.environ.get('FIRST_HOUR_PREBUILT_IMAGE', '')
if prebuilt_ref:
    require(evidence.joinpath('candidate-image.txt').read_text() == evidence.joinpath('prebuilt-image-id.txt').read_text(), 'tagged image differs from pulled prebuilt image')
    digests = evidence.joinpath('prebuilt-digests.txt').read_text().splitlines()
    require(prebuilt_ref in digests, 'pulled image digests do not match prebuilt reference')
else:
    require(evidence.joinpath('engine-sha256.txt').read_text().split()[0] == evidence.joinpath('build-sha256.txt').read_text().strip(), 'running executable differs from canonical build')
require(re.fullmatch('[0-9a-f]{7,40}', binary['commit']) and os.environ['GITHUB_SHA'].startswith(binary['commit']), 'binary commit differs from candidate')
for field, key in [('license_key', 'OLIVARES_LICENSE_PUBKEY'), ('ota_key', 'OLIVARES_OTA_PUBKEY')]:
    fingerprint = hashlib.sha256(base64.b64decode(os.environ[key].strip(), validate=True)).hexdigest()[:8]
    require(binary[field] == 'release/' + fingerprint, field + ' differs from release anchor')
PY
then
  printf '%s\n' 'FAIL: release container identity mismatch' 'O1 J1-release-container: FAIL' 'O7 J7-release-container: FAIL' | tee "$FIRST_HOUR_ARTIFACTS/identity-failure.txt"
  exit 1
fi
# A chat session on the verified candidate bytes, before the browser: a tool that reads a
# file over the runner's 1 MiB line limit must not end the session (Community 0.5 passed
# every release check and ended its first real chat on exactly that). The tool is a
# labelled stand-in; the engine, its runner and its API are the candidate's own.
# Run the engine as a user with no user manager of its own. The hosted runner has one,
# and required confinement correctly refuses to expose a child to it. Keep the binary
# outside the runner's private parent so `nobody` can execute it.
# Ask sudo itself: our own runners have sudo and no right to use it, and `command -v`
# cannot tell. Without it the leg runs as the runner, on the same staged bytes.
if id nobody >/dev/null 2>&1 && sudo -n true >/dev/null 2>&1; then
  # A host that restricts unprivileged user namespaces (Ubuntu 24.04 and later, the hosted runner) lets a
  # program create the session's namespaces only under an AppArmor profile for its path, and the product
  # offers one only for a path only root can change (scripts/install.sh, userns_grantable): never under
  # /tmp. So root makes the engine's directory, and where the host restricts, the run loads the profile
  # the installer's --apparmor-step prints for that binary, as the product tells an administrator to.
  nobody_by_root=true
  nobody_dir=$(sudo -n mktemp -d "$engine_root/olivares-first-hour-nobody.XXXXXX")
  sudo -n chmod 0755 "$nobody_dir"
  sudo -n install -m 0755 "$work/olivares" "$nobody_dir/olivares"
  sudo -n install -d -m 0755 "$nobody_dir/scripts"
  sudo -n install -d -m 1777 "$nobody_dir/tmp"
  sudo -n install -m 0755 scripts/session-journey-smoke.sh "$nobody_dir/scripts/session-journey-smoke.sh"
  sudo -n install -m 0644 scripts/install-service.sh "$nobody_dir/scripts/install-service.sh"
  if [[ $(cat "$userns_switch" 2>/dev/null) == 1 ]]; then
    step=$(sh scripts/install.sh --apparmor-step "$nobody_dir/olivares")
    [[ $step =~ apparmor_parser\ -r\ (/etc/apparmor\.d/[A-Za-z0-9._-]+)$ ]] ||
      { echo "FAIL: the installer printed no AppArmor step for $nobody_dir/olivares: $step" >&2; exit 1; }
    engine_profile=${BASH_REMATCH[1]}
    sh -c "$step"
  fi
  sudo -u nobody env -u XDG_RUNTIME_DIR TMPDIR="$nobody_dir/tmp" bash "$nobody_dir/scripts/session-journey-smoke.sh" --binary "$nobody_dir/olivares" --label release-candidate --large-output
else
  nobody_dir=$(mktemp -d /tmp/olivares-first-hour-nobody.XXXXXX)
  chmod 0755 "$nobody_dir"
  cp "$work/olivares" "$nobody_dir/olivares"
  chmod 0755 "$nobody_dir/olivares"
  mkdir -m 0755 "$nobody_dir/scripts"
  mkdir "$nobody_dir/tmp"
  chmod 1777 "$nobody_dir/tmp"
  cp scripts/session-journey-smoke.sh scripts/install-service.sh "$nobody_dir/scripts/"
  chmod 0755 "$nobody_dir/scripts/session-journey-smoke.sh"
  chmod 0644 "$nobody_dir/scripts/install-service.sh"
  env -u XDG_RUNTIME_DIR TMPDIR="$nobody_dir/tmp" bash "$nobody_dir/scripts/session-journey-smoke.sh" --binary "$nobody_dir/olivares" --label release-candidate --large-output
fi
remove_host_leg || { echo 'FAIL: the host leg could not be removed' >&2; exit 1; }
"${compose[@]}" logs --no-color olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p' | python3 -c '
import re, sys
from pathlib import Path
tokens = re.findall(r"olst_[A-Z0-9]+", sys.stdin.read())
if not tokens:
    raise SystemExit("first boot did not emit a setup token")
Path(sys.argv[1]).write_text(tokens[0])
' "$work/setup-token"
chmod 600 "$work/setup-token"
export PLAYWRIGHT_SETUP_TOKEN_FILE="$work/setup-token"
export PLAYWRIGHT_RELEASE_VERSION="$version"
# Docker chose the host port; ask Compose for it. Loopback only: the setup token is live.
console=$("${compose[@]}" port olivares 8443)
[[ $console =~ ^127\.0\.0\.1:[0-9]+$ ]] || { echo "FAIL: console is not published on loopback: $console" >&2; exit 1; }
export PLAYWRIGHT_BASE_URL=https://$console
# The only stand-in is the provider, on the engine's loopback. The engine and
# console use their real APIs. The real OpenCode CLI is installed through the UI.
cat > "$work/provider.yml" <<YAML
services:
  provider-stub:
    image: $image
    network_mode: service:olivares
    entrypoint: [python3, /provider.py]
    volumes:
      - $root/web/e2e-release/provider.py:/provider.py:ro
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges:true]
YAML
compose+=(-f "$work/provider.yml")
"${compose[@]}" up -d provider-stub
# Chromium must not see link/address changes from neighboring jobs on the runner host.
# Share only the engine's network namespace; the locked harness and its evidence stay
# separate from the engine's filesystem. The image supplies Chromium and its libraries.
browser_image=mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5
harness_version=$(node -p 'require("./web/node_modules/@playwright/test/package.json").version')
[[ $browser_image == "mcr.microsoft.com/playwright:v$harness_version-noble@"* ]] || {
  echo 'FAIL: Playwright image version differs from the locked harness' >&2
  exit 1
}
if ! docker image inspect "$browser_image" >/dev/null 2>&1; then
  docker_pull_retry "$browser_image"
fi
docker create --name "$browser" --network "container:$cid" --init \
  --user "$(id -u):$(id -g)" --read-only --cap-drop ALL \
  --security-opt no-new-privileges --shm-size 256m \
  --tmpfs /tmp:rw,nosuid,nodev,size=256m \
  --volume "$root/web:/harness:ro" --workdir /harness \
  --volume "$work:/run/first-hour" --volume "$FIRST_HOUR_ARTIFACTS:/artifacts" \
  --env HOME=/tmp --env PLAYWRIGHT_BROWSERS_PATH=/ms-playwright \
  --env PLAYWRIGHT_BASE_URL=https://127.0.0.1:8443 \
  --env PLAYWRIGHT_SETUP_TOKEN_FILE=/run/first-hour/setup-token \
  --env "PLAYWRIGHT_RELEASE_VERSION=$version" \
  --env FIRST_HOUR_SECRETS_FILE=/run/first-hour/browser-secrets.json \
  --env FIRST_HOUR_ADMIN_FILE=/run/first-hour/administrator.json \
  --env FIRST_HOUR_ARTIFACTS=/artifacts \
  "$browser_image" node node_modules/@playwright/test/cli.js test \
  --config playwright.release.config.ts first-hour.spec.ts release-a11y.spec.ts --workers=1 >/dev/null
browser_created=true
# Preserve the browser's exit code; cleanup also stops it after an interrupted attach.
# The browser must not inherit the daemon-lock descriptor.
docker start --attach "$browser" 9>&-
