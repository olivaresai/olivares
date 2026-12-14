#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The eight speed rows of the course (engine start, first paint, first token, an approval reaching the person, a keystroke
# in the terminal, stop, memory per session, twenty sessions at once), measured on a release build and compared with the
# sixteen budgets of scripts/speed/budgets.json by scripts/speed/report.py, which prints the one table.
#
# Usage: speed.sh (--image REF | --binary PATH [--base-image REF]) [--out DIR] [--runs N]
#   --image REF    a release image of the candidate (Dockerfile.release), as the speed-rows workflow builds it;
#   --binary PATH  a release binary, overlaid on --base-image (default: the published 0.9 image, by digest); the record
#                  names the base, since the image's other files are not the candidate's.
#   --runs N       the whole walk N times on a fresh volume each (default 1); the report pools their samples.
# Needs Docker and web/node_modules (pnpm --dir web install --frozen-lockfile): the browser is the Playwright image of
# web's own Playwright version, in the engine's network namespace.
# Real: the engine, its console in Chromium, Claude Code installed from the console. The one stand-in (labelled): the
# model, scripts/speed/model-double.py, so no provider and no network are involved in what is measured.
# The engine runs as the README's Compose file runs it (UID 65532, read-only root, all capabilities dropped,
# no-new-privileges, the shipped seccomp profile, a /tmp tmpfs), without its 2G memory limit: the twenty sessions of
# row 8 need more (deploy/compose/README.md, «Size it for many sessions»).
# Exit: report.py's (0 every row inside, 1 a row over, 3 a row not measured or another machine, 2 no table).
set -uo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/../lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
stage=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${stage:-}"' EXIT   # every exit, success or not
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
kit=$root/scripts/speed
image='' binary='' out=$PWD/speed-out runs=1
base=docker.io/olivaresai/olivares@sha256:4d22ecbb3f4b4647d64e7a878fdbd091aca9c2c600eceda8eef727a6c625a306
# Playwright's own image for web's pinned Playwright (web/pnpm-lock.yaml), by digest.
PWI=mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5
while (($#)); do
  case $1 in
    --image) image=${2:?}; shift 2 ;;
    --binary) binary=$(realpath "${2:?}"); shift 2 ;;
    --base-image) base=${2:?}; shift 2 ;;
    --out) out=$(realpath -m "${2:?}"); shift 2 ;;
    --runs) runs=${2:?}; shift 2 ;;
    *) echo "speed.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done
