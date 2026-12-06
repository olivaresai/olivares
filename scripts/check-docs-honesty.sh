#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Regression guard for C3/C6 documentation-honesty fixes. Fails CI if a
# public doc reintroduces an over-claim: (C3) the modules catalog claiming the
# actuation half is plain "v1" where the shipped binary 503s / deny-closes, or
# (C6) the gitops README asserting the Helm chart "is published" while the
# release is still DRAFT (no chart-v* tag cut). Pure content lint — no network.
#
# Updated 2026-09-24: the chart's publication is UNVERIFIED, not absent. This repository never ran
# its chart publisher (no chart-v* tag, no publisher run, no chart release asset), and the
# registry refuses the reads that could settle its side. So the Helm surfaces must say
# "unverified", may state an absence only within that demonstrated scope ("from this
# repository"), and the READMEs name the witness result `publication-unverified`.
#
# Updated 2026-06-08: the Actuate taxonomy is now three-way — `v1` (live in
# the default binary), `on-demand` (backend built and wired, deny-closed/degraded
# until an operator provisions it), and `seam` (no backend at all). The earlier
# guard asserted XVI voice = "v1 | v1" ("voice realtime dispatch is live"), but a
# stock `serve --seed-demo` boot WARNs "voice: no dispatcher wired … an approved
# open is declared, not actuated" — voice dispatch is deny-closed without
# OLIVARES_VOICE_DISPATCH_CONFIG, exactly like IV orchestration (both deny-closed).
# So voice is `on-demand`, not live, and the positive control moved to XI FinOps
# (budget enforcement is always wired in wire.go and denies at the cap with no
# operator config). The guard now enforces the verified truth, not the stale claim.
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
OVERVIEW="$ROOT/docs-site/src/content/docs/reference/modules/overview.md"

fail() { echo "docs-honesty: FAIL — $1" >&2; exit 1; }

# grep exits 0 (match), 1 (no match) and >=2 on ERROR. Every check below treated 1 and
# >=2 as the same answer, and the two shapes fail differently:
#
#   `grep -q X "$F" || fail "..."`        -> a TRUE diagnostic about the WRONG thing. With
#      a grep that exits 2 this gate said "overview.md lost the catalog layout", sending
#      a reader to fix a file that is perfectly fine.
#   `grep -Eq X "$F" && fail "..." || true` -> worse: the negative check is SKIPPED in
#      silence and the gate passes, because `&&` does not fire on 2 and `|| true` eats it.
#
# `has` keeps 0/1 as answers and turns anything else into a refusal that says the claims
# are unverified. Measured 2026-08-01 with a grep stub exiting 2.
has() { # has <grep-args...>  -> 0 match, 1 no match, exit 2 on tool failure
  # The status is captured on the SAME line as grep. Written as
  # `if grep "$@"; then return 0; fi` followed by `st=$?`, the `$?` read is the status
  # of the completed `if` (0 when the then-branch did not run), not of grep — which
  # reported every failure as "grep failed (exit 0)" and broke the gate outright.
  st=0
  grep "$@" || st=$?
  [ "$st" -eq 0 ] && return 0
  [ "$st" -eq 1 ] && return 1
  echo "docs-honesty: grep failed (exit $st) on: $*" >&2
  echo "  the documentation claims are UNVERIFIED — a tool failure, not a doc defect." >&2
  exit 2
}

