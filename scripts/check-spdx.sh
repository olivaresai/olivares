#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# REUSE-IgnoreStart
# (This script legitimately contains the string SPDX-License-Identifier in its
#  comments, echoes and regexes; the marker above/below stops `reuse lint` from
#  mis-parsing those as license declarations. The file's own license is the
#  header two lines up, outside this block.)
#
# check-spdx.sh — verify every source file carries the correct SPDX header.
#
# COVERAGE — AND WHY IT IS NO LONGER AN ALLOWLIST OF EXTENSIONS (2026-08-14).
#
# This gate used to enumerate the extensions it wanted ('*.go' '*.ts' '*.js' …) and
# everything else was NOT SOURCE **by default, in silence**. That shape fails open, and it
# had already failed open twice:
#   * 2026-08-01: shell was missing, so two tracked scripts were invisible and the count did
#     not move when they landed.
#   * 2026-08-14: `.mjs` and `.cjs` were missing — 44 tracked files. Measured with the SAME
#     200 bytes (a LicenseRef-Olivares-Commercial header inside AGPL web/): as `web/x.js`
#     the gate answered `MISMATCH … rc=1`; renamed `web/x.mjs`, `web/x.cjs`, `web/x.mts` or
#     `web/x.cts`, all four answered `SPDX check OK: 4855 source files … rc=0`. One live
#     offender was sitting in that blind spot: scripts/gen-dodo-product-art.mjs declares
#     LicenseRef-Olivares-Internal in a zone the frontier maps to AGPL-3.0-only.
#     THE FIX FIRST WRITTEN HERE FOR IT — "the licence is what is wrong, rewrite the header
#     to AGPL-3.0-only" — WAS RETRACTED THE SAME DAY, by READING the file instead of the map.
#     It is the named debt D-2 below, and the reason is in it: relicensing that file would
#     have published the commercial price table it carries.
#
# Adding `.mjs` and `.cjs` to the old list would have fixed those 44 files and left the
# CLASS untouched: the next `.vue`, `.rs`, `.kt` or `.svelte` would be invisible on arrival,
# with nobody deciding anything — the same way a glob never expires (see D-1 below).
#
# So the list stopped being "what I look at" and became a THREE-WAY CLASSIFICATION of every
# tracked path, in classify() below:
#     source  -> the header is read and must match the module map
#     data    -> declared NOT source ON PURPOSE, with the reason written next to it
#     unknown -> THE GATE REFUSES TO RULE (exit 2) and names the extension
# Silence no longer means "not source"; silence now means STOP. The list can still go short,
# but it can no longer go short QUIETLY: the day an extension this file has never seen lands
# in the tree, the gate stops and makes a human write down which of the two buckets it is in.
# That is the only property that does not expire, because it does not depend on this file's
# author having predicted the language.
#
# The two directions the enumeration can break are covered by two different guards, because
# one cannot see the other: a NEW extension is caught by the `unknown` bucket, and a
# COLLAPSE of the enumeration itself (the walk breaking, the wrong root) is caught by the
# dated population floor at the bottom. Neither is a substitute for the other.
#
# License frontier (LICENSING.md — open core; the commercial enterprise edition ships separately):
#   core/  modules/  web/        => AGPL-3.0-only      (product, copyleft)
#   terraform-provider-olivares/ => AGPL-3.0-only      (first-party manage-as-code binary)
#   operator/                    => AGPL-3.0-only      (first-party K8s Operator, SCP-10)
#   sdk/   connectors/           => Apache-2.0         (permissive ecosystem)
#   clients/                     => Apache-2.0         (client SDKs + generator)
#   commercial/                  => LicenseRef-Olivares-Commercial (internal fulfilment backend; never exported)
#   cloud/                       => LicenseRef-Olivares-Commercial (cloud control plane; separate Go module)
#   cmd/                         => AGPL-3.0-only, WITHOUT EXCEPTION AS A RULE (see the debt below)
#
# THE RULE THAT USED TO BE HERE, AND WHY IT IS GONE (2026-08-08).
# This map carried `cmd/*/*_enterprise.go => LicenseRef-Olivares-Commercial`, described as
# "enterprise seam impls that live in cmd/ when enterprise/ is absent". It was not a
# description of the frontier; it was a HOLE IN IT with a comment on it. Two consequences,
# both measured:
#   * `task lint:spdx` was GREEN with 405 lines of commercial engine under cmd/ — the licence
#     gate had been TOLD that was correct, so it was not failing to notice.
#   * Commercial implementation stays in the private repository, outside public source.
# A GLOB NEVER EXPIRES: while that arm existed, the next `cmd/*/*_enterprise.go` would be
# blessed on arrival, with nobody deciding anything. What replaces it is ONE named path with
# a date and a reason, and a ratchet that makes it fail once its subject is gone.
#
# - Walks EVERY tracked path and classifies it (classify(), below).
# - Skips vendor/, node_modules/, dist/, build output, and generated files
#   (*.gen.go *_gen.go *.pb.go *_pb.go *.gen.ts, files marked
#    "Code generated ... DO NOT EDIT" or "@generated").
# - Verifies each file has a license identifier AND that it matches the module
#   the file lives in.
# - Verifies the copyright holder (the registered word mark, EUTM 019380363): every
#   `SPDX-FileCopyrightText` header line in the first 30 lines of a file it walks names «Olivares AI»,
#   and every source file it checks carries one. The only other holders are the exceptions named
#   one path at a time in .github/ci/spdx-holders.tsv (and, in the development tree, .github/ci/spdx-holders-hub.tsv):
#   third-party files that keep their authors, and files whose bytes are frozen. See check_holders().
# - Exits non-zero, listing every offender (MISSING / MISMATCH / ORPHAN / HOLDER).
#
# Strict POSIX sh (runs under dash/busybox); no Node or Go runtime required.
# Filenames containing newlines are unsupported (pathological, policy-rejected).
#
# Usage:  scripts/check-spdx.sh [root]   (root defaults to repo root / CWD)
#         scripts/check-spdx.sh --files <path>...   (only these paths, from the repo root)

set -eu

files_mode=0
if [ "${1:-}" = "--files" ]; then
  files_mode=1
  shift
  ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
else
  ROOT="${1:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}"
fi
cd "$ROOT"

