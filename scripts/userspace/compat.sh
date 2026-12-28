#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# compat.sh CANDIDATE — the candidate olivares binary built from this tree keeps the published
# contracts of the current published release, and both stores upgrade from it. A release
# cut excludes its own version. Selects the baseline from RELEASE-VERSION and the checkout's
# release tag, authenticates its signed checksums with the isolated cosign
# (scripts/assert-cosign-binary.sh --isolate), captures both binaries' native contracts and
# compares them, then upgrades SQLite and PostgreSQL from the published binary to the candidate, opens what it
# stored, and restores each upgraded estate's backup on a clean second server (upgrade.py).
# Needs Go, Node with web/node_modules on NODE_PATH, the browser on PLAYWRIGHT_BROWSERS_PATH,
# USERSPACE_POSTGRES_DSN, and USERSPACE_OUT, an absolute directory: it writes baseline.json,
# published.json, candidate.json, findings.json and the sqlite/ and postgres/ results there and
# registers the published-source worktree that the workflow's always() step removes. Exits
# non-zero on any break.
set -euo pipefail

[ "$#" -eq 1 ] || { echo "usage: USERSPACE_OUT=DIR $0 CANDIDATE" >&2; exit 2; }
candidate="$(realpath -e "$1")"
case "${USERSPACE_OUT:-}" in
/*) ;;
*) echo "compat.sh: USERSPACE_OUT must name an absolute directory" >&2; exit 2 ;;
esac
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

version="$(awk '!/^#/ && NF { print $1 }' RELEASE-VERSION)"
baseline_args=(--candidate-version "$version")
tags_on_head="$(git tag --points-at HEAD --list "$version")"
# Git's checkout identity covers local cuts; the Actions ref covers a checkout without tags.
if [[ -n "$tags_on_head" || "${GITHUB_REF:-}" == "refs/tags/$version" ]]; then
	baseline_args+=(--release-cut)
fi
ensure_pg_client() {
	# The PostgreSQL leg backs the estate up and restores it on a clean PostgreSQL 16 server: pg_dump,
	# pg_restore and psql must be major 16. An older client refuses the server, and a newer one writes
	# settings 16 rejects (pg_dump 17+ emits SET transaction_timeout = 0, as on GitHub-hosted Ubuntu
	# runners). Reuse the runner's own client only when all three tools are major 16; otherwise stage
	# the SHA-256-pinned PostgreSQL 16 client (no server binaries, no libxml2/libicu74 dependency, no
	# sudo, and LD_LIBRARY_PATH scoped strictly inside the client wrappers).
	local pg_dump_major pg_restore_major psql_major tool cache=()
	# In Actions, the runner's tool cache holds the verified debs (scripts/fetch-pinned.sh); only a self-hosted
	# runner keeps them between jobs; a GitHub-hosted one starts each job without them.
	[[ -z "${RUNNER_TOOL_CACHE:-}" ]] || cache=(--cache-dir "$RUNNER_TOOL_CACHE/olivares/pinned")
	pg_dump_major="$(pg_dump --version 2>/dev/null | sed -n 's/^pg_dump (PostgreSQL) \([0-9]*\).*/\1/p' || true)"
	pg_restore_major="$(pg_restore --version 2>/dev/null | sed -n 's/^pg_restore (PostgreSQL) \([0-9]*\).*/\1/p' || true)"
	psql_major="$(psql --version 2>/dev/null | sed -n 's/^psql (PostgreSQL) \([0-9]*\).*/\1/p' || true)"
	if [[ "$pg_dump_major" != 16 || "$pg_restore_major" != 16 || "$psql_major" != 16 ]]; then
		USERSPACE_PG_BINDIR="$(bash scripts/userspace/ensure-pg16-client.sh --dest "$USERSPACE_OUT/pg-client" "${cache[@]}")"
		for tool in pg_dump pg_restore psql; do
			[[ -x "$USERSPACE_PG_BINDIR/$tool" ]] || { echo "compat.sh: no PostgreSQL 16 $tool for the restore leg" >&2; exit 1; }
		done
		export USERSPACE_PG_BINDIR
	fi
}

# Keep the GitHub API token out of the environment of every server and upgrade helper below.
baseline_github_token="${GITHUB_TOKEN:-${GH_TOKEN:-}}"
unset GITHUB_TOKEN GH_TOKEN
GITHUB_TOKEN="$baseline_github_token" python3 scripts/userspace/resolve_baseline.py "${baseline_args[@]}" > "$USERSPACE_OUT/baseline.json"
if jq -e 'type == "null"' "$USERSPACE_OUT/baseline.json" >/dev/null; then
	unset baseline_github_token
	# Capture the first release directly from the candidate, then exercise clean-server backup and restore on both engines.
	(
		export GOMAXPROCS=4 GOFLAGS=-p=2
		python3 -m unittest discover -s scripts/userspace -p 'test_*.py' -v
		go vet scripts/userspace/source.go
		bash scripts/check-migrations.sh --first-install
		python3 scripts/userspace/capture.py --root "$PWD" --binary "$candidate" \
			--output "$USERSPACE_OUT/candidate.json"
	)
	printf '{"baseline":null,"selection":"first stable release","findings":[]}\n' >"$USERSPACE_OUT/findings.json"
	echo 'Initial stable contracts captured; running first-release backup and restore on SQLite and PostgreSQL.'
	ensure_pg_client
	rc=0
	for engine in sqlite postgres; do
		python3 scripts/userspace/upgrade.py --first-release --database "$engine" \
			--candidate "$candidate" \
			--output "$USERSPACE_OUT/$engine" || rc=1
	done
	exit "$rc"
