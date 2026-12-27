#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Finish the draft's native set before provenance and the publication ceremony.
set -euo pipefail
root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "$0")/.." && pwd)}"
cd "$root"
repo="${RELEASE_GITHUB_OWNER:?}/${RELEASE_GITHUB_NAME:?}"
tag="${RELEASE_TAG:?}"
version="${RELEASE_VERSION:?}"
[[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ && "$tag" =~ ^[A-Za-z0-9][A-Za-z0-9.-]*$ ]] || {
  printf '%s\n' 'native publication: invalid repository or tag' >&2; exit 1;
}
[[ "$version" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { printf '%s\n' 'native publication: version must be MAJOR.MINOR.PATCH' >&2; exit 1; }
[[ "$tag" == "$version" ]] || { printf '%s\n' 'native publication: tag/version mismatch' >&2; exit 1; }
# A draft is visible in the paginated release list, not the published-tag route.
release="$(gh api --paginate "repos/$repo/releases?per_page=100" | jq -es --arg tag "$tag" '
  if length > 0 and all(type == "array") then
    [.[][] | select(.tag_name == $tag)] |
    if length == 1 then .[0] else error("expected one release for the tag") end
  else error("release inventory is not a stream of arrays") end')"
jq -e --arg tag "$tag" '.tag_name == $tag and .draft == true and .prerelease == false and (.id | type == "number")' <<<"$release" >/dev/null || {
  printf '%s\n' 'native publication: target must be the exact non-prerelease draft' >&2; exit 1;
}
release_id="$(jq -r .id <<<"$release")"
# A rehearsal uses the exact bare release identity in its validated disposable
# repository. Keep the snapshot builder path explicit without relaxing this
# publisher's production grammar or draft/signing/upload checks.
build_args=()
[[ "${RELEASE_MODE:-production}" != rehearsal ]] || build_args+=(--snapshot)
python3 scripts/build-native-release-packages.py --version "$version" --dist dist "${build_args[@]}"
win_stage="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/olivares-windows-stage.XXXXXX")"
trap 'rm -rf "$win_stage"' EXIT
win_args=(--deb "dist/olivares_${version}_linux_amd64.deb" --out "$win_stage")
if [[ -n "${WINDOWS_SIGNING_PFX_B64:-}" || -n "${WINDOWS_SIGNING_PFX:-}" || -n "${WINDOWS_SIGNING_PASS:-}" ]]; then
  [[ ( -n "${WINDOWS_SIGNING_PFX_B64:-}" || -n "${WINDOWS_SIGNING_PFX:-}" ) && -n "${WINDOWS_SIGNING_PASS:-}" ]] || {
    printf '%s\n' 'native publication: WINDOWS_SIGNING_PFX(_B64) and WINDOWS_SIGNING_PASS must both be set' >&2
    exit 1
  }
  pfx_file="$win_stage/signing.p12"
  pass_file="$win_stage/signing.pass"
  if [[ -n "${WINDOWS_SIGNING_PFX_B64:-}" ]]; then
    printf '%s' "$WINDOWS_SIGNING_PFX_B64" | base64 -d >"$pfx_file"
  else
    cp "$WINDOWS_SIGNING_PFX" "$pfx_file"
  fi
  printf '%s' "$WINDOWS_SIGNING_PASS" >"$pass_file"
  chmod 0600 "$pfx_file" "$pass_file"
  win_args+=(--pfx "$pfx_file" --pass-file "$pass_file")
  if [[ -n "${WINDOWS_SIGNING_CA_PEM:-}" ]]; then
    ca_file="$win_stage/signing-ca.pem"
    printf '%s\n' "$WINDOWS_SIGNING_CA_PEM" >"$ca_file"
    chmod 0600 "$ca_file"
    win_args+=(--cafile "$ca_file")
  fi
fi
bash packaging/windows/build-installer.sh "${win_args[@]}"
windows_exe="OlivaresAI-Setup-${version}-x64.exe"
[[ -s "$win_stage/$windows_exe" ]] || {
  printf '%s\n' "native publication: missing expected Windows setup $windows_exe" >&2
  exit 1
}
mv -f "$win_stage/$windows_exe" "dist/$windows_exe"
python3 - "$version" "dist/$windows_exe" dist/checksums.txt <<'PY'
import hashlib, pathlib, sys
name = f'OlivaresAI-Setup-{sys.argv[1]}-x64.exe'
exe = pathlib.Path(sys.argv[2])
cs_path = pathlib.Path(sys.argv[3])
digest = hashlib.sha256(exe.read_bytes()).hexdigest()
rows = {}
if cs_path.exists():
    for raw in cs_path.read_text(encoding='utf-8').splitlines():
        if raw.strip():
            d, n = raw.split(None, 1)
            rows[n.strip()] = d.strip()
rows[name] = digest
tmp = cs_path.with_name(cs_path.name + '.next')
tmp.write_text(''.join(f'{d}  {n}\n' for n, d in sorted(rows.items())), encoding='utf-8')
tmp.replace(cs_path)
PY
certificate=''
if [[ "${COSIGN_MODE:-keyless}" == keyless ]]; then certificate=dist/checksums.txt.pem; fi
bash scripts/cosign-verified.sh --scan-checksums dist/checksums.txt sign-blob \
  --output-signature=dist/checksums.txt.sig --output-certificate="$certificate" dist/checksums.txt --yes
assets=(dist/checksums.txt dist/checksums.txt.sig)
[[ -z "$certificate" ]] || assets+=("$certificate")
for arch in amd64 arm64; do
  for fmt in deb rpm apk; do assets+=("dist/olivares_${version}_linux_${arch}.${fmt}"); done
  for fmt in deb rpm; do assets+=("dist/olivares-documents_${version}_linux_${arch}.${fmt}"); done
done
assets+=("dist/olivares_${version}_linux_amd64.pkg.tar.zst")
# The product's SELinux policy package, which the rpm requires on a host with the targeted policy.
assets+=("dist/olivares-selinux_${version}_linux_noarch.rpm")
assets+=("dist/$windows_exe")
# Re-read the retained draft immediately before upload. GitHub provides no CAS;
# this detects observed changes and retains the serialized release ceremony.
release="$(gh api "repos/$repo/releases/$release_id")"
jq -e --arg tag "$tag" --argjson id "$release_id" '.id == $id and .tag_name == $tag and .draft == true and .prerelease == false' <<<"$release" >/dev/null || {
  printf '%s\n' 'native publication: draft changed before upload' >&2; exit 1;
}
gh release upload "$tag" --repo "$repo" --clobber "${assets[@]}"