# ⛔ THE SELFTEST WINDOW: if `test-check-spdx.sh` is planting its probes in THIS
# tree right now, what this gate sees is NOT the tree: it is the defects that its sibling plants on purpose
# for leg R1 (`test-check-spdx.sh`), and the verdict would be a FALSE RED against healthy code.
# Reproduced on 2026-08-24: with a probe planted, `MISSING …/leak.mjs` and rc=1; removing it, rc=0.
#
# The right answer is NOT to ignore that path (it would open a permanent hole and also breaks R1, which
# needs the gate to SEE it) but the third answer that this script already gives in three other
# places: **2 COULD NOT LOOK**. A `2` is not a pass.
#
# ⛔ AND THE FOUR SAFEGUARDS COME FROM THE `sol max` CROSS-CHECK, which found three high holes
# in the first version and was right on all three:
#   · ONE FILE PER PID. The singleton did not support two selftests: A wrote its PID, B overwrote it, and
#     A's cleanup opened the window with B still planting (C3).
#   · EXPIRY. Without a deadline, a hung selftest (or anything that writes a live PID) left the
#     gate mute indefinitely, which is postponing the diagnosis forever (C1).
#   · ANCESTRY, NOT AN ENVIRONMENT VARIABLE. The carve-out for the owner was checked with
#     OLIVARES_SPDX_SELFTEST_PID, which anyone can set: it was forgeable (C2). Ancestry
#     cannot be faked: R1 invokes this gate AS A CHILD of the selftest.
#   · And the window is opened by the selftest only around R1, not during the whole battery (C1).
_spdx_gitdir="$(git rev-parse --git-dir 2>/dev/null || true)"
if [ -n "$_spdx_gitdir" ]; then
  # is $1 an ancestor of this process? It cannot be faked.
  _spdx_es_ancestro() {
    _a=$$
    while [ -n "$_a" ] && [ "$_a" != "0" ] && [ "$_a" != "1" ]; do
      [ "$_a" = "$1" ] && return 0
      _a="$(awk '{print $4}' "/proc/$_a/stat" 2>/dev/null)" || return 1
      [ -z "$_a" ] && return 1
    done
    return 1
  }
  for _spdx_lock in "$_spdx_gitdir"/ng-spdx-selftest-inflight.*; do
    [ -f "$_spdx_lock" ] || continue
    _spdx_pid="${_spdx_lock##*.}"
    # caducidad: 600 s es 30x el coste medido de R1 (~20 s). Un candado mas viejo es residuo.
    _spdx_edad="$(( $(date +%s) - $(stat -c %Y "$_spdx_lock" 2>/dev/null || echo 0) ))"
    if [ "$_spdx_edad" -gt 600 ]; then continue; fi
    kill -0 "$_spdx_pid" 2>/dev/null || continue
    _spdx_es_ancestro "$_spdx_pid" && continue   # somos su R1: se nos deja ver las sondas
    echo "SPDX check CANNOT LOOK: the SPDX selftest (pid $_spdx_pid) is planting probes in this tree" >&2
    echo "  right now, so anything found here would describe ITS fixtures and not the tree." >&2
    echo "  This is not a licence violation and it is not a pass. Re-run when it finishes." >&2
    exit 2
  done
fi

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  enterprise_files="$(git -c core.quotepath=off ls-files -- enterprise/)"
  if [ -n "$enterprise_files" ]; then
    {
      echo "ERROR: enterprise/ must not exist in the public repository."
      echo "Commercial code lives in the private enterprise overlay repository after the enterprise split; keeping it here breaks overlay assembly."
      echo "Tracked files under enterprise/:"
      printf '%s\n' "$enterprise_files"
    } >&2
    exit 1
  fi
fi

# --- file discovery ----------------------------------------------------------
# Prefer git (fast, respects .gitignore); fall back to find for non-git trees
# (e.g. a release tarball running the same gate). NUL-delimited output: git quotes no name in it.
#
# NO PATHSPEC, NO -name FILTER, in either branch. The filter used to live HERE, which is what
# made "not listed" indistinguishable from "not source"; it now lives in classify(), where
# not-source is a written decision instead of an omission. Keeping the two branches
# unfiltered also means they can no longer disagree: the 2026-08-01 note asking the next
# author to "add it to BOTH listings below" was itself a description of a defect waiting to
# happen — there is now one listing, and it is the classifier.
list_files() {
  if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    git ls-files -z --cached --others --exclude-standard
  else
    find . \
      \( -path './vendor' -o -path '*/vendor' \
         -o -name node_modules -o -name dist -o -name build -o -name target \
         -o -name .astro -o -path './.git' \) -prune -o \
      -type f -print0
  fi
}

