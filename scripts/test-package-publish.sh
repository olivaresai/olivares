#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Hermetic R2 double for DIST-24-06 F2. No network or real credential is used.
set -euo pipefail
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || { echo "test-package-publish: cannot isolate git environment" >&2; exit 2; }
unset _olivares_git_env
LC_ALL=C
export LC_ALL

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
tmp_root="${TMPDIR:-}"
[[ "$tmp_root" == /* && -d "$tmp_root" ]] || {
	echo 'test-package-publish: COULD NOT CHECK — TMPDIR must be an existing absolute directory' >&2
	exit 2
}
for tool in awk bash cat chmod cmp cp dirname find grep mkdir mktemp rm sed sort wc; do
	command -v "$tool" >/dev/null 2>&1 || {
		printf 'test-package-publish: COULD NOT CHECK — missing %s\n' "$tool" >&2
		exit 2
	}
done
cleanup() {
	case "$scratch" in "$tmp_root"/package-publish-test.*) rm -rf -- "$scratch" ;; *) ;; esac
}
scratch="$(mktemp -d "$tmp_root/package-publish-test.XXXXXX")"; trap cleanup EXIT INT TERM
mkdir -p "$scratch/bin" "$scratch/store" "$scratch/tree" "$scratch/evidence"

cat >"$scratch/bin/wrangler" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == --version ]]; then printf '%s\n' "$FAKE_WRANGLER_VERSION"; exit 0; fi
[[ "${1:-}" == r2 && "${2:-}" == object ]] || exit 9
verb="${3:-}"; ref="${4:-}"; shift 4
[[ "$ref" != /* && "$ref" != *..* ]] || exit 9
file=""
while [[ "$#" -gt 0 ]]; do
  case "$1" in --file) file="${2:-}"; shift 2 ;; *) shift ;; esac
done
target="$FAKE_STORE/$ref"
mkdir -p "$(dirname "$target")"
case "$verb" in
put)
  printf 'put\t%s\n' "$ref" >>"$FAKE_LOG"
  if [[ -n "${FAKE_FAIL_KEY:-}" && "$ref" == *"$FAKE_FAIL_KEY" ]]; then exit 7; fi
  cp "$file" "$target"
  if [[ -n "${FAKE_CORRUPT_KEY:-}" && "$ref" == *"$FAKE_CORRUPT_KEY" ]]; then printf 'corrupt\n' >>"$target"; fi
  ;;
get)
  if [[ -n "${FAKE_GET_ERROR_KEY:-}" && "$ref" == "$FAKE_GET_ERROR_KEY" ]]; then
    echo 'simulated R2 transport failure' >&2
    exit 8
  fi
  # wrangler 4.128.0's own stderr, measured against an R2 API double: every failure exits 1 and
  # names the object path; only a 404 prints the missing-key line, and in color.
  if [[ -n "${FAKE_GET_FAULT_KEY:-}" && "$ref" == "$FAKE_GET_FAULT_KEY" ]]; then
    resource="/accounts/$CLOUDFLARE_ACCOUNT_ID/r2/buckets/${ref%%/*}/objects/${ref#*/}"
    case "$FAKE_GET_FAULT" in
    forbidden)
      printf '\033[31m✘ \033[41;31m[\033[41;97mERROR\033[41;31m]\033[0m \033[1mFailed to fetch %s - 403: Forbidden;\033[0m\n\n' "$resource" >&2
      printf '  {"success": false, "errors": [{"code": 10000, "message": "Authentication error"}]}\n' >&2
      exit 1 ;;
    bad-gateway)
      printf '\033[31m✘ \033[41;31m[\033[41;97mERROR\033[41;31m]\033[0m \033[1mFailed to fetch %s - 502: Bad Gateway;\033[0m\n\n' "$resource" >&2
      printf '  {"success": false, "errors": [{"code": 10007, "message": "route not found: the specified key does not exist"}]}\n' >&2
      exit 1 ;;
    other-exit)
      printf '\033[31m✘ \033[41;31m[\033[41;97mERROR\033[41;31m]\033[0m \033[1mThe specified key does not exist.\033[0m\n' >&2
      exit 8 ;;
    *) exit 9 ;;
    esac
  fi
  if [[ ! -f "$target" ]]; then
    printf '\033[31m✘ \033[41;31m[\033[41;97mERROR\033[41;31m]\033[0m \033[1mThe specified key does not exist.\033[0m\n\n\n' >&2
    printf '🪵  Logs were written to "%s"\n' "$FAKE_STORE/../wrangler-debug.log" >&2
    exit 1
  fi
  cp "$target" "$file"
  ;;
