#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Mutation battery for the producer/state/prose install-truth gate.
set -uo pipefail
LC_ALL=C
export LC_ALL

ROOT="$(unset CDPATH; cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
CHECK="$ROOT/scripts/check-install-docs.sh"
blind() { printf 'test-install-docs: COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }
for tool in bash jq find cp sed grep; do command -v "$tool" >/dev/null 2>&1 || blind "missing $tool"; done
[ -x "$CHECK" ] || blind "checker missing or not executable: $CHECK"

# ⛔ THE WITNESS NAME IS DERIVED FROM THE CANON, AS IN THE SUBJECT. It was typed in five
# places with the version of the FIRST release: on re-deriving RELEASE-VERSION, the bench copied
# the old witness and the subject asked for the new one, so all 19 cases came out 2 — «could not look» —
# accusing the bench of what was an expired path. One fact, one source.
VERSION="$(awk '!/^[[:space:]]*(#|$)/ { print; exit }' "$ROOT/RELEASE-VERSION")" \
	|| blind "could not read RELEASE-VERSION"
# Production release identities are bare MAJOR.MINOR.
printf '%s\n' "$VERSION" | grep -Eq '^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || blind 'RELEASE-VERSION must be MAJOR.MINOR.PATCH'

WITNESS="docs/releases/$VERSION-install-surfaces.json"
[ -r "$ROOT/$WITNESS" ] || blind "missing the canonical witness: $WITNESS"

W="$(mktemp -d "${TMPDIR:-/tmp}/test-install-docs.XXXXXX")" || blind "cannot create scratch directory"
trap 'rm -rf "$W"' EXIT
TREE="$W/tree"
mkdir -p "$TREE"

copy_one() {
	local path="$1"
	mkdir -p "$TREE/$(dirname -- "$path")"
	cp -p "$ROOT/$path" "$TREE/$path" || blind "cannot copy fixture $path"
}
fixed=(
	RELEASE-VERSION .goreleaser.yaml .github/workflows/release.yml
	packaging/nfpm/packages.json scripts/build-native-release-packages.py
	scripts/install.sh
	"$WITNESS" docs/UPGRADE-AND-ROLLBACK.md
	scripts/check-docs-honesty.sh scripts/check-docker-run-restart.awk modules/governance/risktier.go
	README.md docs/i18n/README.de.md docs/i18n/README.es.md docs/i18n/README.fr.md docs/i18n/README.ja.md docs/i18n/README.ru.md docs/i18n/README.zh.md
	docs/i18n/README.uk.md docs/i18n/README.ko.md docs/i18n/README.pt.md
	INSTALL.md SECURITY.md SUPPORT.md CHANGELOG.md
	# check-docs-honesty.sh reads it with the install docs (its docker run lines carry the session profiles).
	packaging/docker/dockerhub-overview.md
	# and the Compose stack's own install page, where a container names the address people open.
	deploy/compose/README.md
	docs-site/astro.config.mjs
)
for path in "${fixed[@]}"; do copy_one "$path"; done
# export-closure: absent-by-design scripts/export-public.sh — DATA for the fixture: both gates read
# its curation lists to tell a published doc from a curated-out one; it is copied, never run. In a
# public export it is absent, and there every doc present counts as published.
EXPORTER_PRESENT=0
if [ -f "$ROOT/scripts/export-public.sh" ]; then
	copy_one scripts/export-public.sh
	EXPORTER_PRESENT=1
fi
while IFS= read -r file; do copy_one "${file#"$ROOT/"}"; done < <(
	find "$ROOT/docs-site/src/content/docs" -type f \
		! -path '*/2026-06/*' \( -name '*.md' -o -name '*.mdx' \) -print | sort
)
# check-docs-honesty.sh may require docs/editions.md: the Engineer "License and support" row,
# the Business row that keeps email support, and the Engineer summary. The honesty cases here
# test other rules, so the fixture carries a minimal editions page in the real page's shape that
# meets those requirements; a guard that does not read it ignores it.
cat >"$TREE/docs/editions.md" <<'EDITIONS' || blind "cannot write the fixture docs/editions.md"
# Editions

  <!-- console-engineer-summary:start -->
  - Commercial license and signed release channel.
  <!-- console-engineer-summary:end -->

| Area | What it includes | Edition | Notes |
| --- | --- | --- | --- |
| License and support | AGPL-3.0, signed public releases, community support in the public repository | Community | Anyone can read, build and verify it. |
| License and support | Commercial license (an AGPL exception), signed release channel where you approve every upgrade; support is community support in the public repository | Engineer | Email support is Business. |
| License and support | Business-hours email support, with the commercial license and signed release channel of Engineer | Business: base line | For organizations that need someone to write to. |
EDITIONS

pass=0
failed=0
CHECK_ARG=""   # "" for the docs gate, "--qualify" for the publication qualification
run_check() {
	set +e
	OLIVARES_ROOT="$TREE" TMPDIR="$W/tmp" bash "$CHECK" ${CHECK_ARG:+"$CHECK_ARG"} >"$W/out" 2>&1
	rc=$?
	set -e
}
ok() { printf '  ok  %-44s rc=%s\n' "$1" "$2"; pass=$((pass + 1)); }
bad() {
	printf '  ⛔ %-44s %s\n' "$1" "$2"
	sed -n '1,12p' "$W/out" | sed 's/^/       /'
	failed=$((failed + 1))
}
# check-docs-honesty.sh has no battery of its own; its Helm-wording cases run here, on the same
# fixture tree, with the script copied into it (it reads the tree it sits in).
mkdir -p "$TREE/web/src"
run_honesty() {
	set +e
	(cd "$TREE" && TMPDIR="$W/tmp" sh scripts/check-docs-honesty.sh) >"$W/out" 2>&1
	rc=$?
	set -e
}
expect_honesty() {
	local label="$1" expected_rc="$2" pattern="$3"
	run_honesty
	if [ "$rc" = "$expected_rc" ] && grep -Fq -- "$pattern" "$W/out"; then
		ok "$label" "$rc"
	else
		bad "$label" "rc=$rc, expected rc=$expected_rc and $pattern"
	fi
}
expect_without() { # expect_without <label> <rc> <pattern> <absent pattern> [--qualify]
	local label="$1" expected_rc="$2" pattern="$3" absent="$4"
	CHECK_ARG="${5:-}"
	run_check
	CHECK_ARG=""
	if [ "$rc" = "$expected_rc" ] && grep -Fq -- "$pattern" "$W/out" && ! grep -Fq -- "$absent" "$W/out"; then
		ok "$label" "$rc"
	else
		bad "$label" "rc=$rc, expected rc=$expected_rc and $pattern without $absent"
	fi
}
expect() {
	local label="$1" expected_rc="$2" pattern="$3"
	CHECK_ARG="${4:-}"
	run_check
	CHECK_ARG=""
	if [ "$rc" = "$expected_rc" ] && grep -Fq -- "$pattern" "$W/out"; then
		ok "$label" "$rc"
	else
		bad "$label" "rc=$rc, expected rc=$expected_rc and $pattern"
	fi
}
mkdir -p "$W/tmp"

# ⛔ THE PRUNED NAME IS NOT TYPED: IT IS DERIVED FROM THE SUBJECT. Corrected on 2026-09-04 (r27) for two
#    reasons, both measured:
#
#  · Typing it put into the PUBLISHED TREE the first reference to a path that the export prunes,
#    and `lint:export` caught it — rc 1 on this batch and rc 0 on `main`, that is, OURS. It was not a
#    false positive: `main` does not name it in any published script and there is no exemption, so
#    hiding the literal would have meant playing games with the gate on the only rule signed as absolute.
#
#  · And it was a fact typed in two places: if the `find` of `check-install-docs.sh` stops pruning
#    that name, this bench would keep testing a pruning that no longer exists and come out GREEN.
#
# ⚠ AND THE SOURCE OF TRUTH IS NOT THE ONE IT LOOKS LIKE, which is the mistake I made first: I derived from the
#   list in `scripts/export-public.sh` (which also names internal directories) and the
#   control case went RED (18 ok / 1 failed). That list answers «what is NOT published»; the question
#   of this bench is «what does the check treat as a historical record», and only the subject's own `find`
#   says that. Two plausible lists, two different questions: it is derived from the one the
#   case exercises, not from the one that looks like it.
# ⛔ THE PATTERN ACCEPTS THE NAME WITH AND WITHOUT QUOTES, and both forms exist on purpose:
# the subject's `find` has carried them since 2026-09-04 because without them `-name .git` put
# `check-install-docs.sh` into the class of `check-git-env-isolation.sh` through a predicate that does not
# tell an invocation from an argument. Once they were added, THIS derivation came out EMPTY and the
# bench exited 2 —«could not look»— instead of green: the guard below did its job. The
# quote is accepted as optional and stripped with `tr` instead of requiring one of the two forms,
# because the subject can be written either way and the derivation does not rule over its style.
PRUNED="$(sed -n '/^[[:space:]]*\\( -type d /,/-prune \\)/p' "$ROOT/scripts/check-install-docs.sh" \
	| grep -oE -- "-name '?[A-Za-z0-9._-]+'?" | awk '{print $2}' | tr -d "'" \
	| grep -vxE 'adr|2026-06|[.]git|node_modules|vendor' | head -1)"
[ -n "$PRUNED" ] || blind "could not derive the directory pruned by find in check-install-docs.sh"
SIBLING="${PRUNED}-that-is-not-pruned"

mkdir -p "$TREE/docs/launch" "$TREE/docs/trust" "$TREE/docs/adr" "$TREE/docs/$PRUNED" \
	"$TREE/docs/$SIBLING"
printf 'Install it from the release page.\n' >"$TREE/docs/launch/post.md"
printf 'Evaluators can verify the signed archives.\n' >"$TREE/docs/trust/one-pager.md"

expect "positive: measured tree is consistent" 0 'check-install-docs: OK'

cp "$TREE/.goreleaser.yaml" "$W/goreleaser.good"
sed -i '0,/^archives:$/s//# archives:/' "$TREE/.goreleaser.yaml"
expect "mutant: commented producer is not active" 1 'producer active anchor is absent'
cp "$W/goreleaser.good" "$TREE/.goreleaser.yaml"

# The native packages are produced by the release-archive package builder with the formats that
# packaging/nfpm/packages.json declares. Both halves are bound: a format dropped from the data
# and a renamed package file are each a finding, not a pass.
cp "$TREE/packaging/nfpm/packages.json" "$W/packages.good"
jq '(.nfpms[] | select(.formats == ["deb","rpm","apk"]) | .formats) = ["deb","rpm"]' \
	"$W/packages.good" >"$TREE/packaging/nfpm/packages.json" || blind "cannot write the formats mutant"
expect "mutant: a native format dropped from the package data" 1 'native-package format producer'
cp "$W/packages.good" "$TREE/packaging/nfpm/packages.json"
cp "$TREE/scripts/build-native-release-packages.py" "$W/native-builder.good"
sed -i 's/olivares_{version}_linux_{arch}[.]{ext}/olivares-{version}-linux-{arch}.{ext}/' \
	"$TREE/scripts/build-native-release-packages.py"
expect "mutant: the native package file name changed" 1 'native-package name producer anchor is absent'
cp "$W/native-builder.good" "$TREE/scripts/build-native-release-packages.py"

cp "$TREE/docs-site/astro.config.mjs" "$W/astro.good"
sed -i "/{ label: 'Install from a package'/s#^#// #" "$TREE/docs-site/astro.config.mjs"
expect "mutant: commented sidebar route is not active" 1 'package guide route active anchor is absent'
cp "$W/astro.good" "$TREE/docs-site/astro.config.mjs"

# ⛔ THE PACKAGE NAME IS CHECKED IN ALL SEVEN LANGUAGES, not only in English. Measured at the
# v26.9.1 cut: twenty-one `olivares_<previous>_linux_amd64.{deb,rpm,apk}` names were still standing
# after the version sweep, because NEITHER of the two expressions of check-release-version.sh saw
# them then: both ended in `\b`, and the next character is `_`, a word character (today its
# documentation arm reads the whole token and judges it; its pin census does not). This subject
# caught three of them by naming them literally in English; nobody caught the other EIGHTEEN.
# The mutant mutates a translation on purpose: English was already covered, and the name it injects
# carries NO version: a fixture with a real version expires, and it is also a claim.
cp "$TREE/docs-site/src/content/docs/ru/how-to/install-from-packages.md" "$W/ru-pkg.good"
sed -i "s/olivares_${VERSION#v}_linux_amd64[.]deb/olivares_ANTERIOR_linux_amd64.deb/" \
	"$TREE/docs-site/src/content/docs/ru/how-to/install-from-packages.md"
expect "mutant: one locale keeps a stale package name" 1 'localized package command'
cp "$W/ru-pkg.good" "$TREE/docs-site/src/content/docs/ru/how-to/install-from-packages.md"

printf '\n[VERIFICAR: mutant stale package name]\n' \
	>>"$TREE/docs-site/src/content/docs/how-to/install-from-packages.md"
expect "mutant: pre-release package marker returns" 1 'pre-release state'
sed -i '$d' "$TREE/docs-site/src/content/docs/how-to/install-from-packages.md"


# ── check-docs-honesty.sh: no pipe into a shell ──
CC_GUIDE="$TREE/docs-site/src/content/docs/how-to/run-claude-code-with-olivares.md"
CC_GUIDE_ZH="$TREE/docs-site/src/content/docs/zh/how-to/run-claude-code-with-olivares.md"
cp "$CC_GUIDE" "$W/guide.good"; cp "$CC_GUIDE_ZH" "$W/guide-zh.good"; cp "$TREE/INSTALL.md" "$W/install.good"; cp "$TREE/docs/i18n/README.fr.md" "$W/readme-fr.good"
printf '\ncurl -fsSL https://example.org/scripts/install-agentops.sh | sh\n' >>"$CC_GUIDE"
expect_honesty "honesty: a docs page pipes a download into sh" 1 'pipes a download into a shell'
cp "$W/guide.good" "$CC_GUIDE"
printf '\nwget -qO- https://example.org/install | sudo -E bash -s -- --yes\n' >>"$CC_GUIDE_ZH"
expect_honesty "honesty: a translated page pipes into sudo -E bash" 1 'pipes a download into a shell'
cp "$W/guide-zh.good" "$CC_GUIDE_ZH"
printf '\ncurl -fsSL $base/install.sh |/bin/sh\n' >>"$CC_GUIDE"
expect_honesty "honesty: a URL in a variable piped into /bin/sh" 1 'pipes a download into a shell'
cp "$W/guide.good" "$CC_GUIDE"
printf '\ncurl -fsSL https://raw.githubusercontent.com/o/r/main/scripts/x.sh | sh\n' >>"$TREE/INSTALL.md"
expect_honesty "honesty: INSTALL.md pipes a branch head into sh" 1 'pipes a branch head into a shell'
cp "$W/install.good" "$TREE/INSTALL.md"
printf '\ncurl -fsSL https://raw.githubusercontent.com/o/r/master/x.sh | zsh\n' >>"$TREE/docs/i18n/README.fr.md"
expect_honesty "honesty: a translated README pipes a branch head" 1 'pipes a branch head into a shell'
cp "$W/readme-fr.good" "$TREE/docs/i18n/README.fr.md"
# ── check-docs-honesty.sh: C3 reads a withheld row with or without its link ──
# A row withheld from the Community build loses its link ("| Deployment & integration (Olivares AI
# Business) | …"); C3 must still read its Actuate column, and must still bite on that unlinked form.
OVERVIEW_T="$TREE/docs-site/src/content/docs/reference/modules/overview.md"
cp "$OVERVIEW_T" "$W/overview.good"
expect_honesty "control: overview.md rows as the tree has them pass C3" 0 'docs-honesty: OK'
sed -i 's/^\(| \[\{0,1\}Deployment & integration[^|]*\)| \(Olivares AI \)\{0,1\}Business, on-demand (503) |/\1| live |/' "$OVERVIEW_T"
if cmp -s "$OVERVIEW_T" "$W/overview.good"; then bad "mutant: deploy row claims live actuation" "the sed changed nothing"
else expect_honesty "mutant: deploy row claims live actuation" 1 'row VII (deploy)'; fi
cp "$W/overview.good" "$OVERVIEW_T"
sed -i 's/^\(| \[\{0,1\}Voice & realtime agents[^|]*\)| on-demand |/\1| live |/' "$OVERVIEW_T"
if cmp -s "$OVERVIEW_T" "$W/overview.good"; then bad "mutant: voice row claims live actuation" "the sed changed nothing"
else expect_honesty "mutant: voice row claims live actuation" 1 'row XVI (voice)'; fi
cp "$W/overview.good" "$OVERVIEW_T"
# ── check-docs-honesty.sh: C7a checks audit verify across every locale ──
FR_COMPLIANCE_T="$TREE/docs-site/src/content/docs/fr/reference/modules/xiii-compliance.md"
cp "$FR_COMPLIANCE_T" "$W/fr-compliance.good"
# language-data-begin: localized doc mutant fixture for C7a test
printf '\nLa vérification du registre (`GET /v1/audit/verify`) nécessitent Olivares AI Business.\n' >>"$FR_COMPLIANCE_T"
# language-data-end
expect_honesty "mutant: translated page claims GET /v1/audit/verify requires Business" 1 'EDITIONS.md A2'
cp "$W/fr-compliance.good" "$FR_COMPLIANCE_T"
# ── check-docs-honesty.sh: a README installs only what it verified ──
# The READMEs carry no install block of their own: each names the methods and links to INSTALL.md, which holds the
# verified blocks. The rule still holds for any block a README grows, so these cases give every README fixture the
# verified blocks a README used to carry (package, then image), prove that tree green, and take one verification step
# out at a time. A sed that changes nothing is red here, so a reworded block cannot turn a case into a silent pass.
README_FIXTURES=(README.md docs/i18n/README.de.md docs/i18n/README.es.md docs/i18n/README.fr.md docs/i18n/README.ja.md docs/i18n/README.ru.md docs/i18n/README.zh.md
	docs/i18n/README.uk.md docs/i18n/README.ko.md docs/i18n/README.pt.md)
readme_install_blocks() { # readme_install_blocks <file>: appends the verified rpm, deb and Docker blocks
	local d="https://github.com/olivaresai/olivares/releases/download/$VERSION"
	local id="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$VERSION"
	local issuer="https://token.actions.githubusercontent.com"
	{
		printf '\n```sh\n'
		printf 'curl --fail-early -fsSLO "%s/olivares_%s_linux_amd64.rpm" \\\n' "$d" "$VERSION"
		printf '  -fsSLO "%s/olivares-selinux_%s_linux_noarch.rpm" \\\n' "$d" "$VERSION"
		printf '  -fsSLO "%s/checksums.txt" -fsSLO "%s/checksums.txt.sig" -fsSLO "%s/checksums.txt.pem" &&\n' "$d" "$d" "$d"
		printf 'cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \\\n'
		printf '  --certificate-identity %s --certificate-oidc-issuer %s checksums.txt &&\n' "$id" "$issuer"
		printf "grep -E ' olivares(-selinux)?_%s_linux_(amd64|noarch).rpm\$' checksums.txt | sha256sum -c &&\n" "$VERSION"
		printf 'sudo dnf install -y ./olivares-selinux_%s_linux_noarch.rpm ./olivares_%s_linux_amd64.rpm && sudo systemctl enable --now olivares\n' "$VERSION" "$VERSION"
		printf '```\n\n```sh\n'
		printf 'curl --fail-early -fsSLO "%s/olivares_%s_linux_amd64.deb" \\\n' "$d" "$VERSION"
		printf '  -fsSLO "%s/checksums.txt" -fsSLO "%s/checksums.txt.sig" -fsSLO "%s/checksums.txt.pem" &&\n' "$d" "$d" "$d"
		printf 'cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \\\n'
		printf '  --certificate-identity %s --certificate-oidc-issuer %s checksums.txt &&\n' "$id" "$issuer"
		printf "grep ' olivares_%s_linux_amd64.deb\$' checksums.txt | sha256sum -c &&\n" "$VERSION"
		printf 'sudo apt-get update && sudo apt-get install -y ./olivares_%s_linux_amd64.deb && sudo systemctl enable --now olivares\n' "$VERSION"
		printf '```\n\n```sh\n'
		printf 'docker pull docker.io/olivaresai/olivares:%s &&\n' "$VERSION"
		printf "img=\$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:%s) &&\n" "$VERSION"
		printf 'cosign verify "$img" \\\n'
		printf '  --certificate-identity %s --certificate-oidc-issuer %s >/dev/null &&\n' "$id" "$issuer"
		printf 'docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&\n'
		printf 'apparmor= &&\n'
		printf 'docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \\\n'
		printf '  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \\\n'
		printf '  --security-opt systempaths=unconfined \\\n'
		printf '  -v olivares-data:/var/lib/olivares \\\n'
		printf '  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \\\n'
		printf '  "$img" \\\n'
		printf '  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares\n'
		printf '```\n'
	} >>"$1"
}
mkdir -p "$W/docs/i18n"
for f in "${README_FIXTURES[@]}"; do
	cp "$TREE/$f" "$W/$f.published"
	readme_install_blocks "$TREE/$f"
done
expect_honesty "control: README fixtures with verified install blocks pass" 0 'docs-honesty: OK'
readme_mutant() { # readme_mutant <label> <README file> <sed expression>
	local label="$1" file="$TREE/$2"
	cp "$file" "$W/readme.good"
	sed -i "$3" "$file"
	if cmp -s "$file" "$W/readme.good"; then
		bad "$label" "the mutant changed nothing in $2"
	else
		expect_honesty "$label" 1 'installs a download it did not verify'
	fi
	cp "$W/readme.good" "$file"
}
readme_mutant "honesty: a README package block skips sha256sum" docs/i18n/README.fr.md \
	"/^grep ' olivares_[0-9.]*_linux_amd64\.deb\\\$' checksums.txt | sha256sum -c &&\$/d"
readme_mutant "honesty: a README package block skips cosign" docs/i18n/README.ja.md '/^cosign verify-blob /d'
readme_mutant "honesty: a README rpm block skips sha256sum" docs/i18n/README.es.md \
	"/^grep -E ' olivares(-selinux)?_[0-9.]*_linux_(amd64|noarch)\.rpm\\\$' checksums.txt | sha256sum -c &&\$/d"
cp "$TREE/docs/i18n/README.es.md" "$W/readme-arch.good"
printf '\n```sh\nsudo pacman -U ./olivares_%s_linux_amd64.pkg.tar.zst\n```\n' "$VERSION" >>"$TREE/docs/i18n/README.es.md"
expect_honesty "honesty: an unverified README Arch pacman block is refused" 1 'installs a download it did not verify'
cp "$W/readme-arch.good" "$TREE/docs/i18n/README.es.md"
readme_mutant "honesty: the README Docker block runs a tag" docs/i18n/README.de.md \
	's|^  "\$img" \\$|  docker.io/olivaresai/olivares:latest \\|'
readme_mutant "honesty: the README Docker block skips cosign" docs/i18n/README.zh.md '/^cosign verify "\$img" \\$/d'
# ── check-docs-honesty.sh: a .deb install refreshes the package lists first ──
# Each mutant takes `apt-get update` out of one real block that installs the .deb; a sed that changes
# nothing is red here, so a reworded block cannot turn a case into a silent pass.
deb_mutant() { # deb_mutant <label> <file> <sed expression>
	local label="$1" file="$TREE/$2"
	cp "$file" "$W/deb.good"
	sed -i "$3" "$file"
	if cmp -s "$file" "$W/deb.good"; then
		bad "$label" "the mutant changed nothing in $2"
	else
		expect_honesty "$label" 1 'does not run apt-get update first'
	fi
	cp "$W/deb.good" "$file"
}
deb_mutant "honesty: the README .deb block skips apt-get update" README.md 's/sudo apt-get update && //'
deb_mutant "honesty: a translated README .deb block skips apt-get update" docs/i18n/README.ko.md 's/sudo apt-get update && //'
deb_mutant "honesty: a second translated README .deb block skips apt-get update" docs/i18n/README.fr.md 's/sudo apt-get update && //'
deb_mutant "honesty: the INSTALL.md .deb block skips apt-get update" INSTALL.md \
	'/^# Verify the downloaded package before installing/,/^sudo apt-get install -y/{/^sudo apt-get update$/d}'
deb_mutant "honesty: the upgrade runbook block skips apt-get update" docs/UPGRADE-AND-ROLLBACK.md '/^sudo apt-get update$/d'
deb_mutant "honesty: the how-to page skips apt-get update" docs-site/src/content/docs/how-to/install-from-packages.md \
	'/^sudo apt-get update$/d'
deb_mutant "honesty: a translated how-to page skips apt-get update" docs-site/src/content/docs/ja/how-to/install-from-packages.md \
	'/^sudo apt-get update$/d'
deb_mutant "honesty: the WSL page skips apt-get update" docs-site/src/content/docs/how-to/install-on-windows.md 's/sudo apt-get update && //'
# The update must come BEFORE the install: placed after it, on the same line or on the next one, it refreshes nothing.
deb_mutant "honesty: the README block runs apt-get update after the install on one line" README.md \
	's|sudo apt-get update && \(sudo apt-get install -y ./olivares_[0-9.]*_linux_amd64\.deb\) && |\1 \&\& sudo apt-get update \&\& |'
deb_mutant "honesty: the WSL block runs apt-get update after the install on one line" docs-site/src/content/docs/how-to/install-on-windows.md \
	's|sudo apt-get update && \(sudo apt-get install -y ./olivares_[0-9.]*_linux_amd64\.deb\) && |\1 \&\& sudo apt-get update \&\& |'
deb_mutant "honesty: the INSTALL.md block runs apt-get update on the line after the install" INSTALL.md \
	'/^# Verify the downloaded package before installing/,/^sudo apt-get install -y/{/^sudo apt-get update$/d}; s|^\(sudo apt-get install -y ./olivares_[0-9.]*_linux_amd64\.deb\)$|\1\nsudo apt-get update|'
deb_mutant "honesty: the how-to page runs apt-get update on the line after the install" docs-site/src/content/docs/de/how-to/install-from-packages.md \
	'/^sudo apt-get update$/d; s|^\(sudo apt-get install -y ./olivares_.*\.deb\)$|\1\nsudo apt-get update|'
for f in "${README_FIXTURES[@]}"; do cp "$W/$f.published" "$TREE/$f"; done
# Controls: a download that is checked, then run, is not a pipe into a shell. The gate must get
# past this rule (it prints OK, or stops at a later section such as C6b) without flagging it.
printf '\ncurl -fsSLO https://example.org/install.sh\ncurl -fsSL https://example.org/sums | sha256sum --check\nsh install.sh\n' >>"$CC_GUIDE"
run_honesty
if ! grep -Fq 'into a shell' "$W/out" && grep -Eq 'docs-honesty: OK|\((C6|DIST)' "$W/out"; then
	ok "honesty control: download, check, then run" "$rc"
else
	bad "honesty control: download, check, then run" "rc=$rc, flagged as a pipe or stopped before the rule"
fi
cp "$W/guide.good" "$CC_GUIDE"

# ── THE docs/ WALK, ITS PRUNES, AND THE STATUS CONDITION (added 2026-09-03) ───
# The fixture tree carries no `docs/**.md` of its own, so these cases BUILD one. That is
# deliberate and not laziness: coupling the battery to live launch copy would make it go
# red every time a text lands, and the property under test is the GATE's behaviour, not
# today's prose. The real tree is judged by the gate itself, in the hook.
expect "positive: the docs/ walk is clean" 0 'check-install-docs: OK'

# ⛔ THE BENCH SETS UP THE CONDITION IT TESTS; IT DOES NOT INHERIT IT FROM TODAY'S WITNESS. The three cases
# below test the half «the tag is ALREADY cut», and that half is governed by
# the witness's `github-release.status`. While the copied witness said `published` they worked
# by accident: when the next release was cut the new witness says `not-published` — which is
# the truth of a tree whose tag does not exist yet — and all three came out GREEN, accusing the subject of
# not biting. It did not bite because nobody had set the trigger. It is set here, explicitly, and
# case 2 unsets it to test the other direction.
# These cases arm a published fixture. Remove only the inherited next-release
# notices before adding each case's own qualifier; the real tree stays pending.
python3 - "$TREE" "$VERSION" <<'PUBLISHED_FIXTURE'
from pathlib import Path
import re, sys
root, version = Path(sys.argv[1]), sys.argv[2]
paths = list(root.glob('README*.md')) + list((root / 'docs/i18n').glob('README.*.md')) + [root / 'INSTALL.md'] + list((root / 'docs-site').rglob('*.md')) + list((root / 'docs-site').rglob('*.mdx'))
for path in paths:
    lines = path.read_text().splitlines(True)
    for i, line in enumerate(lines):
        if line.startswith('The next release is ') and f'docs/releases/{version}-install-surfaces.json' in line:
            lines[i] = 'See the release publication witness. Kubernetes OCI: `publication-unverified`.\n' if path.name.startswith('README') else 'See the release publication witness.\n'
        elif f'**{version}** is the next release, not yet published. Build from source until publication.' in line:
            lines[i] = line.replace(f'**{version}** is the next release, not yet published. Build from source until publication.', 'See the release publication witness.')
    path.write_text(''.join(lines))
PUBLISHED_FIXTURE
cp "$TREE/$WITNESS" "$W/state.orig"
jq '(.surfaces[] | select(.id == "github-release") | .status) = "published"' \
	"$W/state.orig" >"$TREE/$WITNESS"

# 1 · THE DEFECT THAT BROUGHT THIS: the qualifier survives the cut, in a walked path that
#     the hand-written census never named.
printf 'The installer publishes with %s — build from source until then.\n' "$VERSION" \
	>>"$TREE/docs/launch/post.md"
expect "mutant: pre-release qualifier under docs/, tag cut" 1 'docs/launch/post.md'

# 2 · AND THE OTHER DIRECTION, which is the half that keeps this from costing pushes: on a
#     tree whose tag is NOT cut the SAME sentence is TRUE and must pass. A gate that bars it
#     would make a correct pre-release tree unpushable.
cp "$TREE/$WITNESS" "$W/state.good"
jq '(.surfaces[] | select(.id == "github-release") | .status) = "not-published"' \
	"$W/state.good" >"$TREE/$WITNESS"
expect "control: same sentence passes while the tag is not cut" 0 'check-install-docs: OK'

# 3 · and the unconditional half survives that flip. Folding the placeholder marker into the
#     status-gated block would have disarmed it on every pre-release tree, silently.
# The marker's subject is the PUBLISHED surface, not the walk: this mutant lived in
# docs/trust/ and stopped biting when I split the scopes — it survived claiming to test something
# it no longer tested. Re-anchored to the packages page, which is a surface, and in the form WITHOUT
# a colon, which is exactly the one the old pattern did not see.
printf '[VERIFICAR]\n' >>"$TREE/docs-site/src/content/docs/how-to/install-from-packages.md"
expect "mutant: a BARE [VERIFICAR] on a published page" 1 'VERIFICAR'
sed -i '$d' "$TREE/docs-site/src/content/docs/how-to/install-from-packages.md"

# and the control that proves it does NOT over-block planning: the same marker in a
# docs/ document that nobody publishes is NOT red. Without this case, widening the pattern would have
# painted six live work marks red.
printf '[VERIFICAR]\n' >>"$TREE/docs/launch/post.md"
expect "control: a working marker in planning prose is not red" 0 'check-install-docs: OK'
sed -i '$d' "$TREE/docs/launch/post.md"
cp "$W/state.good" "$TREE/$WITNESS"
sed -i '$d' "$TREE/docs/launch/post.md"

# 4 · "until it lands" ALONE is not evidence. Measured on the real tree: two files talk about
#     a FEATURE landing, one of them inside a bullet kept on purpose as a retired record.
#     Barring the bare phrase would force rewriting history to please a gate.
printf 'The delegation panel is in-development until it lands.\n' >>"$TREE/docs/trust/one-pager.md"
expect "control: a FEATURE landing is not a release claim" 0 'check-install-docs: OK'
sed -i '$d' "$TREE/docs/trust/one-pager.md"

# 5 · … and with the version on the same line it IS one.
printf 'Ships with %s; until it lands, evaluations build from source.\n' "$VERSION" \
	>>"$TREE/docs/trust/one-pager.md"
expect "mutant: landing phrase naming the version" 1 'docs/trust/one-pager.md'
sed -i '$d' "$TREE/docs/trust/one-pager.md"

# 6 · the prune is real …
printf 'build from source until the tag lands\n' >"$TREE/docs/adr/0001-old.md"
printf 'build from source until the tag lands\n' >"$TREE/docs/$PRUNED/old.md"
expect "control: dated ADRs and $PRUNED/ are historical records" 0 'check-install-docs: OK'

# 7 · … and it is EXACT, which is the sibling gate's own warning (2026-08-14): a substring
#     test reads identically and silently swallows live documentation merely NAMED like a
#     pruned directory. Without this case the two above would pass either way.
printf 'build from source until the tag lands\n' >"$TREE/docs/$SIBLING/live.md"
expect "mutant: $SIBLING/ is NOT $PRUNED/" 1 "$SIBLING/live.md"
rm -f "$TREE/docs/$SIBLING/live.md" "$TREE/docs/adr/0001-old.md" "$TREE/docs/$PRUNED/old.md"
# The trigger armed above is unset: the two cases that remain do not depend on the publication
# state, and leaving the witness mutated would make them depend on it without saying so.
cp "$W/state.orig" "$TREE/$WITNESS"

# 8 · an unreadable state is never a clean one.
jq '(.surfaces[] | select(.id == "github-release") | .status) = "maybe"' \
	"$W/state.orig" >"$TREE/$WITNESS"
expect "mutant: unknown publication status is not clean" 1 'witness is malformed'
cp "$W/state.orig" "$TREE/$WITNESS"

# 9 · and a walk that finds nothing is CANNOT LOOK, never OK. Without this the gate could be
#     disarmed by a moved root and would keep printing OK.
mv "$TREE/docs/launch/post.md" "$W/post.keep"
mv "$TREE/docs/trust/one-pager.md" "$W/one-pager.keep"
mv "$TREE/docs/UPGRADE-AND-ROLLBACK.md" "$W/upgrade.keep"
mv "$TREE/docs/editions.md" "$W/editions.keep"
mv "$TREE/docs/i18n" "$W/i18n.keep"
expect "mutant: an empty docs/ walk is CANNOT LOOK" 2 'walk is empty'
mv "$W/post.keep" "$TREE/docs/launch/post.md"
mv "$W/one-pager.keep" "$TREE/docs/trust/one-pager.md"
mv "$W/upgrade.keep" "$TREE/docs/UPGRADE-AND-ROLLBACK.md"
mv "$W/editions.keep" "$TREE/docs/editions.md"
mv "$W/i18n.keep" "$TREE/docs/i18n"

printf "test-install-docs: %d ok, %d failed\n" "$pass" "$failed"
[ "$failed" = 0 ]