# Paths that are never source-of-truth — ignored even if listed.
is_excluded_path() {
  case "$1" in
    # Terraform provider example SNIPPETS. tfplugindocs renders these files
    # verbatim into the published provider documentation, so an inline SPDX
    # header would appear inside the rendered `terraform import` example. They
    # are licensed by a REUSE.toml annotation instead — added the same day this
    # exclusion was, because they SHIP (measured: all 7 are in the export
    # manifest) and until then they carried no licence at all, inline or
    # annotated. Excluding them here without that annotation would have hidden
    # the compliance hole rather than closed it.
    terraform-provider-olivares/examples/*) return 0 ;;
    ee/*) return 0 ;; # commercial overlay tree governed by its own SPDX gate; never exported
    */vendor/*|vendor/*) return 0 ;;
    */node_modules/*|node_modules/*) return 0 ;;
    */dist/*|dist/*) return 0 ;;
    */build/*|build/*) return 0 ;;
    */target/*|target/*) return 0 ;; # Maven build output (clients/java) — not source
    */.astro/*|.astro/*) return 0 ;; # Astro's generated content-collection cache (not source)
    design/*) return 0 ;; # brand/design deliverables (boards, canvases) — assets, not product source
    *.gen.go|*_gen.go|*.pb.go|*_pb.go|*_grpc.pb.go) return 0 ;;
    *.gen.ts|*.gen.tsx|*.gen.js) return 0 ;;
    *.min.js|*.min.ts|*.min.css) return 0 ;;
    */mocks/*|*_mock.go|*.mock.ts) return 0 ;;
  esac
  return 1
}

# --- classify: source / data / unknown ---------------------------------------
# THE POINT OF THIS FUNCTION IS THE THIRD ANSWER. Two buckets would have been the old
# defect with more typing: whatever the author forgot would land in "data" and stay quiet.
# `unknown` is what makes forgetting LOUD.
#
# Sets `kind` to exactly one of: source | data | unknown. (Set, not echoed: a `$(…)` is a process per file.)
#
#   source  — the SPDX header is read and must match the module map below.
#   data    — deliberately NOT header-checked. Each group carries its reason. Most of these
#             are licensed centrally by REUSE.toml (the repo-wide annotation covers .md,
#             .txt, .yaml/.yml, .toml, .json, .mod, .sum, Dockerfile, CODEOWNERS, the
#             dotfiles…), so "data" means "licensed elsewhere", NOT "unlicensed".
#   unknown — no rule. The gate refuses to rule on the tree until someone writes one.
#
# Order matters: source patterns first, then the by-NAME rules (Dockerfile.release would
# otherwise be read as an extension called "release"), then by extension.
classify() {
  base=${1##*/}
  # The package-upgrade record fixtures are the exact lines and records the shipped
  # maintainer scripts write, parsed byte for byte by check-records-v1.py against the
  # grammar's size bounds (the longest valid line is 506 bytes of 512), so an inline
  # header would change what the grammar reads. DATA, scoped to that directory and not
  # to the suffixes: a .line or .record anywhere else is still unclassified (exit 2).
  case "$1" in
    # Anaconda executes these Kickstart recipes, including their post-install scripts.
    # PowerShell executes the Windows installer and its tests.
    appliance/images/anaconda/*.ks|*.ps1) kind=source; return ;;
    # Vendored ONNX model weights are protobuf data; their MIT license is in REUSE.toml.
    web/src/features/dictation/model/onnx/*.onnx) kind=data; return ;;
    # ASCII-armored OpenPGP public keys verified byte for byte against pinned fingerprints; REUSE.toml licenses them.
    appliance/images/kiwi/channel-keys/*.asc) kind=data; return ;;
    scripts/fixtures/package-upgrade/records-v1/*.line|scripts/fixtures/package-upgrade/records-v1/*.record)
      kind=data; return ;;
    # The built-in skills catalog archives hold third-party upstream bytes under their own
    # licenses, so no inline header can be added. REUSE.toml licenses them, and
    # scripts/skills-catalog.py rebuilds them from the pinned commits.
    modules/skills/builtin/*.tar.gz)
      kind=data; return ;;
    # This template renders the shipped DNF repository configuration and already
    # carries its source license header. Other template formats remain unknown.
    packaging/repositories/dnf-repo.template)
      kind=source; return ;;
  esac
  case "$base" in
    # ---- SOURCE -------------------------------------------------------------
    # C test fixtures are compiled programs and use their directory's inline license header.
    *.c) kind=source; return ;;
    # Go assembly sources (including test helpers) are compiled programs and use their directory's inline license header.
    *.s) kind=source; return ;;
    # Go, the TypeScript/JavaScript family INCLUDING the ESM/CJS spellings, markup and
    # styles, Python, Java, shell. .mjs/.cjs/.mts/.cts were the 2026-08-14 blind spot;
    # they are written out rather than globbed so the family is visible to a reader.
    *.go|*.ts|*.tsx|*.mts|*.cts|*.js|*.jsx|*.mjs|*.cjs|*.html|*.css|*.py|*.java|*.sh|*.awk)
      kind=source; return ;;
    # `.awk` came in on 2026-08-30 and is SOURCE for the same reason as `.sh`: they are programs, not data
    # — `scripts/lib/sigpipe-m2.awk` analyzes shell lines and decides whether a pipeline counts as
    # debt. It was uncovered by the first file that used the extension: until then the gate
    # answered neither «violation» nor «OK», but **2 — I do not know whether this is source**, which is the fail-closed
    # that this `classify()` exists to give. An `.awk` without a header is a violation like any other.
    # Promoted 2026-08-14, and the promotion is a RECORD, not a policy change: every one of
    # these already carried a module-correct inline header, measured file by file before the
    # line was written (sql 101/101, rego 6/6, tf 2/2 outside the annotated examples,
    # proto 2/2, lua 1/1, astro 1/1 — zero MISSING, zero MISMATCH, zero ORPHAN). The tree
    # was already treating them as source; only the gate was not.
    *.sql|*.rego|*.tf|*.proto|*.lua|*.astro)
      kind=source; return ;;
    # `.cedar` and `.allow` entered 2026-09-02 (V269-02) and are SOURCE, decided
    # file by file rather than by analogy — which is what this classify() asks for.
    #
    #   .cedar — an authorization POLICY is a program: modules/governance/testdata/cockpit/
    #            *.cedar is compiled by cedar-go and evaluated against the real engine in
    #            cockpit_policy_test.go. It sits beside .rego, which is here for the same
    #            reason. Cedar takes `//` comments, so a header costs nothing.
    #   .allow — scripts/community-session-cockpit-strings.allow is READ BY A GATE and
    #            decides whether a push is refused, so it is not captured evidence like a
    #            .csv fixture: it is the gate's rule set, in the same class as the shell
    #            script that consumes it. It takes `#` comments.
    #
    # Both already carried module-correct inline headers when this line was written; the
    # tree was treating them as source and only the gate was not — the same shape recorded
    # for .awk above.
    *.cedar|*.allow)
      kind=source; return ;;
    # REUSE sidecars carry their companion file's licensing metadata. Check the
    # identifier rather than treating the sidecar as unclassified or silent data.
    *.license) kind=source; return ;;
    # ---- NOT SOURCE, by NAME ------------------------------------------------
    # Container/build recipes and project metadata. `Dockerfile.*` covers the five variants
    # (release, fips, stig, agentops, ebpf-source) whose suffixes are NOT extensions.
    Dockerfile|Dockerfile.*|Containerfile|Makefile|Taskfile.yml|CODEOWNERS) kind=data; return ;;
    # License/notice texts and legal boilerplate: REUSE.toml marks these CC0-1.0 precisely
    # so nobody demands a licence header for a licence.
    LICENSE|NOTICE|DCO|CLA.md|LICENSING.md) kind=data; return ;;
    # ---- NOT SOURCE, by extension -------------------------------------------
    # Prose and docs (licensed by the REUSE.toml repo-wide and docs-site/** annotations).
    *.md|*.mdx|*.txt) kind=data; return ;;
    # pip-compile dependency inputs are data like requirements.txt, not programs.
    requirements.in) kind=data; return ;;
    # Structured data, config and manifests — including the Go module metadata and Citation File Format (.cff).
    *.json|*.json5|*.jsonc|*.jsonl|*.jsonlog|*.ndjson|*.yaml|*.yml|*.toml|*.xml|*.cff) kind=data; return ;;
    *.mod|*.sum|*.work|*.example|*.conf|*.service|*.webmanifest|*.node-version) kind=data; return ;;
    # systemd socket, path and timer units are shipped source with their own header: REUSE.toml lists no unit glob.
    *.socket|*.path|*.timer) kind=source; return ;;
    *.rules) kind=source; return ;;  # polkit rules are JavaScript polkitd runs; they carry a // header.
    *.te|*.if|*.fc|*.spec) kind=source; return ;;  # SELinux policy module sources and the rpm spec that builds them; # headers.
    *.repo|*.preset) kind=source; return ;;  # the image's DNF repository file and systemd preset; # headers.
    *.desktop) kind=source; return ;;  # XDG desktop autostart entries carry inline # headers.
    *.action) kind=source; return ;;  # libdnf5 actions files: the plugin runs their commands and skips # lines; # headers.
    *.nsi|*.nsh) kind=source; return ;;  # NSIS Windows installer scripts and language headers carry inline ; headers.
    # Tabular/log FIXTURES and captured evidence: connector testdata, audit patches.
    *.csv|*.csvlog|*.tsv|*.log|*.patch|*.baseline|*.unpublished-baseline) kind=data; return ;;
    # Build stamps: a line of digest + count written by a build task, consumed by a gate.
    # DATA, and the reason is that a header would change the file: `bundle-source.stamp` is
    # compared byte for byte against a freshly computed digest, so prepending an SPDX line
    # would make the comparison fail forever. A marker is a marker, not a program — the same
    # call as `.olivares-public-export` below. Licensed by the REUSE.toml repo-wide annotation.
    *.stamp) kind=data; return ;;
    # Keys and signed blobs. A public key with a comment header stops being that key. `.asc` is an armored OpenPGP
    # public key: the image's package-repository keys, licensed in REUSE.toml (appliance/images/kiwi/channel-keys).
    *.pub|*.pem|*.pem.b64|*.mcpb|*.asc) kind=data; return ;;
    # CAPTURED WIRE PAYLOADS. Same call as the keys above and for the same reason: these are the
    # exact bytes a NAMED binary emitted, replayed byte for byte by a test, so prepending an SPDX
    # line would stop them being that payload — a protobuf with a comment in front does not
    # unmarshal, and the test that replays it would be measuring the header. First case:
    # connectors/grok/testdata/otlp-traces-grok-1.0.5-*.bin, the OTLP export of
    # `grok 1.0.5 (5115b46bc9)`. Licensed by the REUSE.toml repo-wide annotation.
    # Binary assets: images, fonts, video, archives, subtitles.
    *.bin) kind=data; return ;;
    *.png|*.svg|*.gif|*.webp|*.ico|*.woff|*.woff2|*.ttf|*.eot) kind=data; return ;;
    *.mp4|*.webm|*.vtt|*.srt|*.zip|*.gz|*.tgz|*.bz2|*.pdf|*.thumbnail) kind=data; return ;;
    # Tool dotfiles (.gitignore, .gitattributes, .dockerignore, .helmignore,
    # .prettierignore, .editorconfig): all named in the REUSE.toml repo-wide annotation.
    *.gitignore|*.gitattributes|*.dockerignore|*.helmignore|*.prettierignore|*.editorconfig)
      kind=data; return ;;
    # The curation pipeline's own stamp. Not in this repository at all — it exists only in a
    # curated export tree, which is the second tree this gate runs in, and the `unknown`
    # bucket found it on its FIRST live run there (2026-08-14): a marker file is a marker,
    # not a program. Worth keeping as the record of what the third answer is for.
    .olivares-public-export) kind=data; return ;;
    # SCAFFOLD TEMPLATES — and this one is a DECISION, not an oversight, so it is written
    # down here instead of being left to silence. sdk/scaffold/templates/*.tmpl and the Helm
    # _helpers.tpl render into SOMEBODY ELSE'S project: README.md.tmpl, gitignore.tmpl and
    # go.mod.tmpl deliberately carry no header, because an inline SPDX line would stamp
    # Olivares' identifier onto a user's generated files. The ones that DO carry a header
    # (main.go.tmpl, source.go.tmpl, …) carry a TEMPLATED one — `[[.Year]] <your name>` —
    # which is the same reasoning from the other side. They are licensed by the REUSE.toml
    # `sdk/**` override (Apache-2.0), exactly like terraform-provider-olivares/examples/**.
    # Measured 2026-08-14: 8 of the 11 .tmpl carry a header, 3 do not, and the 3 are the
    # three that render into the user's project. Promoting .tmpl to `source` would have made
    # this gate demand the header that decision forbids.
    *.tmpl|*.tpl) kind=data; return ;;
    # ---- EXTENSION-LESS: a CONTENT test, not a name test --------------------
    # No dot in the basename. Guessing from the name is how .githooks/pre-push and
    # .githooks/commit-msg — two real shell programs, both AGPL-headed — sat outside every
    # enumeration this gate ever had. The interpreter line is the property that matters, so
    # it is what gets read: a shebang makes it a program and therefore source. Without one
    # it is a datum (LICENSE, NOTICE, DCO, RELEASE-VERSION, CODEOWNERS, _headers,
    # PLACEHOLDER, VERSION, a fuzz corpus seed — measured: 23 of the 25 today).
    *.*)
      # Has an extension and matched no rule above. THE THIRD ANSWER.
      kind=unknown; return ;;
    *)
      if [ "$(head -n 1 "$1" 2>/dev/null | cut -c1-2)" = '#!' ]; then
        kind=source
      else
        kind=data
      fi
      return ;;
  esac
}

# What the first 30 lines of the source files say, read by one awk rather than several processes per file:
# `path<TAB>generated` for a file its generator marks (the ones not caught by name), and `path<TAB>id<TAB>identifier`
# for the first line that carries the license tag.
# awk reads bytes here (LC_ALL=C), so what is text is said by hand: `chars` is a run of UTF-8 characters, never a NUL.
# A stray byte inside the generator's mark is no mark, and an identifier on a line that is not text is not one: both
# stay red whatever the locale is.
HEAD_AWK='
BEGIN {
  t = "[\200-\277]"
  chars = "([\001-\177]|[\302-\337]" t "|\340[\240-\277]" t "|[\341-\354\356\357]" t t "|\355[\200-\237]" t \
    "|\360[\220-\277]" t t "|[\361-\363]" t t t "|\364[\200-\217]" t t ")*"
}
FNR == 1 { file = FILENAME; sub(/^\.\//, "", file); generated = identified = 0 }
FNR > 30 { nextfile }
!generated && (/@generated|Autogenerated by|DO NOT EDIT\./ || (/Code generated .*DO NOT EDIT/ && $0 ~ ("Code generated " chars "DO NOT EDIT"))) {
  print file "\tgenerated"; generated = 1
}
!identified && (i = index($0, "License-Identifier:")) {
  rest = $0
  do { rest = substr(rest, i + 19) } while ((i = index(rest, "License-Identifier:")) > 0)
  sub(/^[ \t\r\f\v]+/, "", rest); sub(/[ \t\r\f\v*].*$/, "", rest)
  if ($0 !~ ("^" chars "$")) rest = "(the line is not text)"
  print file "\tid\t" rest; identified = 1
}'

# Binary assets carry no text header, so the holder reader skips them instead of reading
# a megabyte "line" of an image or an archive. Every one of these is `data` in classify().
is_binary_name() {
  case "$1" in
    *.png|*.gif|*.webp|*.ico|*.woff|*.woff2|*.ttf|*.eot|*.mp4|*.webm|*.zip|*.gz|*.tgz|*.bz2|*.pdf) return 0 ;;
    *.bin|*.onnx|*.mcpb|*.thumbnail|*.pub|*.pem) return 0 ;;
  esac
  return 1
}

# --- THE HOLDER ---------------------------------------------------------------------------
# The registered word mark (EUTM 019380363) is the holder: every SPDX-FileCopyrightText in
# this repository names «Olivares AI», and lint:spdx refuses any other holder. Never «Olivares.AI»
# (the spelling the tree carried until the holder sweep) nor «Olivares Labs».
#
# What is read: every header line `SPDX-FileCopyrightText: [years] <holder>` in the first 30 lines
# (where the identifier is read too) of every file this walk keeps, source or data, generated or
# not: a generator that writes the old holder shows in its committed output. A header line is the
# tag after nothing but a comment opener (`//` `#` `/*` `*` `<!--` `;` `--` `rem`), a JSON key
# (`"_copyright": "`, `"$comment": "`) or REUSE.toml's `SPDX-FileCopyrightText = "…"`; a string in
# code that merely contains the tag (a test fixture, a printf) is not one, the same reading as
# scripts/spdx-sweep.py's. Each source file whose identifier is checked must carry one.
#
# THE EXCEPTIONS are files, one path each, never a pattern (a glob never expires; see D-2 below):
#   .github/ci/spdx-holders.tsv       ships with the public export: the exceptions of the files it ships.
#   .github/ci/spdx-holders-hub.tsv   the development tree's own (commercial/, cloud/): the export withholds
#                             it with the files it names, so it names no path the export lacks.
# A row is `path<TAB>holder<TAB>sha256|-<TAB>origin`. Two kinds, and only two:
#   * THIRD PARTY (sha256 `-`): a file that carries its authors' notice (vendored or derived code),
#     or a template whose holder is whoever renders it. The origin names where it comes from.
#   * FROZEN (sha256 of the file): bytes that may never change, so its old holder stays. An applied
#     migration (append-only; scripts/check-migration-hashes.py compares its bytes with Git) or a
#     file whose exact bytes another file pins (a shipped unit, an upgrade fixture, a release tool).
#     The row holds for those bytes alone: any edit to the file makes its holder an offender again.
# THE RATCHET: a row that excuses nothing (the file is gone, is not walked, no longer names that
# holder, or its bytes moved) is STALE, so an exception cannot outlive its subject. A --files run
# does not judge the ratchet; rows for paths the edition gate withholds are judged by
# scripts/check-spdx-edition.py, which reads the same files.
# IN THE CURATED PUBLIC EXPORT (PUBLIC-EXPORT.md, the discriminator D-2 uses below) two things are
# by design and not a stale row: a path the export does not ship, and a frozen file whose bytes the
# export's comment scrub rewrote (measured: 13 migrations of modules/eventing and modules/sessions).
# There a frozen row holds for its path and holder; its bytes are proved in the development tree,
# the only tree the export is made from.
#
# An absent exceptions file excepts nothing: deleting it turns every exception red, never green.
HOLDER='Olivares AI'
HOLDER_FILES='.github/ci/spdx-holders.tsv .github/ci/spdx-holders-hub.tsv'
# One awk over the walked files: `path<TAB>holder` for each header line of their first 30 lines. A REUSE.toml is read
# whole, as REUSE reads it: its annotations name holders anywhere, one string or a one-line array of them.
# shellcheck disable=SC2016
HOLDER_AWK='
FNR == 1 { whole = (FILENAME ~ /(^|\/)REUSE\.toml$/) }
FNR > 30 && !whole { nextfile }
{
  line = $0; sub(/\r$/, "", line)
  i = index(line, "SPDX-FileCopyrightText")
  if (i == 0) next
  pre = substr(line, 1, i - 1); rest = substr(line, i + 22)
  if (pre !~ /^[ \t]*(\/\/|#|\/\*|\*|<!--|;|--|rem)?[ \t]*("(_[a-z]+|\$comment)":[ \t]*")?$/) next
  if (rest ~ /^[ \t]*=[ \t]*\[/) {
    if (rest !~ /\][ \t]*$/) { printf "%s\t%s\n", FILENAME, "(an array of holders that does not close on its line)"; next }
    sub(/^[ \t]*=[ \t]*\[/, "", rest); sub(/\][ \t]*$/, "", rest)
    while (match(rest, /"[^"]*"/)) {
      h = substr(rest, RSTART + 1, RLENGTH - 2); rest = substr(rest, RSTART + RLENGTH)
      sub(/^[0-9][0-9][0-9][0-9]([ \t]*[-,][ \t]*[0-9][0-9][0-9][0-9])*[ \t]+/, "", h)
      printf "%s\t%s\n", FILENAME, h
    }
    next
  }
  if (rest !~ /^[ \t]*(:|=[ \t]*")/) next
  sub(/^[ \t]*(:|=[ \t]*")[ \t]*/, "", rest)
  sub(/[ \t]+$/, "", rest); sub(/(\*\/|-->)$/, "", rest); sub(/[ \t]+$/, "", rest)
  sub(/",?$/, "", rest); sub(/;.*$/, "", rest); sub(/[ \t]+$/, "", rest)
  sub(/^[0-9][0-9][0-9][0-9]([ \t]*[-,][ \t]*[0-9][0-9][0-9][0-9])*[ \t]+/, "", rest)
  printf "%s\t%s\n", FILENAME, rest
}'