delete)
  rm -f -- "$target"
  ;;
*) exit 9 ;;
esac
FAKE
chmod +x "$scratch/bin/wrangler"

# apt's index at the name of its digest: what the signed InRelease leads a host to.
by_hash_index="stable/apt/dists/stable/main/binary-amd64/by-hash/SHA256/$(printf '5%.0s' {1..64})"
make_file() {
	local rel="$1"
	mkdir -p "$scratch/tree/$(dirname "$rel")"
	printf 'fixture %s\n' "$rel" >"$scratch/tree/$rel"
}
for rel in \
	olivares-packages.gpg olivares-packages.asc olivares-packages-apk.rsa.pub \
	keys/olivares-package-repository.asc keys/olivares-packages-apk.rsa.pub \
	stable/apt/dists/stable/InRelease stable/apt/dists/stable/Release stable/apt/dists/stable/Release.gpg \
	stable/rpm/x86_64/repodata/repomd.xml stable/rpm/x86_64/repodata/repomd.xml.asc \
	stable/rpm/aarch64/repodata/repomd.xml stable/rpm/aarch64/repodata/repomd.xml.asc \
	stable/apk/x86_64/APKINDEX.tar.gz stable/apk/aarch64/APKINDEX.tar.gz \
	stable/repository-manifest.json stable/repository-manifest.json.asc \
	security/apt/dists/security/InRelease security/apt/dists/security/Release security/apt/dists/security/Release.gpg \
	security/rpm/x86_64/repodata/repomd.xml security/rpm/x86_64/repodata/repomd.xml.asc \
	security/rpm/aarch64/repodata/repomd.xml security/rpm/aarch64/repodata/repomd.xml.asc \
	security/apk/x86_64/APKINDEX.tar.gz security/apk/aarch64/APKINDEX.tar.gz \
	security/repository-manifest.json security/repository-manifest.json.asc \
	stable/apt/dists/stable/main/binary-amd64/Packages.gz \
	"$by_hash_index" \
	stable/apt/pool/main/o/olivares/olivares.deb \
	stable/apt/pool/main/o/olivares/olivares_1.0.10007_amd64.deb; do
	make_file "$rel"
done
# The two files a host adds the repository with come from the assembler, with the tracked production key.
cp -- "$root/packaging/windows/olivares-package-repository.asc" "$scratch/tree/olivares-packages.asc"
cp -- "$root/packaging/windows/olivares-package-repository.asc" "$scratch/tree/keys/olivares-package-repository.asc"
python3 "$root/scripts/assemble-package-repository-publish-tree.py" --write-user-files "$scratch/tree"

