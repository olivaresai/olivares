#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Record one CLI step of a journey as an asciicast v2 file, check it and add it to the footage manifest.
#
#   cli-record.sh --journey J1 --step 2 --edition community --script STEPS.txt --footage DIR
#                 [--cols 120] [--rows 34] [--user daniel.brooks] [--host larkspur-ws] [--dry-run] [-- CMD ...]
#
# The terminal is real: scripts/capture-ptydrive.py types STEPS.txt into a PTY and keeps only what the
# shell wrote. The shell starts from an empty environment (nothing of the caller's environment, its
# tokens included, reaches it) with a fixed size, a prompt that shows the demo user and machine name
# instead of the real ones (by default Daniel Brooks of the sample cast on an invented workstation),
# and no history file. CMD defaults to that interactive bash.
# A script never types a secret: passwords and keys come from files the commands read.
#
# Needs OLV_RC_DEV_SHA and OLV_RC_ENTERPRISE_SHA (the release candidate's two commits) and, beside
# the generic deny list, FOOTAGE_DENY_PRIVATE and FOOTAGE_VALUES (the operator's files, mode 600).
set -euo pipefail

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
journey="" step="" edition="" script="" footage="" cols=120 rows=34 user=daniel.brooks host=larkspur-ws dry=0
while [ $# -gt 0 ]; do
  case "$1" in
    --journey) journey=$2; shift 2 ;;
    --step) step=$2; shift 2 ;;
    --edition) edition=$2; shift 2 ;;
    --script) script=$2; shift 2 ;;
    --footage) footage=$2; shift 2 ;;
    --cols) cols=$2; shift 2 ;;
    --rows) rows=$2; shift 2 ;;
    --user) user=$2; shift 2 ;;
    --host) host=$2; shift 2 ;;
    --dry-run) dry=1; shift ;;
    --) shift; break ;;
    *) echo "cli-record: unknown argument $1" >&2; exit 2 ;;
  esac
done
for v in journey step edition script footage; do
  [ -n "${!v}" ] || { echo "cli-record: --$v is required" >&2; exit 2; }
done
for v in journey step edition user host; do  # they become a path and the prompt: plain names only
  [[ ${!v} =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$ ]] || { echo "cli-record: --$v must be a plain name" >&2; exit 2; }
done
[ -r "$script" ] || { echo "cli-record: cannot read $script" >&2; exit 2; }
# The recorded shell starts under `env -i`, so HOME must be handed to it: a caller without one is told, not defaulted.
[ -n "${HOME:-}" ] || { echo "cli-record: HOME is not set; the recorded shell is started with it, so set HOME to the directory it should treat as home" >&2; exit 2; }

stamp=$(date -u +%Y%m%dT%H%M%SZ)
name="$journey-s$step-cli-$edition-$stamp"
out="$footage/raw/$journey/$name.cast"
rc_file="$footage/tmp/$name.bashrc"
cmd=("$@")
[ ${#cmd[@]} -gt 0 ] || cmd=(bash --noprofile --rcfile "$rc_file" -i)
shell_env=(env -i "HOME=${HOME:-}" "USER=$user" "LOGNAME=$user" "TERM=xterm-256color" "LANG=C.UTF-8"
  "COLUMNS=$cols" "LINES=$rows" "PATH=${FOOTAGE_PATH:-/usr/local/bin:/usr/bin:/bin}" "HISTFILE=/dev/null")
record=(python3 -I "$HERE/../capture-ptydrive.py" --script "$script" --cols "$cols" --rows "$rows"
  --prompt "$user@$host:" "$out" -- "${shell_env[@]}" "${cmd[@]}")

if [ "$dry" = 1 ]; then
  printf 'output  %s\nrecord ' "$out"; printf ' %q' "${record[@]}"; printf '\n'
  exit 0
fi
for v in OLV_RC_DEV_SHA OLV_RC_ENTERPRISE_SHA FOOTAGE_DENY_PRIVATE FOOTAGE_VALUES; do  # checked before a take, not after it
  [ -n "${!v:-}" ] || { echo "cli-record: $v is not set" >&2; exit 2; }
done

mkdir -p "$footage/raw/$journey" "$footage/tmp"
cat > "$rc_file" <<EOF
PS1='\[\e[1;32m\]$user@$host\[\e[0m\]:\[\e[1;34m\]\w\[\e[0m\]\$ '
unset HISTFILE PROMPT_COMMAND
cd ~
EOF
started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
rec_rc=0
"${record[@]}" || rec_rc=$?
ended=$(date -u +%Y-%m-%dT%H:%M:%SZ)
rm -f "$rc_file"
[ -s "$out" ] || { echo "cli-record: no cast was written (rc $rec_rc)" >&2; exit 1; }

python3 -I -c '
import json, sys
out, journey, step, edition, dev, ent, started, ended, size, rc = sys.argv[1:]
take = {"journey": journey, "step": step, "surface": "cli", "edition": edition, "theme": "dark",
        "recorder": "cli-record.sh + capture-ptydrive.py", "rc": {"dev": dev, "enterprise": ent},
        "started_at": started, "ended_at": ended, "resolution": size, "unit": "cells", "fps": None,
        "measured": {"driver_rc": int(rc)}}
with open(out, "w") as f:
    json.dump(take, f, indent=1)
' "$out.take.json" "$journey" "$step" "$edition" "$OLV_RC_DEV_SHA" "$OLV_RC_ENTERPRISE_SHA" \
  "$started" "$ended" "${cols}x${rows}" "$rec_rc"
check_rc=0
bash "$HERE/finish.sh" "$out" "$footage" || check_rc=$?
echo "cli-record: $out driver_rc=$rec_rc finish_rc=$check_rc"
[ "$rec_rc" = 0 ] && [ "$check_rc" = 0 ]