holder_cannot_look() {
  echo "SPDX check CANNOT LOOK: $1" >&2
  echo "  The holders were not read, so nothing is approved." >&2
  exit 2
}

# check_holders -> prints HOLDER and STALE lines; their counts land in holder_bad and holder_stale.
check_holders() {
  exc="$holder_walk.exc"; : >"$exc"
  for hf in $HOLDER_FILES; do
    [ -f "$hf" ] || continue
    # A row the reader cannot trust is a refusal to rule, not a silent skip.
    awk -F '\t' -v hf="$hf" -v want="$HOLDER" '
      function refuse(why) { if (!bad) print hf ":" NR ": " why >err; bad = 1 }
      /^#/ || /^$/ { next }
      NF != 4 || $1 == "" || $2 == "" || $4 == "" { refuse("expected path<TAB>holder<TAB>sha256|-<TAB>origin"); next }
      $2 == want { refuse(want " is the holder, not an exception"); next }
      $3 != "-" && ($3 !~ /^[0-9a-f]+$/ || length($3) != 64) { refuse("the third field is a sha256 or -"); next }
      { print hf "\t" $0 }
      END { exit bad }' err="$holder_walk.err" "$hf" >>"$exc" || holder_cannot_look "$(head -n 1 "$holder_walk.err")"
  done
  if [ -n "$(cut -f2,3 "$exc" | sort | uniq -d | head -n 1)" ]; then
    holder_cannot_look "an exception is named twice: $(cut -f2,3 "$exc" | sort | uniq -d | head -n 1 | tr '\t' ' ')"
  fi
  # The bytes of each frozen row's file, as sha256 (the same digest the row records).
  : >"$holder_walk.sha"
  if cut -f4 "$exc" | grep -qv '^-$'; then
    command -v sha256sum >/dev/null 2>&1 || holder_cannot_look "sha256sum is not installed: the frozen exceptions cannot be verified"
    awk -F '\t' '$4 != "-" { print $2 }' "$exc" | sort -u | while IFS= read -r p; do
      if [ -f "$p" ]; then printf '%s\t%s\n' "$p" "$(sha256sum <"$p" | cut -c1-64)"; fi
    done >"$holder_walk.sha"
  fi
  : >"$holder_walk.lines"
  if [ -s "$holder_walk" ]; then
    tr '\n' '\000' <"$holder_walk" | xargs -0 awk "$HOLDER_AWK" >"$holder_walk.lines" \
      || holder_cannot_look "the header reader (awk) failed over the walked files"
  fi
  withheld=/dev/null
  [ -n "${SPDX_EDITION_WITHHELD:-}" ] && withheld="$SPDX_EDITION_WITHHELD"
  in_export=0
  [ ! -f PUBLIC-EXPORT.md ] || in_export=1
  awk -F '\t' -v want="$HOLDER" -v files_mode="$files_mode" -v in_export="$in_export" '
    FILENAME == ARGV[1] { key = $2 SUBSEP $3; src[key] = $1; sha[key] = $4; next }
    FILENAME == ARGV[2] { actual[$1] = $2; next }
    FILENAME == ARGV[3] { withheld[$0] = 1; next }
    FILENAME == ARGV[4] { walked[$0] = 1; next }
    FILENAME == ARGV[5] {
      named[$1] = 1
      if ($2 == want) next
      key = $1 SUBSEP $2
      if (key in sha && (sha[key] == "-" || sha[key] == actual[$1] || in_export == 1)) { used[key] = 1; next }
      why = (key in sha) ? "; its frozen bytes changed, so the exception no longer holds" : ""
      printf "HOLDER   %s  (found \"%s\"; expected %s%s)\n", $1, $2, want, why
      next
    }
    FILENAME == ARGV[6] {
      if (!($0 in named)) printf "HOLDER   %s  (no SPDX-FileCopyrightText; expected %s)\n", $0, want
      next
    }
    END {
      if (files_mode == 1) exit
      for (key in sha) {
        if (key in used) continue
        split(key, k, SUBSEP)
        if (k[1] in withheld) continue
        if (in_export == 1 && !(k[1] in walked)) continue
        if (!(k[1] in walked)) why = "the gate does not walk this path: it is gone, excluded or withheld"
        else if (sha[key] != "-" && sha[key] != actual[k[1]]) why = "the file is no longer the frozen bytes"
        else why = "the file no longer names that holder"
        printf "STALE    %s  (holder exception \"%s\" in %s excuses nothing: %s; delete the row)\n", k[1], k[2], src[key], why
      }
    }' "$exc" "$holder_walk.sha" "$withheld" "$holder_walk" "$holder_walk.lines" "$holder_need" >"$holder_walk.out"
  cat "$holder_walk.out"
  holder_bad="$(grep -c '^HOLDER' "$holder_walk.out" || true)"
  holder_stale="$(grep -c '^STALE' "$holder_walk.out" || true)"
}