fi
tag="$(jq -r .tag_name "$USERSPACE_OUT/baseline.json")"
echo "Release version: $version; published baseline: $tag"
assets="$USERSPACE_OUT/published-assets"
mkdir -m 700 "$assets"
archive="olivares_${tag}_linux_amd64.tar.gz"
fetch() { curl --fail --silent --show-error --location --retry 3 --max-time 90 "$@"; }
# Pass the API token through a file descriptor so it never appears in curl's process arguments.
fetch_api() {
	if [[ -n "$baseline_github_token" ]]; then
		fetch -H @<(printf 'Authorization: Bearer %s\n' "$baseline_github_token") "$@"
	else
		fetch "$@"
	fi
}
for name in "$archive" checksums.txt checksums.txt.sig checksums.txt.pem release-commit.txt; do
	url="https://github.com/olivaresai/olivares/releases/download/$tag/$name"
	if ! fetch "$url" -o "$assets/$name"; then
		# github.com's release-download front answered 504 for hours on 2026-11-08 and 2026-11-09 while the
		# release API served the same asset. Only the source changes: the signature and digest checks below
		# still decide what is trusted.
		api="https://api.github.com/repos/olivaresai/olivares/releases/tags/$tag"
		echo "compat.sh: $url failed; fetching the same asset through $api" >&2
		asset="$(fetch_api "$api" | jq -er --arg name "$name" '.assets[] | select(.name == $name) | .url')" &&
			fetch_api -H 'Accept: application/octet-stream' "$asset" -o "$assets/$name" ||
			{ echo "compat.sh: $name of $tag is available neither from $url nor from the release API" >&2; exit 1; }
	fi
done
unset baseline_github_token
bash scripts/cosign-verified.sh verify-blob \
	--certificate "$assets/checksums.txt.pem" --signature "$assets/checksums.txt.sig" \
	--certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
	--certificate-oidc-issuer https://token.actions.githubusercontent.com \
	--certificate-github-workflow-repository olivaresai/olivares "$assets/checksums.txt"
bash scripts/verify-archive-digest.sh "$assets/checksums.txt" "$assets/$archive" "$assets/release-commit.txt"
git fetch --no-tags https://github.com/olivaresai/olivares.git "refs/tags/$tag:refs/tags/$tag"
published_sha="$(tr -d '\r\n' < "$assets/release-commit.txt")"
[[ "$published_sha" =~ ^[0-9a-f]{40}$ ]]
test "$(git rev-parse "$tag^{commit}")" = "$published_sha"
# Runner temp cleanup can leave a registration after a cancelled job.
git worktree add --force --detach "$USERSPACE_OUT/published-source" "$published_sha"
python3 - "$assets/$archive" "$USERSPACE_OUT/published-bin" <<'PY'
import pathlib, shutil, sys, tarfile
destination = pathlib.Path(sys.argv[2])
destination.mkdir(mode=0o700)
with tarfile.open(sys.argv[1]) as bundle:
    members = [m for m in bundle.getmembers() if m.name == 'olivares']
    if len(members) != 1 or not members[0].isfile():
        raise SystemExit('published binary must be one regular archive member')
    with bundle.extractfile(members[0]) as source, (destination / 'olivares').open('xb') as target:
        shutil.copyfileobj(source, target)
(destination / 'olivares').chmod(0o755)
PY

# The check's own tests, then the native contracts of both binaries.
(
	export GOMAXPROCS=4 GOFLAGS=-p=2
	python3 -m unittest discover -s scripts/userspace -p 'test_*.py' -v
	go vet scripts/userspace/source.go
	bash scripts/check-migrations.sh
	python3 scripts/userspace/capture.py --root "$USERSPACE_OUT/published-source" \
		--binary "$USERSPACE_OUT/published-bin/olivares" --output "$USERSPACE_OUT/published.json"
	python3 scripts/userspace/capture.py --root "$PWD" \
		--binary "$candidate" --output "$USERSPACE_OUT/candidate.json"
)

ensure_pg_client

rc=0
python3 scripts/userspace/check-userspace.py "$USERSPACE_OUT/published.json" "$USERSPACE_OUT/candidate.json" \
	> "$USERSPACE_OUT/findings.json" || rc=1
cat "$USERSPACE_OUT/findings.json"
for engine in sqlite postgres; do
	python3 scripts/userspace/upgrade.py --database "$engine" \
		--published "$USERSPACE_OUT/published-bin/olivares" \
		--candidate "$candidate" \
		--output "$USERSPACE_OUT/$engine" || rc=1
done
exit "$rc"