# ---- C7: the first-hour pages are the check, and the English is US English -----------
# `task smoke:quickstart` runs the commands of the Quickstart and the two first-hour tutorials as
# written; it asserts no graph or drift counts. The access map and `olivares audit verify` are not
# what the old text said (EDITIONS.md M1, A2).
DOCS_EN="$ROOT/docs-site/src/content/docs"
c7_hits() { # c7_hits <ERE> <path...>: matching lines of the files that exist; exit 2 on a tool failure
  _re="$1"; shift
  for _p in "$@"; do
    [ -e "$_p" ] || continue
    _st=0
    if [ -d "$_p" ]; then
      # English pages only: the locales and the retired 2026-06 snapshot are other texts. C7X names a
      # file to skip (cli.md keeps the binary's own help strings in its generated region, cmd_finops.go).
      grep -rEIin --include='*.md' --include='*.mdx' --exclude="${C7X:-.none}" \
        --exclude-dir=2026-06 --exclude-dir=de --exclude-dir=es --exclude-dir=fr \
        --exclude-dir=ja --exclude-dir=ru --exclude-dir=zh -- "$_re" "$_p" || _st=$?
    else
      grep -EIin -- "$_re" "$_p" || _st=$?
    fi
    if [ "$_st" -ge 2 ]; then
      echo "docs-honesty: grep failed (exit $_st) on: $_p" >&2
      echo "  the first-hour and spelling claims are UNVERIFIED — a tool failure, not a doc defect." >&2
      exit 2
    fi
  done
}
c7_all_locales_hits() {
  _re="$1"; shift
  for _p in "$@"; do
    [ -e "$_p" ] || continue
    _st=0
    grep -rEIin --include='*.md' --include='*.mdx' --exclude-dir=2026-06 -- "$_re" "$_p" || _st=$?
    if [ "$_st" -ge 2 ]; then
      echo "docs-honesty: grep failed (exit $_st) on: $_p" >&2
      echo "  the first-hour and spelling claims are UNVERIFIED — a tool failure, not a doc defect." >&2
      exit 2
    fi
  done
}
[ -d "$DOCS_EN" ] || { echo "docs-honesty: $DOCS_EN is missing; the first-hour claims are UNVERIFIED." >&2; exit 2; }
# language-data-begin: localized doc pattern matching translated Business/audit verify wording
c7="$(c7_all_locales_hits '(GET /v1/audit/verify|audit verify)[^.。;；]*(requires?|erfordern|requieren|nécessitent|требуют|需要) *(Olivares AI )?Business|(GET /v1/audit/verify|audit verify)[^.。;；]*(Olivares AI )?Business[^.。;；]*必要' "$DOCS_EN")" || exit 2
# language-data-end
[ -z "$c7" ] || fail "a page lists \`olivares audit verify\` or \`GET /v1/audit/verify\` among what Business requires; every edition keeps it (EDITIONS.md A2) (C7a):
$c7"
c7="$(c7_hits 'fresh engine to a populated graph' "$DOCS_EN")" || exit 2
[ -z "$c7" ] || fail "a page sends the reader to the first-hour tutorial for a populated graph; the tutorial ends in a first session (C7b):
$c7"
# export-closure: absent-by-design docs/launch/RELEASE-CHECKLIST.md — graded only where present (c7_hits skips a missing file); the export withholds docs/launch
# export-closure: absent-by-design docs/launch/README.md — the same: graded only where present, withheld by the export
c7="$({
  c7_hits 'still asserts|binary.s numbers drift' "$ROOT/docs/launch/RELEASE-CHECKLIST.md"
  c7_hits 'still asserts the demo numbers' "$ROOT/docs/launch/README.md"
  c7_hits "documentation page's hero" "$ROOT/Taskfile.yml" "$ROOT/scripts/quickstart-argv-smoke.sh"
})" || exit 2
[ -z "$c7" ] || fail "a file says \`task smoke:quickstart\` asserts the demo numbers or boots the old hero; it runs the pages' own commands (C7c):
$c7"
c7="$(C7X=cli.md c7_hits 'behaviour|organisation|licen[c]e|labell|centre|programme|honour|defence|catalogu|modelled|(standard|normal|summar|recogn|author)is(e|ed|es|ing|ation)' "$DOCS_EN")" || exit 2
[ -z "$c7" ] || fail "an English page uses a British spelling; the public text is US English (C7d):
$c7"

# ---- C3: modules catalog keeps the honest Actuate column ---------------------
# Re-baselined 2026-07-03: #136 replaced the two-half
# `| Govern/Observe | Actuate |` shorthand with a grouped
# `| Module | Actuate | Purpose |` catalog. The guard now asserts the SAME
# honesty facts against that layout (the earlier patterns silently rotted —
# this script was unwired until added the lint:docs-honesty target).
[ -f "$OVERVIEW" ] || fail "missing $OVERVIEW"
has -q '| Module | Actuate | Purpose |' "$OVERVIEW" \
  || fail "overview.md lost the '| Module | Actuate | Purpose |' catalog layout — the honest Actuate column must not disappear (C3)"
# VII deploy and X models must NOT claim live actuation: apply/retire and model
# execution return 503 until an operator provisions them. Deploy is Business:
# Community answers 501, and the row must say so.
has -Eq '^\| \[?Deployment & integration\]?[^|]*\| Olivares AI Business, on-demand \(503\) \|[^|]*Olivares AI Community answers `501`' "$OVERVIEW" \
  || fail "overview.md row VII (deploy) must mark Actuate as 'Olivares AI Business, on-demand (503)' and say 'Olivares AI Community answers \`501\`' — deploy is a Business feature, and in Business apply/retire returns 503 until an executor is provisioned (C3)"
has -Eq '^\| \[?Model & provider management\]?[^|]*\| on-demand \(503\) \|' "$OVERVIEW" \
  || fail "overview.md row X (models) must mark Actuate as 'on-demand (503)' — model execution 503s until an inference credential is provisioned (C3)"
# IV orchestration fire and XVI voice dispatch are deny-closed until a
# dispatcher is provisioned.
has -Eq '^\| \[?Orchestration & A2A\]?[^|]*\| on-demand \|' "$OVERVIEW" \
  || fail "overview.md row IV (orchestration) must mark Actuate as 'on-demand' (fire is deny-closed until a dispatcher is provisioned) (C3)"
has -Eq '^\| \[?Voice & realtime agents\]?[^|]*\| on-demand \|' "$OVERVIEW" \
  || fail "overview.md row XVI (voice) must mark Actuate as 'on-demand' — voice dispatch is deny-closed until a dispatcher is provisioned, exactly like IV orchestration (C3)"