# ⛔ DEBT D-1 WAS PAID ON 2026-08-30: `cmd/olivares/circuitbreaker_enterprise.go` moved to
# `cmd-overlay/olivares/` of the private overlay, which is the end state this block was meant to reach.
# The T3-B rehearsal forced it: with the mirror's `./public` submodule already pointing at the published
# export, the enterprise build did not compile (`undefined: cbEngine`). The detail is in
# the export curation script, where the curation that covered it lived.
#
# This comment is NOT the debt: the debt and its ratchet have been withdrawn entirely, which is what
# the ratchet itself orders to be done the day its subject disappears.

# --- NAMED, DATED LICENCE DEBT — D-2 (2026-08-14) ------------------------------------------
# ONE path, in the same shape as D-1 above, and deliberately NOT `scripts/*.mjs`: the 16
# siblings of this file are 16/16 AGPL-3.0-only and must stay checkable. A pattern here would
# hand the whole extension back to the blind spot this gate has just stopped having.
#
# scripts/gen-dodo-product-art.mjs:2 declares LicenseRef-Olivares-Internal inside `scripts/*`,
# which the map below sends to AGPL-3.0-only. When the widened enumeration made the file
# visible, the fix first written for it was to rewrite that header to AGPL-3.0-only. THAT WAS
# WRONG, and what refuted it was READING THE FILE rather than the map: lines 118-143 are its
# CATALOG — the commercial price table, in dollars. Measured, 12 `price:` rows at 119-142:
# business-m $129/month, business-y $1,290/year, regulated-m $99/month, regulated-y $990/year,
# and eight more. AGPL-3.0-only is a licence to redistribute, so relicensing that file would
# have PUBLISHED the price list. The identifier is correct; what is wrong is where the file
# sits, and the cure is CURATION — its SCRIPTS_BLOCK entry in the export curation script — not
# relicensing.
#
# WHAT THIS ENTRY DOES AND DOES NOT CLAIM. It settles the LICENCE question only: the gate
# stops demanding an identifier whose meaning is "anyone may republish this". It does not
# claim the file is already out of the export. When this entry was written it did not: the
# manifest still selected the path at position 6,045 of 7,554. THE CURATION HAS SINCE LANDED
# (8b3b27d9e, its SCRIPTS_BLOCK entry), so the manifest no longer selects it — which is exactly
# what makes the declaration below true, and owed.
#
# THE DECLARATION D-2 PROMISED, now that its condition holds. This entry deliberately went
# UNannotated while the export still SHIPPED the path: the declaration is itself checked, and one
# that names a published path is STALE — a defect, not a pass. The author wrote that it "becomes
# TRUE, and belongs here, in the same commit that adds the SCRIPTS_BLOCK entry". That curation
# landed in a DIFFERENT commit and this half did not follow, so every reference below went
# unresolved and the export gate has been red on main ever since. The claim is unchanged and
# still checked: this script only ever compares the path as a string — the ratchet tests $1
# against it, the staleness arm tests for its ABSENCE — and never hands it to an execution verb,
# which is the one condition this class is rejected for.
#
# export-closure: absent-by-design scripts/gen-dodo-product-art.mjs — a SUBJECT, not a
#   dependency: named to except it from the licence map and to tell a stamped export from a
#   development tree, never executed. The export REMOVES it on purpose (SCRIPTS_BLOCK).
#
# The ratchet below applies to it unchanged: move the file out of scripts/ — the end state
# this debt is owed — and the gate fails until someone deletes this entry.
INTERNAL_DEBT='scripts/gen-dodo-product-art.mjs'

