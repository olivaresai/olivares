#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Native clean-client leg for DIST-24-06. It deliberately imports the public key
# from the repository's published keys/ surface, then asks the distribution's own
# package manager to refresh and fetch. The final cmp binds those fetched bytes to
# the authenticated GitHub Release asset supplied separately by the caller.
set -euo pipefail
LC_ALL=C
export LC_ALL
# shellcheck source=lib/private-origin.sh
. "$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/lib/private-origin.sh"

family=""
image=""
repository=""
repository_url=""
private_origin=""
assets=""
version=""
previous=""
evidence_file=""
staging_id=""
inside=0

usage() {
	printf '%s\n' 'usage: package-repository-client-ci.sh --family apt|rpm|apk --image IMAGE (--repository ABS|--repository-url HTTPS) --assets ABS --version MAJOR.MINOR.PATCH [--previous MAJOR.MINOR.PATCH] [--evidence-file ABS --staging-id run-N-attempt-N]' \
		'       package-repository-client-ci.sh --family apt --image IMAGE --private-origin http(s)://PRIVATE-ADDRESS[:PORT] --assets ABS --version MAJOR.MINOR.PATCH' \
		'  --previous: the release the repository keeps beside VERSION (apt and apk): the host also goes back to it and forward again' \
		'  --private-origin: a test-key staging repository on a 10/8, 172.16/12, 192.168/16, 127/8 or [fd00::/8] address (scripts/lib/private-origin.sh); never published, no evidence'
}

while [[ "$#" -gt 0 ]]; do
	case "$1" in
	--family) family="${2:-}"; shift 2 ;;
	--image) image="${2:-}"; shift 2 ;;
	--repository) repository="${2:-}"; shift 2 ;;
	--repository-url) repository_url="${2:-}"; shift 2 ;;
	--private-origin) private_origin="${2-}"; private_origin_set=1; shift 2 ;;
	--assets) assets="${2:-}"; shift 2 ;;
	--version) version="${2:-}"; shift 2 ;;
	--previous) previous="${2:-}"; shift 2 ;;
	--evidence-file) evidence_file="${2:-}"; shift 2 ;;
	--staging-id) staging_id="${2:-}"; shift 2 ;;
	--inside) inside=1; shift ;;
	-h | --help) usage; exit 0 ;;
	*) printf 'package-repository-client: unknown argument: %s\n' "$1" >&2; exit 2 ;;
	esac
done