if has -Eq '^\| \[?(Deployment & integration|Voice & realtime agents|Orchestration & A2A)\]?[^|]*\| live \|' "$OVERVIEW"; then
  fail "overview.md marks deploy/voice/orchestration Actuate as 'live' — they are on-demand and must not claim live actuation (C3)"
fi
# Positive control: a genuinely-live actuation module must still read 'live', so
# the fix cannot over-correct into hiding real actuation. FinOps budget
# enforcement is always wired (wire.go) and denies at the cap with no operator
# config.
has -Eq '^\| \[?Cost & AI FinOps\]?[^|]*\| live \|' "$OVERVIEW" \
  || fail "overview.md row XI (finops) must keep Actuate 'live' — budget enforcement denies at the cap with no provisioning (C3)"

# ---- Engineer: the commercial license and the signed release channel; email support is Business only ----
# Product decision of 2026-11-15: an Engineer license is the commercial
# license plus the signed release channel, and email support is Business only. docs/editions.md
# keeps one "License and support" row for Engineer and none that gives Engineer email support.
EDITIONS_MD="$ROOT/docs/editions.md"
[ -f "$EDITIONS_MD" ] || fail "missing $EDITIONS_MD"
has -Eq '^\| License and support \|[^|]*[Cc]ommercial license[^|]*signed release channel[^|]*\| (Olivares AI )?Engineer \|' "$EDITIONS_MD" \
  || fail "docs/editions.md needs a 'License and support' row placed at Engineer that names the commercial license and the signed release channel"
has -Eq '^\| License and support \|[^|]*email support[^|]*\| (Olivares AI )?Business: base line \|' "$EDITIONS_MD" \
  || fail "docs/editions.md must keep business-hours email support in the 'License and support' row placed at Business: base line"
if has -Eq '^\| License and support \|[^|]*email support[^|]*\| (Olivares AI )?(Community|Engineer) \|' "$EDITIONS_MD"; then
  fail "docs/editions.md gives email support to Community or Engineer; email support is Business only"
fi
ENGINEER_SUMMARY="$(sed -n '/console-engineer-summary:start/,/console-engineer-summary:end/p' "$EDITIONS_MD")" || {
  echo "docs-honesty: sed could not read docs/editions.md; the Engineer summary is UNVERIFIED" >&2
  exit 2
}
case "$ENGINEER_SUMMARY" in
  *"Commercial license and signed release channel."*) ;;
  *) fail "the Engineer summary in docs/editions.md must keep the line 'Commercial license and signed release channel.'" ;;
esac
case "$ENGINEER_SUMMARY" in
  *[Ss]upport*) fail "the Engineer summary in docs/editions.md names support; email support is Business only" ;;
esac
if has -Eq 'Business or[[:space:]]+Enterprise\.[[:space:]]*$|^If you need a \*\*commercial license\*\* \(a private exception to the AGPL\), Business or$' "$ROOT/SUPPORT.md"; then
  fail "SUPPORT.md says a commercial license comes with Business or Enterprise only; Engineer includes it"
fi

# ---- No pipe into a shell ----------------------------------------------
# security-hardening.md and verify-a-release.md say "Never `curl | bash`": download, verify,
# then run. No docs-site page may pipe a download into a shell, and INSTALL.md and the READMEs
# may not pipe a branch head (unsigned, mutable) into one. INSTALL.md keeps its generic
# installer's HTTPS convenience line on purpose: it is marked not qualified and says the pipe
# does not pre-verify the script. Line-based: a pipe continued onto the next line is not seen.
PIPE_SH='\|[[:space:]]*(sudo([[:space:]]+-[^[:space:]|]*)*[[:space:]]+)?(/usr)?(/bin/)?(ba|da|k|z)?sh([^[:alnum:]_.-]|$)'
README_FILES="$ROOT/README.md"
for f in "$ROOT"/README.??.md "$ROOT"/docs/i18n/README.*.md; do
  [ -f "$f" ] && README_FILES="$README_FILES $f"
done
if has -rnE "(curl|wget)[[:space:]]+[^|[:space:]][^|]*$PIPE_SH" "$ROOT/docs-site/src/content/docs"; then
  fail "a docs page pipes a download into a shell (above); show download, verify, then run"
fi
# shellcheck disable=SC2086 # one argument per README path
if has -nE "(curl|wget)[^|]*/(main|master)/[^|]*$PIPE_SH" "$ROOT/INSTALL.md" $README_FILES; then
  fail "INSTALL.md or a README pipes a branch head into a shell (above); show download, verify, then run"
fi