# The development-only evidence tree, named ONCE. The classifier below and the exporter's
# top-level blocklist must not drift into two spellings of the same root: two spellings is
# how one of them goes stale and a tree starts shipping, or stops being classified.
INTERNAL_EVIDENCE_TREE='assessments'

# Expected identifier for a path. Echoes the id, or "" outside any licensed
# module (reported as an orphan).
expected_id() {
  case "$1" in *.license) set -- "${1%.license}" ;; esac
  if [ "$1" = "$INTERNAL_DEBT" ]; then
    want="LicenseRef-Olivares-Commercial"
    return
  fi
  case "$1" in
    core/*|modules/*|web/*|appliance/*) want="AGPL-3.0-only" ;;
    cmd/*)                             want="AGPL-3.0-only" ;;
    docs-site/*|docs/*)                want="AGPL-3.0-only" ;;
    terraform-provider-olivares/*)     want="AGPL-3.0-only" ;;
    operator/*)                        want="AGPL-3.0-only" ;;
    scripts/*)                         want="AGPL-3.0-only" ;;
    # ⛔ `test/` ENTERS THE MAP, and it is not an exception: it is the same AGPL as the rest of the open
    # tree. Added on 2026-08-30 when integrating batch 2-f, when two new fixtures
    # (`test/fixtures/git-env/*.sh`, of the git-env isolation work) came out ORPHAN («source file outside
    # core/modules/web/sdk/connectors») despite already declaring `AGPL-3.0-only` in their header.
    # An ORPHAN does not say «bad license»: it says «I do not know which tree this file is for», and the
    # answer here is the same as for `scripts/`. The commercial part stays bounded by its own
    # branch (`enterprise/`, `commercial/`), which is above and wins.
    test/*)                            want="AGPL-3.0-only" ;;
    sdk/*|connectors/*|clients/*)      want="Apache-2.0" ;;
    examples/bring-your-own-protocol/*) want="Apache-2.0" ;;
    # Added 2026-08-01 when the scan learned to read shell. Every one of these
    # directories ALREADY declared a licence unanimously in its files — the map
    # simply had no rule, so the gate called them orphans and could not check
    # them at all. Measured before writing: .github/actions 2/2 AGPL, deploy
    # 60/60, oscap 3/3, packaging 7/7, and the three examples other than
    # bring-your-own-protocol 1/1 each. These entries record what the tree says;
    # they do not relicense anything. Keep them BELOW the more specific
    # bring-your-own-protocol rule — first match wins in a case statement.
    examples/*)                        want="AGPL-3.0-only" ;;
    deploy/*|oscap/*|packaging/*)      want="AGPL-3.0-only" ;;
    .github/*)                         want="AGPL-3.0-only" ;;
    # packaging/email/* is covered by packaging/* and scripts/githooks/* by scripts/*.
    packaging/email/*)                 want="AGPL-3.0-only" ;;
    scripts/githooks/*)                want="AGPL-3.0-only" ;;
    # Added 2026-08-17, by the same method as the two blocks above: the agent hooks under .claude/
    # became the first licensed files in that directory, and without a rule the gate called them
    # orphans — meaning it could not check them AT ALL, which is the failure this map exists to
    # prevent. They are INTERNAL: .claude/ sits in the exporter's top-level blocklist, so nothing
    # there ever ships, and the identifier RECORDS that rather than granting anything. Measured
    # before writing: 2/2 files carry LicenseRef-Olivares-Internal.
    # The shared-vault screenshots are internal evidence. Their sidecars license the images.
    .claude/tdd/4283/*.png)             want="LicenseRef-Olivares-Commercial" ;;
    .claude/*)                         want="LicenseRef-Olivares-Commercial" ;;
    # Added 2026-09-18, by the same method and for the same reason as `.claude/*` above: an
    # acceptance probe — the script that MEASURES an oracle — became the first source file
    # tracked under the internal evidence tree, and without a rule the gate called it an
    # orphan, which means it could not check it AT ALL. That tree is INTERNAL: it is a
    # whole entry in the exporter's top-level blocklist, so nothing under it ever ships
    # and the identifier RECORDS that rather than granting anything. Internal evidence
    # files take LicenseRef-Olivares-Commercial.
    "$INTERNAL_EVIDENCE_TREE"/*)       want="LicenseRef-Olivares-Commercial" ;;
    commercial/*)                      want="LicenseRef-Olivares-Commercial" ;;
    cloud/*)                           want="LicenseRef-Olivares-Commercial" ;;
    *)                                 want="" ;;
  esac
}

missing=0   # files with no identifier at all
mismatch=0  # files whose id != the module's id
orphan=0    # source files outside any licensed module
checked=0
unknown=0   # paths classify() has no rule for — the gate refuses to rule on these
unknown_exts=''  # space-separated, deduplicated, for the report

# Read newline-delimited paths via a temp file so the loop runs in the CURRENT
# shell (no subshell) and counters survive (a pipe would lose them under POSIX sh).
tmplist="$(mktemp)"
holder_walk="$(mktemp)"   # every walked file that may carry a header: its holder lines are read (check_holders)
holder_need="$(mktemp)"   # the source files checked below: each must name a holder
trap 'rm -f "$tmplist" "$tmplist".* "$holder_walk" "$holder_need" "$holder_walk".*' EXIT
# With --files only the named paths are checked (the pre-push hook passes the files a push
# changes); otherwise the whole tree is, and the population floor below applies.
if [ "$files_mode" = 1 ]; then
  printf '%s\000' "$@" >"$tmplist.z"
  tr '\000' '\n' <"$tmplist.z" >"$tmplist"
else
  list_files >"$tmplist.z"
  tr '\000' '\n' <"$tmplist.z" | sed 's|^\./||' >"$tmplist"
fi
# From here on a name is one line, and one field of a tab-separated record.
odd="$(tr '\n\000' '\001\n' <"$tmplist.z" | LC_ALL=C grep "$(printf '[\001\t]')" | head -n 1 | tr '\001\t' '??')"
if [ -n "$odd" ]; then
  echo "SPDX check CANNOT LOOK: a file name holds a tab or a newline (shown as ?): $odd" >&2
  exit 2
fi
# THE EDITION (the Community source): a file the export's edition gate withholds (placed above Community) is judged by
# scripts/check-spdx-edition.py, which expects LicenseRef-Olivares-Commercial, not by the directory map below.
# `task lint:spdx` runs that gate first and names its withheld paths in SPDX_EDITION_WITHHELD; in a tree where it
# does not (the curated public export, which holds no such file), nothing is removed.
if [ -n "${SPDX_EDITION_WITHHELD:-}" ]; then
  if [ ! -s "$SPDX_EDITION_WITHHELD" ]; then
    echo "SPDX check CANNOT LOOK: SPDX_EDITION_WITHHELD names an empty or missing file ($SPDX_EDITION_WITHHELD)" >&2
    exit 2
  fi
  grep -vxF -f "$SPDX_EDITION_WITHHELD" "$tmplist" >"$tmplist.kept" || true
  mv "$tmplist.kept" "$tmplist"
fi

: >"$tmplist.source"; : >"$tmplist.heads"
TAB="$(printf '\t')"
while IFS= read -r f; do
  [ -n "$f" ] || continue
  [ -f "$f" ] || continue
  is_excluded_path "$f" && continue
  is_binary_name "$f" || printf '%s\n' "$f" >>"$holder_walk"

  classify "$f"
  case "$kind" in
    data) ;;
    source) printf '%s\n' "$f" >>"$tmplist.source" ;;
    unknown)
      # Report the file AND remember the extension, so the message names the decision that
      # has to be made once instead of the hundred files that need it.
      printf 'UNCLASSIFIED %s  (classify() in this script has no rule for this extension)\n' "$f"
      unknown=$((unknown + 1))
      b=${f##*/}; e=".${b##*.}"
      case " ${unknown_exts} " in
        *" ${e} "*) : ;;
        *) unknown_exts="${unknown_exts}${e} " ;;
      esac ;;
  esac