case "$family" in apt | rpm | apk) ;; *) usage >&2; exit 2 ;; esac
[[ "$version" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { usage >&2; exit 2; }
if [[ -n "$previous" ]]; then
	[[ "$family" != rpm ]] && [[ "$previous" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { usage >&2; exit 2; }
fi

fail() { printf 'package-repository-client: FINDING — %s\n' "$*" >&2; exit 1; }
blind() { printf 'package-repository-client: COULD NOT LOOK — %s\n' "$*" >&2; exit 2; }

# The published rpm repository carries S3's re-signed rpms and is checked by
# dnf-repository-client.sh (pkg_gpgcheck=1, repo_gpgcheck=1, pinned key). This
# rpm path (gpgcheck=0, release-byte comparison) stays for local trees only.
if [[ "$family" == rpm && ( -n "$repository_url" || -n "${CLIENT_REPOSITORY_URL:-}" ) ]]; then
	blind 'the published rpm repository is checked by dnf-repository-client.sh, not this gpgcheck=0 client'
fi

if [[ "$inside" -eq 0 ]]; then
	[[ -n "$image" ]] || blind '--image is required'
	if [[ -n "${private_origin_set:-}" ]]; then
		# A private staging repository: opt-in, apt only (the rpm repository is checked by
		# dnf-repository-client.sh, and a candidate tree has no apk), never with evidence.
		[[ "$family" == apt ]] || blind '--private-origin serves a candidate tree: apt here, rpm through dnf-repository-client.sh, no apk'
		[[ -z "$repository" && -z "$repository_url" ]] || blind '--private-origin excludes --repository and --repository-url'
		[[ -z "$evidence_file" && -z "$staging_id" ]] || blind 'a private staging repository writes no publication evidence'
		private_origin_ok "$private_origin" || \
			blind '--private-origin must be http(s)://ADDRESS[:PORT] on 10/8, 172.16/12, 192.168/16, 127/8 or [fd00::/8]'
		repository_url="$private_origin"
	elif [[ -n "$repository_url" ]]; then
		[[ -z "$repository" ]] || blind 'choose one of --repository or --repository-url'
		[[ "$repository_url" =~ ^https://packages[.]olivares[.]ai(/staging/run-[0-9]+-attempt-[0-9]+)?$ ]] || \
			blind '--repository-url must be the reviewed canonical or staging HTTPS origin'
	else
		[[ "$repository" == /* && -d "$repository" ]] || blind '--repository must be an existing absolute directory'
	fi
	[[ "$assets" == /* && -d "$assets" ]] || blind '--assets must be an existing absolute directory'
	if [[ -n "$evidence_file" || -n "$staging_id" ]]; then
		[[ -n "$repository_url" ]] || blind 'evidence is valid only for a remote repository'
		[[ "$evidence_file" == /* && ! -e "$evidence_file" ]] || blind '--evidence-file must be a new absolute path'
		[[ "$staging_id" =~ ^run-[0-9]+-attempt-[0-9]+$ ]] || blind '--staging-id must be run-N-attempt-N'
		[[ "$repository_url" == "https://packages.olivares.ai/staging/$staging_id" ]] || \
			blind 'evidence staging-id differs from the repository URL'
	fi
	command -v docker >/dev/null 2>&1 || blind 'docker is unavailable; native clean client did not run'
	docker_args=(run --rm --pull=always \
		--env CLIENT_FAMILY="$family" \
		--env CLIENT_VERSION="$version" \
		--env CLIENT_PREVIOUS="$previous" \
		--volume "$assets:/release:ro" \
		--volume "$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd):/tracked-scripts:ro")
	if [[ -n "$private_origin" ]]; then
		docker_args+=(--env CLIENT_REPOSITORY_URL="$repository_url" --env CLIENT_PRIVATE_ORIGIN="$private_origin")
	elif [[ -n "$repository_url" ]]; then
		docker_args+=(--env CLIENT_REPOSITORY_URL="$repository_url")
	else
		docker_args+=(--volume "$repository:/repository:ro")
	fi
	docker "${docker_args[@]}" "$image" /bin/sh -eu -c \
		'if ! command -v bash >/dev/null 2>&1; then apk add --no-cache bash; fi
		exec bash /tracked-scripts/package-repository-client-ci.sh --inside \
			--family "$CLIENT_FAMILY" --version "$CLIENT_VERSION" --previous "$CLIENT_PREVIOUS"'
	if [[ -n "$evidence_file" ]]; then
		printf '%s\n' "$staging_id" >"$evidence_file"
		chmod 0600 "$evidence_file"
	fi
	exit 0
fi

[[ "$repository" == "" && "$assets" == "" && "$image" == "" && "$evidence_file" == "" && "$staging_id" == "" ]] || blind 'internal client received host paths'
repository_url="${CLIENT_REPOSITORY_URL:-}"
private_origin="${CLIENT_PRIVATE_ORIGIN:-}"
curl_proto='=https'
if [[ -n "$private_origin" && "$repository_url" == "$private_origin" && "$family" == apt ]] && private_origin_ok "$private_origin"; then
	curl_proto='=http,https'
elif [[ -n "$repository_url" ]]; then
	[[ "$repository_url" =~ ^https://packages[.]olivares[.]ai(/staging/run-[0-9]+-attempt-[0-9]+)?$ ]] || blind 'internal remote origin is outside the reviewed domain'
else
	[[ -d /repository/stable ]] || blind 'clean client repository mount is absent'
fi
[[ -d /release ]] || blind 'clean client release mount is absent'
work=/client-download
mkdir -p "$work"

one_file() {
	local pattern="$1"
	local found=()
	mapfile -t found < <(find "$work" -maxdepth 1 -type f -name "$pattern" -print)
	[[ "${#found[@]}" -eq 1 ]] || fail "client fetched ${#found[@]} files matching $pattern, expected 1"
	printf '%s\n' "${found[0]}"
}

fetch_key() {
	local proto="$1" url="$2" dest="$3"
	local hdr="$work/.fetch-key-headers" rc=0
	rm -f "$hdr"
	curl --fail --silent --show-error --proto "$proto" -D "$hdr" "$url" -o "$dest" || rc=$?
	if [[ "$rc" -ne 0 ]]; then
		printf 'package-repository-client: HTTP fetch failed (curl rc=%s) for %s\n' "$rc" "$url" >&2
		grep -iE '^(HTTP/|server:|cf-mitigated:|cf-ray:|content-type:|location:)' "$hdr" >&2 || true
		rm -f "$hdr"
		return "$rc"
	fi
	rm -f "$hdr"
}

case "$family" in
apt)
	command -v apt-get >/dev/null 2>&1 || blind 'apt-get is absent in the apt client'
	if [[ -n "$repository_url" ]]; then
		apt-get -o Acquire::Languages=none update
		DEBIAN_FRONTEND=noninteractive apt-get -y --no-install-recommends install ca-certificates curl
		fetch_key "$curl_proto" \
			"$repository_url/keys/olivares-package-repository.asc" \
			/usr/share/keyrings/olivares-package-repository.asc
		apt_origin="$repository_url/stable/apt"
		olivares_list=/etc/apt/sources.list.d/olivares.list
		printf 'deb [signed-by=/usr/share/keyrings/olivares-package-repository.asc] %s stable main\n' "$apt_origin" \
			>"$olivares_list"
		# Verify signed metadata and fetch the package bytes exclusively from Olivares
		# before keeping Debian's base repositories enabled for runtime dependencies.
		apt-get -o Acquire::Languages=none \
			-o "Dir::Etc::sourcelist=$olivares_list" \
			-o Dir::Etc::sourceparts=- \
			update
		(cd "$work" && apt-get \
			-o "Dir::Etc::sourcelist=$olivares_list" \
			-o Dir::Etc::sourceparts=- \
			download "olivares=$version")
		apt-get -o Acquire::Languages=none update
		install_uris="$(apt-get -o Acquire::Languages=none --no-install-recommends --print-uris -y install "olivares=$version")"
		olivares_uri_count=0
		olivares_uri=""
		while IFS= read -r uri_line; do
			case "$uri_line" in
			"'"*"' olivares_${version}_"*)
				olivares_uri="$uri_line"
				olivares_uri_count=$((olivares_uri_count + 1))
				;;
			esac
		done <<<"$install_uris"
		[[ "$olivares_uri_count" -eq 1 ]] || \
			fail "apt install resolved ${olivares_uri_count} olivares=${version} URIs, expected 1"
		[[ "$olivares_uri" == "'$apt_origin/"* ]] || \
			fail "apt install resolved olivares=${version} outside ${apt_origin}: ${olivares_uri}"
		DEBIAN_FRONTEND=noninteractive apt-get -y --no-install-recommends install "olivares=$version"
	else
		cp /repository/keys/olivares-package-repository.asc /usr/share/keyrings/olivares-package-repository.asc
		apt_origin=file:/repository/stable/apt
		find /etc/apt/sources.list.d -mindepth 1 -maxdepth 1 -type f -delete 2>/dev/null || true
		printf 'deb [signed-by=/usr/share/keyrings/olivares-package-repository.asc] %s stable main\n' "$apt_origin" \
			>/etc/apt/sources.list
		apt-get -o Acquire::Languages=none update
		(cd "$work" && apt-get download "olivares=$version")
		apt-get -y install "olivares=$version"
	fi
	downloaded="$(one_file 'olivares_*.deb')"
	release_asset="/release/olivares_${version}_linux_amd64.deb"
	;;
rpm)
	command -v dnf >/dev/null 2>&1 || blind 'dnf is absent in the rpm client'
	if [[ -n "$repository_url" ]]; then
		dnf -y install ca-certificates curl
		rpm_origin="$repository_url/stable/rpm/x86_64"
		rpm_key="$repository_url/keys/olivares-package-repository.asc"
	else
		rpm_origin=file:///repository/stable/rpm/x86_64
		rpm_key=file:///repository/keys/olivares-package-repository.asc
	fi
	cat >/etc/yum.repos.d/olivares.repo <<REPO
[olivares]
name=Olivares AI stable
baseurl=$rpm_origin
enabled=1
gpgcheck=0
repo_gpgcheck=1
gpgkey=$rpm_key
metadata_expire=0
REPO
	dnf -y makecache --disablerepo='*' --enablerepo=olivares
	dnf -y download --disablerepo='*' --enablerepo=olivares --destdir="$work" "olivares-$version-1"
	dnf -y install --disablerepo='*' --enablerepo=olivares "olivares-$version-1"
	downloaded="$(one_file '*.rpm')"
	release_asset="/release/olivares_${version}_linux_amd64.rpm"
	;;
apk)
	command -v apk >/dev/null 2>&1 || blind 'apk is absent in the APK client'
	if [[ -n "$repository_url" ]]; then
		apk add --no-cache ca-certificates curl
		key=/etc/apk/keys/olivares-packages-apk.rsa.pub
		fetch_key '=https' \
			"$repository_url/keys/olivares-packages-apk.rsa.pub" "$key"
		apk_origin="$repository_url/stable/apk"
		olivares_repos=/etc/apk/olivares.repositories
		printf '%s\n' "$apk_origin" >"$olivares_repos"
		# Verify signed APKINDEX and fetch the package bytes exclusively from Olivares
		# while keeping Alpine's default repositories available for runtime dependencies.
		# apk-tools 3 non-recursive fetch matches by package name; exact version is enforced
		# below by one_file, cmp -s and apk add.
		apk --repositories-file "$olivares_repos" update
		apk --repositories-file "$olivares_repos" fetch --output "$work" olivares
		printf '@olivares %s\n' "$apk_origin" >>/etc/apk/repositories
		apk update
		apk add "olivares@olivares=$version"
	else
		key="$(find /repository/keys -maxdepth 1 -type f -name '*.rsa.pub' -print)"
		[[ -n "$key" && "$(printf '%s\n' "$key" | wc -l)" -eq 1 ]] || fail 'published APK key inventory is not exact'
		cp "$key" "/etc/apk/keys/${key##*/}"
		apk_origin=file:///repository/stable/apk
		printf '%s\n' "$apk_origin" >/etc/apk/repositories
		apk update
		apk fetch --output "$work" olivares
		apk add "olivares=$version"
	fi
	downloaded="$(one_file "olivares-${version}.apk")"
	release_asset="/release/olivares_${version}_linux_amd64.apk"
	;;
esac

[[ -f "$release_asset" ]] || blind "authenticated release asset is absent: $release_asset"
cmp -s "$downloaded" "$release_asset" || fail 'native client package is not byte-identical to release asset'
[[ -x /usr/bin/olivares ]] || fail 'native package manager did not install /usr/bin/olivares executable'

# The repository keeps the release before this one: the commands of the upgrade guide go back to it, and a plain upgrade
# takes this one again.
installed_is() {
	local wanted="$1" found
	case "$family" in
	apt) found="olivares-$(dpkg-query --show --showformat='${Version}' olivares)" ;;
	apk) found="$(apk list --installed olivares)"; found="${found%% *}" ;;
	esac
	[[ "$found" == "olivares-$wanted" ]] || fail "the host has $found, not olivares $wanted"
}
if [[ -n "$previous" ]]; then
	if [[ "$family" == apt ]]; then
		export DEBIAN_FRONTEND=noninteractive
		apt-get -y --no-install-recommends --allow-downgrades install "olivares=$previous"
		installed_is "$previous"
		apt-get -y --no-install-recommends install --only-upgrade olivares
	else
		apk_name=olivares
		[[ -z "$repository_url" ]] || apk_name=olivares@olivares
		apk add "$apk_name=$previous"
		installed_is "$previous"
		apk add --upgrade "$apk_name"
	fi
	installed_is "$version"
	printf 'package-repository-client: %s went back from %s to %s and forward again\n' "$family" "$version" "$previous"
fi
printf 'package-repository-client: LIVE OK — %s verified signed stable metadata and byte-identical %s\n' \
	"$family" "${release_asset##*/}"