# ---- A README installs only what it verified -------------------------------
# The READMEs say each method verifies what it downloads before it installs it. Within one code
# block, a release package install must follow both `cosign verify-blob` (the signed checksums)
# and `sha256sum -c` (the package against them), and `docker run` must follow `cosign verify
# "$img"` and run that verified digest, never a tag. Line-based, like the pipe rule above.
# shellcheck disable=SC2086 # one argument per README path
UNVERIFIED="$(awk '
  FNR == 1 || /^```/ { blob = sum = img = run = 0 }
  /^```/ { next }
  /cosign verify-blob / { blob = 1 }
  /sha256sum -c/ { sum = 1 }
  /cosign verify "\$img"/ { img = 1 }
  /(dpkg -i|rpm -i|apk add|apt-get install|dnf install|pacman -U)[^|]* (\.\/)?olivares_/ && !(blob && sum) { print FILENAME ":" FNR ": " $0 }
  /docker run / { run = 1; if (!img) print FILENAME ":" FNR ": " $0 }
  run && /olivaresai\/olivares:/ { print FILENAME ":" FNR ": " $0 }
' $README_FILES)" || {
  echo "docs-honesty: awk could not read the READMEs; their install blocks are UNVERIFIED" >&2
  exit 2
}
if [ -n "$UNVERIFIED" ]; then
  printf '%s\n' "$UNVERIFIED" >&2
  fail "a README installs a download it did not verify (above); verify the signed checksums and the file, or the image digest, first"
fi