done <"$tmplist"

if [ -s "$tmplist.source" ]; then
  # `./` before a relative path: awk reads an argument with a `=` as an assignment.
  sed 's|^[^/]|./&|' "$tmplist.source" | tr '\n' '\000' | LC_ALL=C xargs -0 awk "$HEAD_AWK" >"$tmplist.heads" || {
    echo "SPDX check CANNOT LOOK: the header reader (awk) failed over the source files, so no header was judged." >&2
    exit 2
  }
fi
awk -F '\t' '
  FILENAME == ARGV[1] { if ($2 == "generated") generated[$1] = 1; else id[$1] = $3; next }
  !($0 in generated) { print $0 "\t" id[$0] }' "$tmplist.heads" "$tmplist.source" >"$tmplist.judged"

while IFS="$TAB" read -r f got; do
  expected_id "$f"
  if [ -z "$want" ]; then
    printf 'ORPHAN   %s  (source file outside core/modules/web/sdk/connectors)\n' "$f"
    orphan=$((orphan + 1))
    continue
  fi

  checked=$((checked + 1))
  printf '%s\n' "$f" >>"$holder_need"

  if [ -z "$got" ]; then
    printf 'MISSING  %s  (no license identifier; expected %s)\n' "$f" "$want"
    missing=$((missing + 1))
  elif [ "$got" != "$want" ]; then
    printf 'MISMATCH %s  (found %s; expected %s)\n' "$f" "$got" "$want"
    mismatch=$((mismatch + 1))
  fi
done <"$tmplist.judged"