# The publisher runs the wrangler docs-site/package.json pins (publish-packages.yml installs it
# with npm ci), so the fake reports that pin.
FAKE_WRANGLER_VERSION="$(sed -nE 's/^[[:space:]]*"wrangler": "([0-9]+\.[0-9]+\.[0-9]+)",?$/\1/p' "$root/docs-site/package.json")"
[[ "$FAKE_WRANGLER_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
export FAKE_WRANGLER_VERSION
export FAKE_STORE="$scratch/store"
export FAKE_LOG="$scratch/wrangler.log"
export CLOUDFLARE_API_TOKEN=test-only
export CLOUDFLARE_ACCOUNT_ID=0123456789abcdef0123456789abcdef
export OLIVARES_PACKAGE_PUBLISH_APPROVED=1
export OLIVARES_WRANGLER_BIN="$scratch/bin/wrangler"
publisher="$root/scripts/publish-package-repositories.sh"
run_publish() {
	bash "$publisher" --bucket olivares-packages --tree "$scratch/tree" \
		--staging-id run-42-attempt-1 "$@"
}
checks=0
ok() { checks=$((checks + 1)); printf 'ok %02d - %s\n' "$checks" "$1"; }

run_publish --mode stage >"$scratch/out"
[[ "$(find "$scratch/store" -type f | wc -l)" -eq 0 ]]
grep -F 'DRY-RUN' "$scratch/out" >/dev/null
ok 'dry-run writes zero R2 objects'

# The two files a host adds the repository with are required objects: a tree without
# either is refused before any R2 read or write.
for rel in olivares.sources olivares.repo; do
	mv -- "$scratch/tree/$rel" "$scratch/tree/$rel.held"
	set +e
	run_publish --mode stage >"$scratch/out" 2>&1
	rc=$?
	set -e
	mv -- "$scratch/tree/$rel.held" "$scratch/tree/$rel"
	[[ "$rc" -eq 1 ]]
	grep -F "publish tree lacks required object: $rel" "$scratch/out" >/dev/null
done
ok 'a tree without olivares.sources or olivares.repo is refused'

# Present is not enough: each file must be what the assembler writes for the canonical origin
# and the tree's own key. A stale origin, an extra setting that reopens a check, and a key that
# is not the one the metadata is signed with are all refused before any R2 access.
append_line() { printf '%s\n' "$2" >>"$1"; }
replace_with() { printf '%s\n' "$2" >"$1"; }
refuse_changed() {
	local rel="$1" label="$2"
	shift 2
	cp -- "$scratch/tree/$rel" "$scratch/tree/$rel.held"
	"$@"
	set +e
	run_publish --mode stage >"$scratch/out" 2>&1
	rc=$?
	set -e
	mv -- "$scratch/tree/$rel.held" "$scratch/tree/$rel"
	[[ "$rc" -eq 1 ]] || { printf 'test-package-publish: %s exited %s, want 1\n' "$label" "$rc" >&2; exit 1; }
	grep -F 'is not what the assembler writes for the canonical origin' "$scratch/out" >/dev/null ||
		grep -F 'is not the key of' "$scratch/out" >/dev/null || {
		printf 'test-package-publish: %s was refused for another reason\n' "$label" >&2
		exit 1
	}
}
refuse_changed olivares.sources 'a sources file for another origin' \
	sed -i 's#https://packages.olivares.ai#file:///var/tmp/tree#' "$scratch/tree/olivares.sources"
refuse_changed olivares.repo 'a repo file with a later gpgcheck=0' \
	append_line "$scratch/tree/olivares.repo" 'gpgcheck=0'
refuse_changed olivares.repo 'a repo file for another key URL' \
	sed -i 's#^gpgkey=.*#gpgkey=https://example.org/key.asc#' "$scratch/tree/olivares.repo"
refuse_changed olivares.repo 'a repo file that fetches its key from the repository address' \
	sed -i 's#^gpgkey=.*#gpgkey=https://packages.olivares.ai/olivares-packages.asc#' "$scratch/tree/olivares.repo"
refuse_changed keys/olivares-package-repository.asc 'a published key that differs from the one in the files' \
	replace_with "$scratch/tree/keys/olivares-package-repository.asc" 'another key'
run_publish --mode stage >"$scratch/out"
grep -F 'DRY-RUN' "$scratch/out" >/dev/null
ok 'a changed olivares.sources, olivares.repo or published key is refused; the restored tree plans again'

# A tree assembled consistently from a different key passes --check-user-files, yet must be refused
# before any R2 access because its olivares-packages.asc and olivares.sources differ from scripts/install.sh.
cp -- "$scratch/tree/olivares-packages.asc" "$scratch/tree/olivares-packages.asc.held"
cp -- "$scratch/tree/keys/olivares-package-repository.asc" "$scratch/tree/keys/olivares-package-repository.asc.held"
cp -- "$scratch/tree/olivares.sources" "$scratch/tree/olivares.sources.held"
cp -- "$scratch/tree/olivares.repo" "$scratch/tree/olivares.repo.held"
printf '%s\n' '-----BEGIN PGP PUBLIC KEY BLOCK-----' '' 'UNPINNED-KEY' '-----END PGP PUBLIC KEY BLOCK-----' \
	>"$scratch/tree/olivares-packages.asc"
cp -- "$scratch/tree/olivares-packages.asc" "$scratch/tree/keys/olivares-package-repository.asc"
rm -f -- "$scratch/tree/olivares.sources" "$scratch/tree/olivares.repo"
python3 "$root/scripts/assemble-package-repository-publish-tree.py" --write-user-files "$scratch/tree"
set +e
run_publish --mode stage >"$scratch/out" 2>&1
rc=$?
set -e
mv -- "$scratch/tree/olivares-packages.asc.held" "$scratch/tree/olivares-packages.asc"
mv -- "$scratch/tree/keys/olivares-package-repository.asc.held" "$scratch/tree/keys/olivares-package-repository.asc"
mv -- "$scratch/tree/olivares.sources.held" "$scratch/tree/olivares.sources"
mv -- "$scratch/tree/olivares.repo.held" "$scratch/tree/olivares.repo"
[[ "$rc" -eq 1 ]] || { printf 'test-package-publish: unpinned key exited %s, want 1\n' "$rc" >&2; exit 1; }
grep -F 'differs from the digests pinned in scripts/install.sh' "$scratch/out" >/dev/null || {
	printf 'test-package-publish: unpinned key was refused for another reason:\n' >&2
	cat "$scratch/out" >&2
	exit 1
}
ok 'a tree whose key or olivares.sources differs from scripts/install.sh pins is refused before R2 access'

set +e
FAKE_WRANGLER_VERSION=0.0.0 run_publish --mode stage --apply >"$scratch/out" 2>&1
rc=$?
set -e
[[ "$rc" -eq 2 && "$(find "$scratch/store" -type f | wc -l)" -eq 0 ]]
grep -F 'want pinned' "$scratch/out" >/dev/null
ok 'a wrangler other than the docs-site pin writes zero R2 objects'

run_publish --mode stage --apply >"$scratch/out"
[[ -f "$scratch/store/olivares-packages/staging/run-42-attempt-1/.inventory.sha256" ]]
[[ ! -e "$scratch/store/olivares-packages/stable" ]]
ok 'stage is reread under staging and leaves canonical stable absent'

run_publish --mode verify-stage --apply >"$scratch/out"
grep -F 'VERIFIED' "$scratch/out" >/dev/null
ok 'remote staging inventory verifies byte-for-byte'

set +e
run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
rc=$?
set -e
[[ "$rc" -eq 1 && ! -e "$scratch/store/olivares-packages/stable" ]]
grep -F 'missing clean-client evidence' "$scratch/out" >/dev/null
ok 'mutant without client evidence cannot make an index visible in stable'

for family in apt rpm apk; do printf '%s\n' run-42-attempt-1 >"$scratch/evidence/$family.ok"; done

# A partial red must restore bytes that existed before the attempt and remove
# every newly exposed canonical object. Staging is the durable recovery source.
previous="$scratch/store/olivares-packages/stable/apt/dists/stable/main/binary-amd64/Packages.gz"
mkdir -p "$(dirname "$previous")"
printf '%s\n' 'previous canonical package' >"$previous"
export FAKE_FAIL_KEY=stable/apt/dists/stable/InRelease
set +e
run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
rc=$?
set -e
unset FAKE_FAIL_KEY
[[ "$rc" -eq 1 ]]
grep -F 'rolling canonical objects back' "$scratch/out" >/dev/null
grep -Fx 'previous canonical package' "$previous" >/dev/null
unexpected="$(find "$scratch/store/olivares-packages" -type f \
	! -path "$scratch/store/olivares-packages/staging/*" ! -path "$previous" -print -quit)"
[[ -z "$unexpected" ]]
ok 'mutant partial promotion restores prior bytes and removes new canonical roots'

export FAKE_GET_ERROR_KEY=olivares-packages/stable/apt/dists/stable/InRelease
set +e
run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
rc=$?
set -e
unset FAKE_GET_ERROR_KEY
[[ "$rc" -eq 2 ]]
grep -F 'cannot distinguish absent canonical object from a failed read' "$scratch/out" >/dev/null
grep -F 'rolling canonical objects back' "$scratch/out" >/dev/null
grep -Fx 'previous canonical package' "$previous" >/dev/null
unexpected="$(find "$scratch/store/olivares-packages" -type f \
	! -path "$scratch/store/olivares-packages/staging/*" ! -path "$previous" -print -quit)"
[[ -z "$unexpected" ]]
ok 'mutant ambiguous canonical read also rolls prior writes back and returns could-not-look'

# A failed read that is not wrangler's missing-key answer is never "absent", even when the key
# holds 10007 or the error's body says "not found" / "does not exist": an absent reading would
# overwrite this published package, and a rollback would delete it.
published="$scratch/store/olivares-packages/stable/apt/pool/main/o/olivares/olivares_1.0.10007_amd64.deb"
mkdir -p "$(dirname "$published")"
printf '%s\n' 'published package bytes' >"$published"
export FAKE_GET_FAULT_KEY=olivares-packages/stable/apt/pool/main/o/olivares/olivares_1.0.10007_amd64.deb
for FAKE_GET_FAULT in forbidden bad-gateway other-exit; do
	export FAKE_GET_FAULT
	puts_before="$(grep -c "^put"$'\t'"$FAKE_GET_FAULT_KEY\$" "$scratch/wrangler.log" || true)"
	set +e
	run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
	rc=$?
	set -e
	[[ "$rc" -eq 2 ]] || { printf 'fault %s: rc=%d, want 2\n' "$FAKE_GET_FAULT" "$rc" >&2; sed 's/^/  /' "$scratch/out" >&2; exit 1; }
	grep -F 'COULD NOT LOOK — cannot distinguish absent canonical object from a failed read' "$scratch/out" |
		grep -F 'olivares_1.0.10007_amd64.deb' >/dev/null
	grep -Fx 'published package bytes' "$published" >/dev/null
	puts_after="$(grep -c "^put"$'\t'"$FAKE_GET_FAULT_KEY\$" "$scratch/wrangler.log" || true)"
	[[ "$puts_before" -eq "$puts_after" ]]
	grep -Fx 'previous canonical package' "$previous" >/dev/null
done
unset FAKE_GET_FAULT_KEY FAKE_GET_FAULT
ok 'a failed read naming a 10007 key, a 502 whose body says not found, or another exit is could-not-look and overwrites nothing'
rm -f -- "$published"

immutable="$scratch/store/olivares-packages/stable/apt/pool/main/o/olivares/olivares.deb"
mkdir -p "$(dirname "$immutable")"
printf '%s\n' 'different bytes under an immutable version path' >"$immutable"
set +e
run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
rc=$?
set -e
[[ "$rc" -eq 1 ]]
grep -F 'immutable canonical object differs; refusing overwrite' "$scratch/out" >/dev/null
grep -Fx 'different bytes under an immutable version path' "$immutable" >/dev/null
unexpected="$(find "$scratch/store/olivares-packages" -type f \
	! -path "$scratch/store/olivares-packages/staging/*" ! -path "$previous" ! -path "$immutable" -print -quit)"
[[ -z "$unexpected" ]]
ok 'mutant immutable package collision is red and preserves the prior canonical byte'
rm -f -- "$immutable"

# An index at the name of its digest never changes: a host may read it for as long as it holds the InRelease that names it.
immutable="$scratch/store/olivares-packages/$by_hash_index"
mkdir -p "$(dirname "$immutable")"
printf '%s\n' 'other bytes at the name of a digest' >"$immutable"
set +e
run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
rc=$?
set -e
[[ "$rc" -eq 1 ]]
grep -F "immutable canonical object differs; refusing overwrite: $by_hash_index" "$scratch/out" >/dev/null
grep -Fx 'other bytes at the name of a digest' "$immutable" >/dev/null
ok 'mutant by-hash index with other bytes is red and is not overwritten'
rm -f -- "$immutable"

set +e
run_publish --mode promote --apply --evidence-dir "$scratch/evidence" >"$scratch/out" 2>&1
rc=$?
set -e
if [[ "$rc" -ne 0 ]]; then
	printf 'test-package-publish: positive promotion failed (rc=%d)\n' "$rc" >&2
	sed 's/^/  /' "$scratch/out" >&2
	exit 1
fi
[[ -f "$scratch/store/olivares-packages/stable/apt/dists/stable/InRelease" ]]
[[ -f "$scratch/store/olivares-packages/security/apk/x86_64/APKINDEX.tar.gz" ]]
content_line="$(awk -F '\t' '$2 ~ /stable\/apt\/pool/{print NR; exit}' "$scratch/wrangler.log")"
root_line="$(awk -F '\t' '$2 ~ /stable\/apt\/dists\/stable\/InRelease$/{line=NR} END{print line+0}' "$scratch/wrangler.log")"
[[ "$content_line" -gt 0 && "$root_line" -gt "$content_line" ]]
ok 'positive promotion writes content before signed discovery roots'
by_hash_line="$(awk -F '\t' -v key="olivares-packages/$by_hash_index" '$1 == "put" && $2 == key {line=NR} END{print line+0}' "$scratch/wrangler.log")"
first_root_line="$(awk -F '\t' -v after="$by_hash_line" '$1 == "put" && NR > after && $2 ~ /^olivares-packages\/(stable|security)\/apt\/dists\/(stable|security)\/InRelease$/{print NR; exit}' "$scratch/wrangler.log")"
[[ "$by_hash_line" -gt 0 && "$first_root_line" -gt "$by_hash_line" ]]
[[ -f "$scratch/store/olivares-packages/$by_hash_index" ]]
ok 'positive promotion writes the by-hash indexes before the InRelease that names them'

pacman_log="$scratch/pacman.log"
if ! bash "$root/scripts/test-package-publish-pacman.sh" >"$pacman_log" 2>&1; then
	sed 's/^/  /' "$pacman_log" >&2
	exit 1
fi
grep -Fx 'ok - unsigned_database' "$pacman_log" >/dev/null
grep -Fx 'ok - wrongly_signed_database' "$pacman_log" >/dev/null
grep -F 'test-package-publish-pacman: 19/19 cases green' "$pacman_log" >/dev/null
ok 'pacman family: render, unsigned and wrongly signed database refusals, digest, evidence and roots-last cases green'

wrong_key_log="$scratch/wrong-key.log"
if bash "$root/scripts/test-package-repositories.sh" >"$wrong_key_log" 2>&1; then
	:
else
	rc=$?
	printf 'test-package-publish: repository child failed (rc=%d)\n' "$rc" >&2
	sed 's/^/  /' "$wrong_key_log" >&2
	exit "$rc"
fi
if ! grep -Eq '^ok [0-9]+ - mutant-wrong-signing-key \(rc=1\)$' "$wrong_key_log" ||
	! grep -Eq '^test-package-repositories: OK — [1-9][0-9]* checks; 9/9 mutants red with positive controls$' "$wrong_key_log"; then
	printf '%s\n' 'test-package-publish: repository child result contract failed: expected wrong-key rc=1 and 9/9 mutants' >&2
	sed 's/^/  /' "$wrong_key_log" >&2
	exit 1
fi
ok 'real wrong-signing-key mutant remains red with its positive control'

printf 'test-package-publish: OK — %d controls; staging-only, partial, pacman and wrong-key mutants are red\n' "$checks"