# ---- A documented docker run starts sessions ---------------------------------
# Docker's default seccomp profile refuses the user and network namespaces a session needs, and
# so does its default AppArmor profile where AppArmor controls user namespaces (Debian 13 and
# Ubuntu 24.04 measured), so an engine started without the shipped profiles fails every session
# at launch. Every documented `docker run` that serves the engine carries the seccomp profile
# Compose uses, read from the image, and the AppArmor selection ($apparmor) its block makes.
# On a server of two or more people a session mounts a /proc of its own, which the kernel
# refuses while Docker covers entries of the container's /proc, so every such `docker run`
# also carries --security-opt systempaths=unconfined, as Compose does.
# The loopback demo (--seed-demo) and an elided `docker run ...` are not installs.
# The docs-site paths have no blanks, so the find output splits into one argument per page.
DOCS_PAGES="$(find "$ROOT/docs-site/src/content/docs" -type f \( -name '*.md' -o -name '*.mdx' \))" || {
  echo "docs-honesty: find could not list the docs-site pages; their docker run lines are UNVERIFIED" >&2
  exit 2
}
# ---- A .deb install refreshes the package lists first --------------------------
# A freshly provisioned Debian or Ubuntu machine (a cloud image, a new container) has empty package
# lists, so `apt-get install ./olivares_*.deb` cannot resolve the package's dependencies (git, apparmor)
# and installs nothing. Within one code block, an apt install of a local olivares .deb must follow
# `apt-get update` (or `apt update`), on an earlier line or earlier on the same one; an update after the
# install refreshes nothing. Line-based, like the
# rules above; the dnf, zypper, apk and pacman installs resolve from the files they are given or
# refresh their own metadata.
# shellcheck disable=SC2086 # one argument per page, as above
NO_UPDATE="$(awk '
  BEGIN {
    UPD = "(^|[^[:alnum:]_-])apt(-get)?[[:space:]]+update([^[:alnum:]_-]|$)"
    INS = "(^|[^[:alnum:]_-])apt(-get)?[[:space:]]+(-[^[:space:]]+[[:space:]]+)*install[[:space:]][^|]*([.][/]|[[:space:]])olivares_[^[:space:]]*[.]deb"
  }
  FNR == 1 { fence = upd = 0 }
  /^[ \t]?[ \t]?[ \t]?```/ { fence = !fence; upd = 0; next }
  !fence { next }
  {
    # The update counts when an earlier line of the block ran it, or when it stands before the install on this line.
    at = match($0, UPD) ? RSTART : 0
    if (match($0, INS) && !upd && !(at && at < RSTART)) print FILENAME ":" FNR ": " $0
    if (at) upd = 1
  }' $README_FILES "$ROOT/INSTALL.md" "$ROOT/docs/UPGRADE-AND-ROLLBACK.md" $DOCS_PAGES)" || {
  echo "docs-honesty: awk could not read the install docs; their .deb install blocks are UNVERIFIED" >&2
  exit 2
}
if [ -n "$NO_UPDATE" ]; then
  printf '%s\n' "$NO_UPDATE" >&2
  fail "a documented .deb install does not run apt-get update first (above); on a machine with empty package lists apt cannot install the package's dependencies"
fi

# shellcheck disable=SC2086 # one argument per page, as above
NO_SECCOMP="$(awk '
  function done() {
    if (cmd ~ / serve( |$)/ && cmd !~ /--seed-demo/ && cmd !~ /docker run \.\.\. / &&
        (cmd !~ /--security-opt[ =]seccomp=olivares-sessions\.json/ || cmd !~ /\$apparmor/ ||
         cmd !~ /--security-opt[ =]systempaths=unconfined/)) print start
    cmd = ""
  }
  FNR == 1 { cmd = "" }
  cmd == "" && /docker run / { start = FILENAME ":" FNR ": " $0; cmd = " " }
  cmd != "" { cmd = cmd " " $0; if ($0 !~ /\\$/) done() }
' $README_FILES "$ROOT/INSTALL.md" "$ROOT/docs/UPGRADE-AND-ROLLBACK.md" \
    "$ROOT/packaging/docker/dockerhub-overview.md" $DOCS_PAGES)" || {
  echo "docs-honesty: awk could not read the install docs; their docker run lines are UNVERIFIED" >&2
  exit 2
}
if [ -n "$NO_SECCOMP" ]; then
  printf '%s\n' "$NO_SECCOMP" >&2
  fail "a documented docker run serves the engine without the session profiles or with its /proc covered (above); add --security-opt seccomp=olivares-sessions.json \$apparmor, read from the image as INSTALL.md, Docker shows, and --security-opt systempaths=unconfined"
fi

# ---- A documented server comes back after a reboot ----------------------------
# IT keeps the server running: the packages' unit is enabled and Compose declares
# `restart: unless-stopped`, so a documented `docker run` that serves the engine detached declares
# the same policy, or the server stays down after the host reboots until someone starts it by
# hand. check-docker-run-restart.awk reads each command of a code block (fenced, indented or <pre>)
# or a code span of prose, as Markdown shows it (comments dropped, continued lines joined, options in
# any order; its cases: test-docker-run-restart.sh). A one-off container (--rm) and the loopback demo
# are not servers.
# shellcheck disable=SC2086 # one argument per page, as above
NO_RESTART="$(awk -f "$ROOT/scripts/check-docker-run-restart.awk" \
    $README_FILES "$ROOT/INSTALL.md" "$ROOT/docs/UPGRADE-AND-ROLLBACK.md" \
    "$ROOT/packaging/docker/dockerhub-overview.md" $DOCS_PAGES)" || {
  echo "docs-honesty: awk could not read the install docs; their docker run restart policies are UNVERIFIED" >&2
  exit 2
}
if [ -n "$NO_RESTART" ]; then
  printf '%s\n' "$NO_RESTART" >&2
  fail "a documented docker run serves the engine detached with no restart policy (above); add --restart unless-stopped, as Compose declares, so the server comes back after a reboot"
fi

# ---- A documented container names the address people open ---------------------
# Inside a container the engine sees only the container's own name and addresses, so the certificate
# it mints, the address it prints and its passkeys name the host only through OLIVARES_PUBLIC_URL (the
# packages qualify the host's own name). A documented `docker run` that serves the engine on every host
# interface passes it with -e; a page that creates a Compose deployment writes it into .env (or exports
# it) before its first `up`. check-docker-run-restart.awk -v rule=public-url reads the commands as the
# restart rule above does; the install pages are judged on every `up`, any other page when it clones
# the repository or copies .env.example (its cases: test-docker-run-restart.sh).
# The install pages of the docs site, in every language (none in a tree without the site).
INSTALL_PAGES="$(find "$ROOT/docs-site/src/content/docs" -type f \( -path '*/how-to/docker-deployment.md' \
    -o -path '*/how-to/self-hosting.md' -o -path '*/tutorials/getting-started/docker-compose.mdx' \) 2>/dev/null)" || true
# shellcheck disable=SC2086 # one argument per page, as above
NO_PUBLIC_URL="$(awk -v rule=public-url -f "$ROOT/scripts/check-docker-run-restart.awk" \
    $README_FILES "$ROOT/INSTALL.md" "$ROOT/docs/UPGRADE-AND-ROLLBACK.md" \
    "$ROOT/packaging/docker/dockerhub-overview.md" "$ROOT/deploy/compose/README.md" $DOCS_PAGES &&
  awk -v rule=public-url -v install_pages=1 -f "$ROOT/scripts/check-docker-run-restart.awk" \
    $README_FILES "$ROOT/INSTALL.md" "$ROOT/deploy/compose/README.md" $INSTALL_PAGES)" || {
  echo "docs-honesty: awk could not read the install docs; whether their containers name the public address is UNVERIFIED" >&2
  exit 2
}
if [ -n "$NO_PUBLIC_URL" ]; then
  printf '%s\n' "$NO_PUBLIC_URL" | sort -u >&2
  fail "a documented container serves the engine on every interface without the address people open (above); pass -e OLIVARES_PUBLIC_URL=\"https://\$(hostname -f):8443\" to docker run, or write it into deploy/compose/.env before the first up, as README.md, Docker and Docker Compose do"
fi

# ---- A documented license command runs as an account that can read the data directory ----
# On a deb or rpm install /var/lib/olivares belongs to the service account olivares (0750), and the
# license commands read it before they write (the trust document, the installed license): run by
# the person's own account they are refused. A documented `olivares license install|uninstall|
# status|trust …|connect …` against that directory runs with sudo (root, which hands what it writes
# to that account) or sudo -u olivares, in a fenced code block.
# shellcheck disable=SC2086 # one argument per page, as above
NO_SUDO_LICENSE="$(awk '
  FNR == 1 { f = 0 }
  /^[ \t]*(```|~~~)/ { f = !f; next }
  f && /(^|[;&|][ \t]*|^[ \t]+)olivares license (install|uninstall|status|trust (set|fence|retire|show)|connect [a-z-]+)( |$).*--data-dir[ =]\/var\/lib\/olivares/ { print FILENAME ":" FNR ": " $0 }
' $README_FILES "$ROOT/INSTALL.md" "$ROOT/docs/UPGRADE-AND-ROLLBACK.md" $DOCS_PAGES)" || {
  echo "docs-honesty: awk could not read the install docs; whether their license commands can read the data directory is UNVERIFIED" >&2
  exit 2
}
if [ -n "$NO_SUDO_LICENSE" ]; then
  printf '%s\n' "$NO_SUDO_LICENSE" >&2
  fail "a documented license command reads /var/lib/olivares as the person's own account, which a package install refuses (above); run it with sudo, or as the service account (sudo -u olivares … - < file), as how-to/install-a-license.md does"
fi

# ---- supply-chain wording honesty ------------------------------------
LIVE_FILES="$(mktemp)"
SLSA_HITS="$(mktemp)"
FIPS_RAW_HITS="$(mktemp)"
FIPS_HITS="$(mktemp)"
trap 'rm -f "$LIVE_FILES" "$SLSA_HITS" "$FIPS_RAW_HITS" "$FIPS_HITS"' EXIT HUP INT TERM

collect_live_files() {
  find "$ROOT" -maxdepth 1 -type f \( -name '*.md' -o -name '*.yaml' -o -name '*.yml' \) \
    ! -name 'ESTADO-PROYECTO.md' ! -name 'CHANGELOG.md'
  find "$ROOT/docs" -maxdepth 1 -type f -name '*.md' ! -name '[0-9][0-9]-*.md'

  for dir in \
    "$ROOT/docs/trust" \
    "$ROOT/docs/ai-context" \
    "$ROOT/docs/launch" \
    "$ROOT/docs-site/src/content" \
    "$ROOT/web/src" \
    "$ROOT/deploy" \
    "$ROOT/packaging" \
    "$ROOT/scripts" \
    "$ROOT/.github"; do
    [ -d "$dir" ] || continue
    find "$dir" -type f ! -path '*/node_modules/*' ! -path '*/dist/*'
  done
}

format_hits() {
  while IFS= read -r line; do
    case "$line" in
      "$ROOT"/*) printf '%s\n' "${line#$ROOT/}" ;;
      *) printf '%s\n' "$line" ;;
    esac
  done < "$1"
}

collect_live_files | sort -u > "$LIVE_FILES"

SLSA_PATTERN='SLSA[- ]?L(evel[- ]?)?''3|SLSA[- ]?Build[- ]?Level[- ]?''3|SLSA compl''iant'
FIPS_PATTERN='FIPS[- ]?(140-3[- ]?)?(valid''ated|cert''ified)'
FIPS_CONTEXT_PATTERN='module|#5247|v1\.0\.0|CMVP|not.{0,20}valid''ated'

# grep exits 0 with matches, 1 with none, and >=2 on ERROR — an unreadable file, a
# vanished path, a build whose -E cannot compile the pattern. Until 2026-08-01 both
# loops below ended in `|| true`, which made those three outcomes one outcome: a file
# the scanner could not read was counted as a file containing no unnormalized claim,
# and the gate printed "docs-honesty: OK". Measured by planting an unnormalized
# build-level claim in a live doc: readable, the gate failed and named it; with the file
# at mode 000, the gate passed. A claim gate that cannot read a file must not vouch for
# it. (The planted string is not reproduced here: scripts/ is itself scanned, which is
# why every pattern above is split with quotes.)
# -H forces the filename onto every hit. Invoked one file at a time, GNU grep omits it,
# so the hits files held bare "<lineno>:<text>" and format_hits() — whose whole job is to
# strip the "$ROOT/" prefix — had nothing to strip. A gate that reports an unnormalized
# claim without naming the document it is in sends the reader hunting.
scan_file() { # scan_file <pattern> <file> <hits-file>
  grep -HEIn "$1" "$2" >> "$3" || {
    st=$?
    [ "$st" -eq 1 ] || {
      echo "docs-honesty: could not scan $2 (grep exit $st); the wording is UNVERIFIED." >&2
      exit 2
    }
  }
}

scanned=0
while IFS= read -r file; do
  scan_file "$SLSA_PATTERN" "$file" "$SLSA_HITS"
  scanned=$((scanned + 1))
done < "$LIVE_FILES"

[ "$scanned" -gt 0 ] || {
  echo "docs-honesty: the live-file collection produced nothing to scan; UNVERIFIED." >&2
  exit 2
}

[ ! -s "$SLSA_HITS" ] || fail "supply-chain wording has unnormalized SLSA claims:
$(format_hits "$SLSA_HITS")"

while IFS= read -r file; do
  scan_file "$FIPS_PATTERN" "$file" "$FIPS_RAW_HITS"
done < "$LIVE_FILES"

if [ -s "$FIPS_RAW_HITS" ]; then
  grep -Eiv "$FIPS_CONTEXT_PATTERN" "$FIPS_RAW_HITS" > "$FIPS_HITS" || true
fi

[ ! -s "$FIPS_HITS" ] || fail "supply-chain wording has unanchored FIPS validation claims:
$(format_hits "$FIPS_HITS")"

# ---- C15-P10: no published copy invents an approver that the engine does not require ----
# Measured on 2026-08-19: `docs-site/.../kill-switch-drill.md:17` promised
# «(two distinct humans, then a post-review by a third)», and the engine does NOT require a third:
# `modules/governance/risktier.go:52` sets `criticalApprovalFloor = 2`, and the post-review is a
# reminder FINDING after the commit (`modules/governance/sweep.go:164`), not an approval.
# The evidence pack exists; the third approver does not. The file's own description already said the
# right thing («the incident leaves an evidence pack»), so the copy contradicted itself.
#
# ⭐ THE FLOOR IS READ FROM THE CODE, it is not written here. If someone raises the floor to 3, this rule
# stops applying BY ITSELF instead of becoming a guardian that lies in the other direction, which is
# exactly how the figures in prose that this repository has been correcting all day age.
FLOOR_SRC="modules/governance/risktier.go"
floor="$(grep -oE 'criticalApprovalFloor = [0-9]+' "$FLOOR_SRC" 2>/dev/null | grep -oE '[0-9]+$' | head -1)"
case "$floor" in
  ''|*[!0-9]*)
    echo "docs-honesty: could not read criticalApprovalFloor in $FLOOR_SRC" >&2
    echo "  The engine's approval minimum is required to check the wording: COULD NOT CHECK, not a pass." >&2
    exit 2
    ;;
esac
if [ "$floor" -lt 3 ]; then
  # ⛔ AND IN THE SIX LANGUAGES, because the English pattern does NOT see them and that was MEASURED. On 2026-08-19
  # this script answered «OK across 3072 live files» with the false claim reintroduced in
  # Japanese: a mutation made before writing this line, not assumed. `lint:translation-drift`
  # does not catch it either: it measures staleness, not claims. A gate that says «3072 files» and only
  # knows how to read one of seven languages labels as covered what it does not look at.
  #
  # The six wordings come from the PR that withdrew them, not from a translation invented here.
  # ⚠ AND THIS IS NOT COMPLETE BY CONSTRUCTION: a future translation may say it another way.
  # It is a verified floor, not a ceiling; the ceiling would be comparing MEANING, which no grep does.
  if has -rniE 'post.?review by a third|third approver|approval (from|by) a third|durch einen dritten|por un tercero|par un troisième|三人目|由第三人|третьим лицом|третьего' \
      docs-site/src/content/ docs/ web/src/ README.md; then
    fail "published wording promises a third approver, but the engine requires $floor
  ($FLOOR_SRC: criticalApprovalFloor). Post-review is a reminder after the commit,
  rather than an approval; presenting it as a control promises a nonexistent requirement."
  fi
fi

# ---- C6c: no remote chart COMMAND on a published doc (2026-09-24) -----------
# While the chart's publication is unverified, a remote `helm install|upgrade|pull|show|template
# … oci://ghcr.io/olivaresai/charts` command is a claim that the chart can be pulled, wherever a
# reader copies it from: the root READMEs, INSTALL.md, the chart README, the gitops README and
# every doc under docs/ that the export publishes. The command shape is matched, with a command
# wrapped over `\` continuations joined first; the coordinate alone is not a claim (INSTALL.md
# names it to say it is unverified). Limits, stated: a CRLF continuation is not joined; a `#` or
# `|` between the verb and the coordinate ends the match; a command assembled from variables is
# not seen; under docs/ only md, mdx and txt are read. A symlinked entry is a document too: the
# curation decides on its own path first, and it is read only when it resolves to a regular file
# inside the tree that the export also publishes. C6c does not read the witness, so a published
# chart would need this rule changed with it.
#
# export-closure: absent-by-design scripts/export-public.sh — DATA, read and never run: its
# *_BLOCK and DOCS_KEEP lists say which docs the export drops, by the rule the export applies.
# In a public export it is absent and every doc present counts as published (over-reports, never
# under-reports). A curation this reader cannot follow is UNVERIFIED, never "all published".
REMOTE_CMD_RX='helm[ 	]+(install|upgrade|pull|show|template)[^|#]*oci://ghcr[.]io/olivaresai/charts'
EXPORTER="$ROOT/scripts/export-public.sh"
C6C="$(mktemp -d)"
trap 'rm -rf "$LIVE_FILES" "$SLSA_HITS" "$FIPS_RAW_HITS" "$FIPS_HITS" "$C6C"' EXIT HUP INT TERM
c6c_unverified() { echo "docs-honesty: $1; the remote-command claims are UNVERIFIED." >&2; exit 2; }
: > "$C6C/curation"
if [ -e "$EXPORTER" ] || [ -L "$EXPORTER" ]; then
  [ -r "$EXPORTER" ] || c6c_unverified "cannot read $EXPORTER (which docs the export publishes)"
  if has -Eq '^[[:space:]]*[A-Z_]+(_BLOCK|_KEEP)\+=' "$EXPORTER"; then
    c6c_unverified "$EXPORTER: a curation list is appended to"
  fi
  # The grammar is check-emitted-urls.sh's publication_rule(), no wider: each list is defined
  # once, at the start of a line, as `NAME=()` or as `NAME=(` whose body closes on a line that
  # starts with `)`. Inline, indented, repeated, appended or open lists are UNVERIFIED.
  awk -v names='TOP_BLOCK DOCS_BLOCK SCRIPTS_BLOCK GITHUB_BLOCK COMMERCIAL_BLOCK MISC_BLOCK DOCS_KEEP' '
    BEGIN { n = split(names, l, " "); for (i = 1; i <= n; i++) want[l[i]] = 1 }
    {
      line = $0; sub(/^[ \t]+/, "", line)
      if (match(line, /^[A-Z_]+[+]?=/)) {
        name = substr(line, 1, RLENGTH); plus = (name ~ /[+]=$/); sub(/[+]?=$/, "", name)
        if (name in want) {
          if (plus || k != "") exit 3
          seen[name]++
          if ($0 == name "=(") { k = (name == "DOCS_KEEP") ? "K" : "B"; next }
          if (index($0, name "=()") == 1) next
          exit 3
        }
      }
    }
    k != "" && /^\)/ { k = ""; next }
    k != "" { sub(/#.*/, ""); for (i = 1; i <= NF; i++) print k, $i }
    END { if (k != "") exit 3; for (x in want) if (seen[x] != 1) exit 3 }
  ' "$EXPORTER" > "$C6C/curation" \
    || c6c_unverified "$EXPORTER: a curation list is written in a form this reader does not follow (inline, indented, defined twice, appended to or left open)"
  if has -Ev '^[BK] [A-Za-z0-9._/@+*-]+$' "$C6C/curation" > /dev/null; then
    c6c_unverified "$EXPORTER: a curation entry this reader cannot match as the shell does"
  fi
  has -q '^B docs' "$C6C/curation" || c6c_unverified "$EXPORTER: no curation entry reaches docs/"
fi
c6c_published() { # c6c_published <path from ROOT>: 0 when the export publishes it
  if has -qxF "K $1" "$C6C/curation"; then return 0; fi
  while read -r kind entry; do
    [ "$kind" = B ] || continue
    # The entry IS a glob, matched as the export matches it.
    case "$1" in $entry | $entry/*) return 1 ;; esac
  done < "$C6C/curation"
  return 0
}
C6C_ROOT="$(readlink -f -- "$ROOT")" || c6c_unverified "cannot resolve $ROOT"
{
  # shellcheck disable=SC2086 # one argument per README path
  for f in $README_FILES "$ROOT/INSTALL.md"; do
    if [ -e "$f" ] || [ -L "$f" ]; then printf '%s\n' "$f"; fi
  done
  find "$ROOT/docs" \( -type f \( -name '*.md' -o -name '*.mdx' -o -name '*.txt' \) -o -type l \) -print
} > "$C6C/docs" || c6c_unverified "cannot enumerate the READMEs, INSTALL.md, the chart and gitops READMEs and docs/"
: > "$C6C/hits"
while IFS= read -r f; do
  rel="${f#"$ROOT"/}"
  # The curation decides first: a curated-out path is never read, whatever it points to.
  c6c_published "$rel" || continue
  if [ -L "$f" ]; then
    # A linked directory is not walked (no loop, no escape), so what it holds is unread.
    [ ! -d "$f" ] || c6c_unverified "$rel is a linked directory; the census does not follow it"
    case "$f" in *.md | *.mdx | *.txt) ;; *) continue ;; esac
    [ -e "$f" ] || c6c_unverified "$rel is a dangling link; a document the census cannot read"
    target="$(readlink -f -- "$f")" || c6c_unverified "cannot resolve the link $rel"
    case "$target" in "$C6C_ROOT"/*) ;; *) c6c_unverified "$rel resolves outside the tree; $target is not read" ;; esac
    [ -f "$target" ] || c6c_unverified "$rel does not resolve to a regular document"
    c6c_published "${target#"$C6C_ROOT"/}" \
      || c6c_unverified "$rel resolves to curated-out content; it is not read, and in the export the link dangles"
  fi
  awk -v rel="$rel" -v rx="$REMOTE_CMD_RX" '
    { if (buf == "") start = FNR }
    /\\$/ { buf = buf substr($0, 1, length($0) - 1) " "; next }
    { buf = buf $0; if (buf ~ rx) print rel ":" start ": " buf; buf = "" }
    END { if (buf != "" && buf ~ rx) print rel ":" start ": " buf }
  ' "$f" >> "$C6C/hits" || c6c_unverified "could not read $rel"
done < "$C6C/docs"
[ ! -s "$C6C/hits" ] || fail "a published doc offers a remote chart command while the chart's publication is unverified (C6c):
$(cat "$C6C/hits")"

echo "docs-honesty: OK across $scanned live files (first-hour promises and US spelling + C3 modules catalog + chart publication where shipped + supply-chain wording)"