if [[ -z $image && -z $binary ]] || [[ -n $image && -n $binary ]]; then echo 'speed.sh: give --image or --binary' >&2; exit 2; fi
[[ $runs =~ ^[1-9][0-9]?$ ]] || { echo 'speed.sh: --runs takes 1-99' >&2; exit 2; }
pw_ver=${PWI#mcr.microsoft.com/playwright:v}; pw_ver=${pw_ver%-noble@sha256:*}
grep -Eq "^[[:space:]]*['\"]?playwright-core@${pw_ver//./\\.}[[:space:]'\"]*:" "$root/web/pnpm-lock.yaml" || {
  echo "speed.sh: web/pnpm-lock.yaml no longer pins playwright-core $pw_ver: update PWI here to the same version" >&2; exit 2; }
[[ -d $root/web/node_modules/@playwright/test ]] || { echo 'speed.sh: run pnpm --dir web install --frozen-lockfile first' >&2; exit 2; }
[[ $(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["version"])' "$root/web/node_modules/@playwright/test/package.json" 2>/dev/null) == "$pw_ver" ]] || {
  echo "speed.sh: web/node_modules/@playwright/test is not $pw_ver: run pnpm --dir web install --frozen-lockfile" >&2; exit 2; }
command -v docker >/dev/null || { echo 'speed.sh: no docker' >&2; exit 2; }
mkdir -p "$out"

host_json() { # the machine, its load and its pressure, read where the run happens
  python3 -I "$kit/report.py" --host
}

one_run() { # $1: run directory. Leaves measures.json and host.json there.
  # The project folder sits in the server's folder home: the engine refuses one elsewhere in its data directory.
  local O=$1 N=speed-$$-$2 U P=/var/lib/olivares/workspaces/speed-project IMG i
  U=$(id -u):$(id -g)
  rm -rf "$O"; mkdir -p "$O/olv" "$O/ctl" "$O/snaps"
  local VOL=$N-data CTL='' pulled=() stage
  stage=$(mktemp -d "${TMPDIR:-/tmp}/speed-stage.XXXXXX")
  cleanup_run() {
    [[ -n $CTL ]] && kill "$CTL" 2>/dev/null
    docker rm -f "$N" "$N-dbl" "$N-pw" >/dev/null 2>&1
    docker volume rm "$VOL" >/dev/null 2>&1
    ((${#pulled[@]})) && docker image rm "${pulled[@]}" >/dev/null 2>&1
    rm -rf "$stage"
  }
  trap 'cleanup_run; exit 130' INT TERM
  if [[ -n $image ]]; then IMG=$image; else IMG=$base; fi
  for i in "$IMG" "$PWI"; do
    docker image inspect "$i" >/dev/null 2>&1 && continue
    docker pull -q "$i" >> "$O/pull.log" 2>&1 || { echo "HARNESS: pull failed $i" >> "$O/record.txt"; }
    pulled+=("$i")
  done
  local mount=()
  if [[ -n $binary ]]; then
    install -m 0755 "$binary" "$stage/olivares"
    mount=(-v "$stage/olivares:/usr/local/bin/olivares:ro")
  fi
  local start; start=$(host_json)
  local sha ver
  sha=$(docker run --rm --entrypoint sh "${mount[@]}" "$IMG" -c 'sha256sum /usr/local/bin/olivares' 2>/dev/null | cut -c1-64)
  ver=$(docker run --rm --entrypoint /usr/local/bin/olivares "${mount[@]}" "$IMG" version 2>/dev/null | head -1)
  echo "utc=$(date -u +%FT%TZ) image=$IMG overlay=${binary:-none} binary_sha256=$sha version=$ver" >> "$O/record.txt"

  free_port() { python3 -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }
  local OP; OP=$(free_port)
  now() { date +%s.%N; }
  dt() { awk -v a="$1" -v b="$2" 'BEGIN{printf "%.3f", b-a}'; }
  code() { curl -sk -o /dev/null -w '%{http_code}' "https://127.0.0.1:$OP/healthz" 2>/dev/null; }
  # /healthz polled every 0.05 s for up to 120 s; prints the epoch of the first 200, or fail.
  healthy_at() { local i; for i in $(seq 1 2400); do [[ $(code) == 200 ]] && { now; return; }; sleep 0.05; done; echo fail; }

  docker run -d --name "$N-dbl" --user "$U" --entrypoint python3 -v "$O:/out" -v "$kit/model-double.py:/kit/model-double.py:ro" \
    "$IMG" -I /kit/model-double.py 18555 /out/model-double.log > "$O/dbl-id.txt" 2>&1
  local DBL; DBL=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$N-dbl")
  # sh is PID 1 and the engine its child, so kill -9 hits the engine alone and the loop restarts it; the hold file
  # keeps it stopped while row 1a times a start.
  local t0 t1
  t0=$(now)
  docker run -d --name "$N" --hostname olivares -p "127.0.0.1:$OP:8443" --user 65532:65532 --read-only \
    --tmpfs /tmp:size=8g,noexec,nosuid,nodev --cap-drop ALL --security-opt no-new-privileges \
    --security-opt "seccomp=$root/deploy/seccomp/olivares-sessions.json" -v "$VOL:/var/lib/olivares" "${mount[@]}" \
    --entrypoint sh "$IMG" -c 'while :; do while [ -e /var/lib/olivares/.speed-hold ]; do sleep 0.05; done; olivares serve --listen :8443 --data-dir /var/lib/olivares; sleep 1; done' \
    > "$O/olv-id.txt" 2>&1
  t1=$(healthy_at)
  if [[ $t1 == fail ]]; then
    echo "HARNESS: the engine did not answer /healthz 200 within 120 s" >> "$O/record.txt"
    printf '{"measures":{},"missing":{"first_boot_ms":"the engine never became healthy"}}\n' > "$O/measures.json"
  else
    local FIRST_BOOT_MS; FIRST_BOOT_MS=$(awk -v a="$t0" -v b="$t1" 'BEGIN{printf "%d", (b-a)*1000}')
    echo "first boot healthy after ${FIRST_BOOT_MS} ms (docker run to /healthz 200, 0.05 s polls)" >> "$O/record.txt"
    # The engine is the process that holds the listening socket of :8443 (0x20FB, state 0A); a child of PID 1 can also
    # be a leftover command reparented after a kill, so it is not picked by parentage.
    engine_pid() { docker exec "$N" sh -c 'ino=$(cat /proc/net/tcp6 /proc/net/tcp 2>/dev/null | while read sl l r st q t x u o ino rest; do case "$l" in *:20FB) [ "$st" = 0A ] && { echo $ino; break; };; esac; done); [ -n "$ino" ] && for d in /proc/[0-9]*; do case "$(ls -l $d/fd 2>/dev/null)" in *"socket:[$ino]"*) echo ${d#/proc/}; exit 0;; esac; done' 2>>"$O/engine-pick.log"; }
    local TOKEN; TOKEN=$(docker logs "$N" 2>&1 | grep -oE 'olst_[A-Za-z0-9]+' | head -1)
    docker exec "$N" sh -c "mkdir -p $P && cd $P && git init -q -b main && git config user.email p@speed.invalid && git config user.name speed && printf '# Speed project\nline one\nline two\n' > README.md && git add . && git commit -qm init" >> "$O/record.txt" 2>&1
    umask 077; printf 'SETUP_TOKEN=%s\nDOUBLE_URL=http://%s:18555\nPROJECT=%s\nFIRST_BOOT_MS=%s\n' "$TOKEN" "$DBL" "$P" "$FIRST_BOOT_MS" > "$stage/env"; umask 022
    # Inside the container: every 0.25 s for up to 20 s, /proc/uptime and how many processes of the held command exist;
    # stops at the first 0. The watcher skips its own shell.
    heldwatch() { docker exec "$N" sh -c 'i=0; while [ $i -lt 80 ]; do n=0; for d in /proc/[0-9]*; do [ "${d#/proc/}" = "$$" ] && continue; c=$(tr "\0" " " < $d/cmdline 2>/dev/null); case "$c" in *"timeout 600 tail"*) n=$((n+1));; esac; done; echo "$(cut -d" " -f1 /proc/uptime) $n"; [ "$n" = 0 ] && break; sleep 0.25; i=$((i+1)); done' 2>&1; }
    # pid comm VmRSS(kB) Pss(kB) :: command line, for every process in the container.
    memsnap() { docker exec "$N" sh -c 'for d in /proc/[0-9]*; do p=${d#/proc/}; r=; ps=NA; while read k v x; do [ "$k" = VmRSS: ] && r=$v; done < $d/status 2>/dev/null; [ -n "$r" ] || continue; [ -r $d/smaps_rollup ] && while read k v x; do [ "$k" = Pss: ] && ps=$v; done < $d/smaps_rollup 2>/dev/null; echo "$p $(cat $d/comm 2>/dev/null) $r $ps :: $(tr "\0" " " < $d/cmdline 2>/dev/null | cut -c1-160)"; done' > "$1" 2>&1; }
    snap() { docker exec "$N" sh -c 'for d in /proc/[0-9]*; do p=${d#/proc/}; echo "$p $(cut -d" " -f4 $d/stat 2>/dev/null) $(cat $d/comm 2>/dev/null) :: $(tr "\0" " " < $d/cmdline 2>/dev/null)"; done' > "$1" 2>&1; }
    # The browser asks for engine kills, restarts and snapshots through files in ctl/; each answer is <name>.done.
    ( while :; do
        for f in "$O"/ctl/*; do
          [[ -e $f ]] || continue
          b=$(basename "$f"); case $b in *.*) continue ;; esac
          rm -f "$f"
          case $b in
            snap-*) snap "$O/snaps/$b.snap" ;;
            mem-*) memsnap "$O/snaps/$b.txt" ;;
            heldwatch-*) echo "start=$(now)" > "$O/snaps/$b.txt"; heldwatch >> "$O/snaps/$b.txt" ;;
            kill2-*) ENG=$(engine_pid); k0=$(now); docker exec "$N" sh -c "kill -9 $ENG"; { echo "engine=$ENG killed_at=$k0"; heldwatch; } > "$O/snaps/$b.txt"
              hz=$(healthy_at); echo "healthy_after_kill_s=$(if [[ $hz == fail ]]; then echo fail; else dt "$k0" "$hz"; fi)" >> "$O/snaps/$b.txt" ;;
            estart-*) ENG=$(engine_pid); docker exec "$N" sh -c 'touch /var/lib/olivares/.speed-hold'; a=$(now); docker exec "$N" sh -c "kill -TERM $ENG"
              for _ in $(seq 1 1200); do docker exec "$N" sh -c "[ -d /proc/$ENG ]" 2>/dev/null || break; sleep 0.05; done; e=$(now); sleep 1.5
              r=$(now); docker exec "$N" sh -c 'rm -f /var/lib/olivares/.speed-hold'; hz=$(healthy_at)
              echo "old_engine=$ENG sigterm_to_exit_s=$(dt "$a" "$e") healthy_s=$(if [[ $hz == fail ]]; then echo fail; else dt "$r" "$hz"; fi)" > "$O/snaps/$b.txt" ;;
          esac
          [[ $(code) == 200 ]] || healthy_at > /dev/null
          echo "$(date -u +%T) $b load1=$(cut -d' ' -f1 /proc/loadavg)" >> "$O/record.txt"; : > "$O/ctl/$b.done"
        done; sleep 0.2
      done ) &
    CTL=$!
    docker run --rm --name "$N-pw" --shm-size=1g --user "$U" --network "container:$N" -e HOME=/tmp -e NODE_NO_WARNINGS=1 -e PLAYWRIGHT_BROWSERS_PATH=/ms-playwright \
      -e ONLY="${SPEED_ONLY:-}" --env-file "$stage/env" -v "$root/web:/web:ro" -v "$kit:/kit:ro" -v "$O:/out" -w /kit \
      "$PWI" node /kit/speed.mjs https://127.0.0.1:8443 /out/olv > "$O/journey.log" 2>&1
    echo "journey rc=$? $(date -u +%T)" >> "$O/record.txt"
    docker logs "$N" > "$O/engine.log" 2>&1
    sed -i -E 's/olst_[A-Za-z0-9]+/olst_<redacted>/g; s/(token=)[A-Za-z0-9._-]+/\1<redacted>/g; s/sk-ant-speed-fake-0+/sk-ant-<redacted>/g' "$O"/*.log 2>/dev/null
    if [[ -s $O/olv/measures.json ]]; then mv "$O/olv/measures.json" "$O/measures.json"
    else printf '{"measures":{"first_boot_ms":[%s]},"missing":{"*":"the browser walk wrote no measures (journey.log)"}}\n' "$FIRST_BOOT_MS" > "$O/measures.json"; fi
  fi
  local end; end=$(host_json)
  python3 -I - "$O/host.json" "$start" "$end" "$IMG" "${binary:-}" "$sha" "$ver" <<'PY'
import json, sys
path, start, end, image, overlay, sha, ver = sys.argv[1:]
s, e = json.loads(start), json.loads(end)
d = {k: s[k] for k in ("cpu_model", "threads", "mem_gib")}
d.update(load1_start=s["load1"], load1_end=e["load1"], psi_start=s["psi"], psi_end=e["psi"], image=image,
         overlay_binary=overlay or None, binary_sha256=sha, version=ver)
open(path, "w").write(json.dumps(d, indent=1) + "\n")
PY
  echo "stopped utc=$(date -u +%FT%TZ)" >> "$O/record.txt"
  cleanup_run
  trap - INT TERM
}

dirs=()
for i in $(seq 1 "$runs"); do
  one_run "$out/run-$i" "$i"
  dirs+=("$out/run-$i")
done
python3 -I "$kit/report.py" --json "$out/report.json" "${dirs[@]}" | tee "$out/report.md"
exit "${PIPESTATUS[0]}"