# THE DEBT RATCHET. An exception that outlives its subject is a permanent hole: the file
# moves to the private overlay, this entry stays, and the next file created at exactly that
# path is blessed as commercial by a line nobody re-decided. So the exception must fail once
# there is nothing to except.
#
# It is skipped in a curated PUBLIC EXPORT, where the path is absent BY DESIGN — the export's
# COMMERCIAL_BLOCK removes it — and the marker the export curation script stamps
# (PUBLIC-EXPORT.md) is the discriminator, the same one scripts/hub-leg.sh uses. Two
# distinguishable states, never one: absent in an export is sanctioned, absent anywhere else
# means the debt was paid and its record was not.
#
# It counts, it no longer just latches: with two named debts, `stale=1` would have reported
# ONE for both, so the number in the verdict would stop matching the STALE lines above it.
stale=0
# D-2 rides the same ratchet for the same reason, and its export carve-out is the mirror of
# D-1's: once SCRIPTS_BLOCK curates the path out, a stamped export is a tree where it is
# absent BY DESIGN, and PUBLIC-EXPORT.md is again the discriminator. The end state this debt
# owes is the file leaving scripts/ — and on the day it does, this line goes red until the
# entry above is deleted, which is the whole point of a ratchet.
# A --files run checks the named paths, not the tree, so it does not judge this ratchet.
if [ "$files_mode" = 0 ] && [ ! -f "$INTERNAL_DEBT" ] && [ ! -f PUBLIC-EXPORT.md ]; then
  printf 'STALE    %s  (named licence debt D-2 whose subject no longer exists: delete INTERNAL_DEBT from this script)\n' "$INTERNAL_DEBT"
  stale=$((stale + 1))
fi

# The holder of every walked file, and the ratchet of its exceptions (check_holders, above).
holder_bad=0
holder_stale=0
check_holders
stale=$((stale + holder_stale))

# ---------------------------------------------------------------------------------------
# THE TWO ANSWERS, IN THE ORDER THAT IS HONEST: "I could not look" OUTRANKS "what I saw".
#
# Until 2026-08-14 the licence verdict was decided FIRST and the floor below could only be
# reached on the way to a green. Run from an empty directory the gate answered
# `SPDX check FAILED: 0 missing, 0 mismatched, 0 orphan, 1 stale exception (of 0 licensed
# files checked)` and exited 1 — non-zero, so no tree was wrongly approved, but the sentence
# blames a licence debt for what is really an enumeration that read NOTHING, and the exit
# code says "licence violation" when the truth is "refusal to rule". Both reasons now print,
# and a tree the gate could not enumerate exits 2 whatever its headers say.
#
# Neither reordering can turn a red into a green: every path below this line is non-zero
# except the last one, and the last one requires a full population AND zero offenders.
# ---------------------------------------------------------------------------------------

# THE POPULATION FLOOR — dated and measured, in the shape scripts/check-migrations.sh uses.
#
# The old floor caught only checked == 0. A PARTIAL collapse of the enumeration still
# printed OK: lose `*.go` from the walk and the gate would answer "SPDX check OK: 1,242
# source files …" in green, having stopped reading three quarters of the product. Zero is
# not the only number that means "I did not look".
#
# MEASURED 2026-08-14 at bbdffe22e, both trees this script is expected to run in — the second
# one by actually building it (the export curation script into a scratch dir) and running this
# gate from inside it, which also exercises the non-git `find` branch of list_files:
#     this repository .................... 5,004 licensed files checked
#     the curated public export tree ..... 4,714 (smaller BY DESIGN; the export curation script
#                                          selects 7,554 of 10,930 tracked paths)
# The floor sits below BOTH so one constant serves both trees and no carve-out is needed —
# a carve-out keyed on PUBLIC-EXPORT.md would have been a second place for this to rot.
#
# It is a COLLAPSE detector, not a target, and it says so out loud: it will not notice a
# small loss (drop `.sh` alone and 179 files vanish inside the margin). The other direction
# — a language arriving that nobody classified — is the `unknown` bucket's job, not this
# one's. If a legitimate deletion ever takes the population under this number, the fix is to
# re-measure and move the constant IN THE SAME COMMIT, with the new date.
SPDX_MIN_CHECKED=4200

cannot_look=0

if [ "$unknown" -ne 0 ]; then
  echo
  # NOT "tracked": the list above is `ls-files --cached --others --exclude-standard`,
  # which includes the UNTRACKED ones. Saying «tracked» sends whoever reads it to look at the index,
  # HEAD and main (where the file is not) and to conclude that the gate is wrong. It happened to
  # me on 2026-08-24 with a 0-byte `.keep` that was residue of my own worktree.
  echo "SPDX check CANNOT LOOK: ${unknown} file(s) in the working tree (tracked OR untracked-and-not-ignored) have an extension classify() has no rule for." >&2
  echo "  Extensions: ${unknown_exts}" >&2
  echo "  This is not a licence violation and it is not a pass: the gate does not know whether" >&2
  echo "  those files are source. Open classify() in this script and put each extension in ONE" >&2
  echo "  of the two buckets, with the reason written next to it:" >&2
  echo "    source -> it gets a module-correct inline SPDX header like every other source file" >&2
  echo "    data   -> it does not, and REUSE.toml is where it is licensed instead" >&2
  cannot_look=1
fi

if [ "$files_mode" = 0 ] && [ "${checked}" -lt "${SPDX_MIN_CHECKED}" ]; then
  echo
  if [ "${checked}" -eq 0 ]; then
    echo "SPDX check CANNOT LOOK: zero licensed source files were examined." >&2
    echo "  Nothing was read, so nothing is approved. Run this from the repository root," >&2
    echo "  or point it at a tree that has tracked sources." >&2
  else
    echo "SPDX check CANNOT LOOK: only ${checked} licensed source files were examined, below the" >&2
    echo "  floor of ${SPDX_MIN_CHECKED}. On 2026-08-14 this same walk found 5,004 here and 4,714 in the" >&2
    echo "  public export, so a population this small means the enumeration stopped working —" >&2
    echo "  a wrong root, a widened exclusion, a broken list_files — not that the sources went" >&2
    echo "  away. A partial read graded as a complete one is exactly what this refuses to do." >&2
    echo "  If the tree really did shrink, re-measure and move SPDX_MIN_CHECKED in the same commit." >&2
  fi
  cannot_look=1
fi

if [ "$cannot_look" -ne 0 ]; then
  exit 2
fi

bad=$((missing + mismatch + orphan + stale + holder_bad))
if [ "$bad" -ne 0 ]; then
  echo
  echo "SPDX check FAILED: ${missing} missing, ${mismatch} mismatched, ${orphan} orphan, ${holder_bad} holder, ${stale} stale exception (of ${checked} licensed files checked)."
  echo "Fix: add the correct header near the top of the file. Examples:"
  echo "  Go/TS:  the AGPL-3.0-only or Apache-2.0 identifier per the module frontier (see .github/CONTRIBUTING.md)"
  echo "  Every header names the holder: SPDX-FileCopyrightText: 2026 ${HOLDER}"
  exit 1
fi

echo "SPDX check OK: ${checked} source files carry a valid, module-correct header naming ${HOLDER}."
# REUSE-IgnoreEnd
