#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Hermetic battery verifying large-object (>threshold) S3 multipart upload and S3 SigV4 streaming readback
# in scripts/publish-package-repositories.sh without touching real Cloudflare endpoints.
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/pkg-multipart-test.XXXXXX")"
trap 'rm -rf -- "$work"' EXIT

mkdir -p "$work/repo/scripts" "$work/repo/docs-site" "$work/repo/packaging/repositories" \
  "$work/bin" "$work/r2" "$work/evidence" "$work/tree/keys"
cp "$root/scripts/publish-package-repositories.sh" "$work/repo/scripts/"
cp "$root/scripts/assemble-package-repository-publish-tree.py" "$work/repo/scripts/"
cp "$root/scripts/install.sh" "$work/repo/scripts/"
cp "$root/docs-site/package.json" "$work/repo/docs-site/"
cp "$root/packaging/repositories/dnf-repo.template" "$work/repo/packaging/repositories/"

wrangler_pin="$(sed -nE 's/^[[:space:]]*"wrangler": "([0-9]+\.[0-9]+\.[0-9]+)",?$/\1/p' "$root/docs-site/package.json")"
log="$work/calls.log"
: >"$log"

cat >"$work/bin/wrangler" <<EOF
#!/usr/bin/env bash
set -euo pipefail
if [[ "\${1:-}" == --version ]]; then echo "$wrangler_pin"; exit 0; fi
op="\${3:-}"
target="\${4:-}"
key="\${target#*/}"
file=""
shift 4
while [[ \$# -gt 0 ]]; do
  case "\$1" in --file) file="\$2"; shift 2 ;; *) shift ;; esac
done
printf 'wrangler %s %s\n' "\$op" "\$key" >>"$log"
dest="$work/r2/\$key"
case "\$op" in
  put)
    size=\$(wc -c <"\$file" | tr -d '[:space:]')
    if (( size >= 100 )); then echo "wrangler refused large put (\$size bytes)" >&2; exit 1; fi
    mkdir -p "\$(dirname "\$dest")"; cp "\$file" "\$dest" ;;
  get)
    [[ -f "\$dest" ]] || { echo "✘ [ERROR] The specified key does not exist." >&2; exit 1; }
    cp "\$dest" "\$file" ;;
  delete) rm -f "\$dest" ;;
esac
EOF
chmod +x "$work/bin/wrangler"

cat >"$work/repo/scripts/multipart-object-put.py" <<EOF
#!/usr/bin/env python3
import argparse, os, pathlib, shutil, sys
ap = argparse.ArgumentParser()
ap.add_argument("--get", action="store_true")
for k in ("endpoint", "bucket", "key", "file"):
    ap.add_argument("--" + k, required=True)
ap.add_argument("--content-type")
ap.add_argument("--cache-control")
args = ap.parse_args()
assert os.environ.get("R2_TOKEN_ID") == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", os.environ.get("R2_TOKEN_ID")
assert os.environ.get("CLOUDFLARE_API_TOKEN") == "test-cf-token"
assert args.endpoint == "https://0123456789abcdef0123456789abcdef.r2.cloudflarestorage.com"
dst = pathlib.Path("$work/r2") / args.key
if args.get:
    with open("$log", "a", encoding="utf-8") as fh:
        fh.write(f"multipart get {args.key}\n")
    # Fault injection is gated strictly to canonical (non-staging) reads so verify_stage passes
    # and the fault exercises promote_one directly.
    if not args.key.startswith("staging/") and "_10007_" in args.key:
        fault = os.environ.get("STUB_GET_FAULT", "")
        if fault == "404_bucket":
            print(f"multipart-object-put: {args.key}: get refused: HTTP 404 NoSuchBucket", file=sys.stderr)
            sys.exit(1)
        if fault == "404_html":
            print(f"multipart-object-put: {args.key}: get refused: HTTP 404", file=sys.stderr)
            sys.exit(1)
        if fault == "403_misleading":
            print(f"multipart-object-put: {args.key}: get refused: HTTP 403 AccessDenied", file=sys.stderr)
            sys.exit(1)
        if fault == "500":
            print(f"multipart-object-put: {args.key}: get failed after 3 attempt(s): HTTP 500", file=sys.stderr)
            sys.exit(3)
        if fault == "truncated":
            print(f"multipart-object-put: {args.key}: truncated S3 read", file=sys.stderr)
            sys.exit(3)
    if dst.is_file():
        shutil.copyfile(dst, args.file)
        sys.exit(0)
    print(f"multipart-object-put: NoSuchKey: {args.key}", file=sys.stderr)
    sys.exit(4)
with open("$log", "a", encoding="utf-8") as fh:
    fh.write(f"multipart put {args.key} ct={args.content_type} cc={args.cache_control}\n")
dst.parent.mkdir(parents=True, exist_ok=True)
shutil.copyfile(args.file, dst)
EOF
chmod +x "$work/repo/scripts/multipart-object-put.py"

cat >"$work/bin/curl" <<EOF
#!/usr/bin/env bash
set -euo pipefail
out="" url=""
while [[ \$# -gt 0 ]]; do
  case "\$1" in
    -o) out="\$2"; shift 2 ;;
    -w|-H|--max-time) shift 2 ;;
    -s) shift ;;
    http*) url="\$1"; shift ;;
    *) shift ;;
  esac
done
header="\$(cat)"
[[ "\$header" == "Authorization: Bearer test-cf-token" ]] || { echo "bad stdin header" >&2; exit 9; }
case "\$url" in
  https://api.cloudflare.com/client/v4/accounts/*/tokens/verify)
    printf 'curl verify %s\n' "\$url" >>"$log"
    printf '{"success":true,"result":{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}' >"\$out"
    printf '200' ;;
  *) echo "unexpected curl url: \$url" >&2; exit 9 ;;
esac
EOF
chmod +x "$work/bin/curl"

python3 -I - "$root/scripts/assemble-package-repository-publish-tree.py" "$work/tree" "$root/packaging/repositories/dnf-repo.template" "$root/packaging/windows/olivares-package-repository.asc" << 'PY'
import importlib.util, pathlib, sys
spec = importlib.util.spec_from_file_location("asm", sys.argv[1])
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)
tree = pathlib.Path(sys.argv[2])
pub_asc = pathlib.Path(sys.argv[4]).read_text(encoding="utf-8")
def write(rel, data):
    f = tree / rel
    f.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(data, bytes): f.write_bytes(data)
    else: f.write_text(data, encoding="utf-8")
write("keys/olivares-package-repository.asc", pub_asc)
write("keys/olivares-packages-apk.rsa.pub", "apkkey\n")
write("olivares-packages.asc", pub_asc)
write("olivares-packages.gpg", b"gpg")
write("olivares.sources", mod.sources_file(mod.CANONICAL_ORIGIN, pub_asc))
write("olivares.repo", mod.repo_file(mod.CANONICAL_ORIGIN, pathlib.Path(sys.argv[3]).read_text(encoding="utf-8")))
for ch in ("stable", "security"):
    write(f"{ch}/apt/dists/{ch}/InRelease", "inrelease\n")
    write(f"{ch}/repository-manifest.json", "{}\n")
    for arch in ("x86_64", "aarch64"):
        write(f"{ch}/rpm/{arch}/repodata/repomd.xml", "<repomd/>\n")
        write(f"{ch}/rpm/{arch}/repodata/repomd.xml.asc", "sig\n")
        write(f"{ch}/apk/{arch}/APKINDEX.tar.gz", b"apkidx")
    write(f"{ch}/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm", b"R" * 256)
    write(f"{ch}/rpm/x86_64/olivares_1.0.0_10007_amd64.rpm", b"Q" * 256)
PY
for f in apt rpm apk; do printf 'run-1-attempt-1' >"$work/evidence/$f.ok"; done

export PATH="$work/bin:$PATH"
export TMPDIR="$work"
export OLIVARES_WRANGLER_BIN="$work/bin/wrangler"
export OLIVARES_R2_MULTIPART_THRESHOLD=100
export OLIVARES_PACKAGE_PUBLISH_APPROVED=1
export CLOUDFLARE_ACCOUNT_ID=0123456789abcdef0123456789abcdef
export CLOUDFLARE_API_TOKEN=test-cf-token

# 1. Stage routes large RPMs through multipart put + S3 SigV4 get, small files through wrangler
bash "$work/repo/scripts/publish-package-repositories.sh" --mode stage --apply \
  --bucket olivares-packages-sandbox --tree "$work/tree" --staging-id run-1-attempt-1
grep -q "multipart put staging/run-1-attempt-1/stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm" "$log"
grep -q "multipart get staging/run-1-attempt-1/stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm" "$log"
grep -q "wrangler put staging/run-1-attempt-1/stable/apt/dists/stable/InRelease" "$log"
test "$(grep -c "^curl verify " "$log")" -eq 1

# 2. Promote routes absent (rc=4) -> multipart put -> S3 SigV4 get readback
bash "$work/repo/scripts/publish-package-repositories.sh" --mode promote --apply \
  --bucket olivares-packages-sandbox --tree "$work/tree" --staging-id run-1-attempt-1 --evidence-dir "$work/evidence"
grep -q "multipart put stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm" "$log"
grep -q "multipart get stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm" "$log"

# 3. Re-promote with matching immutable large RPM is idempotent (zero second put!)
before_puts="$(grep -c "multipart put stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm" "$log" || true)"
bash "$work/repo/scripts/publish-package-repositories.sh" --mode promote --apply \
  --bucket olivares-packages-sandbox --tree "$work/tree" --staging-id run-1-attempt-1 --evidence-dir "$work/evidence"
after_puts="$(grep -c "multipart put stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm" "$log" || true)"
test "$before_puts" -eq "$after_puts"

# 4..8. Mutants: non-NoSuchKey 404/403/500/truncated faults reach promote_one (after verify_stage passes)
# and MUST fail closed with rc=2 + COULD NOT LOOK, even when a key name contains "10007"!
for fault in 404_bucket 404_html 403_misleading 500 truncated; do
  puts_before="$(grep -c "^multipart put .*_10007_" "$log" || true)"
  err_out="$work/fault-$fault.err"
  set +e
  STUB_GET_FAULT="$fault" bash "$work/repo/scripts/publish-package-repositories.sh" --mode promote --apply \
    --bucket olivares-packages-sandbox --tree "$work/tree" --staging-id run-1-attempt-1 --evidence-dir "$work/evidence" >/dev/null 2>"$err_out"
  rc=$?
  set -e
  test "$rc" -eq 2 || { echo "FAIL fault=$fault: expected rc=2, got rc=$rc" >&2; cat "$err_out" >&2; exit 1; }
  grep -q "COULD NOT LOOK.*olivares_1.0.0_10007_amd64.rpm" "$err_out" || { echo "FAIL fault=$fault: did not hit _10007_ key in promote_one" >&2; cat "$err_out" >&2; exit 1; }
  puts_after="$(grep -c "^multipart put .*_10007_" "$log" || true)"
  test "$puts_before" -eq "$puts_after" || { echo "FAIL fault=$fault: fault triggered an unexpected put for _10007_ key!" >&2; exit 1; }
done

# 9. Mutant: immutable large RPM collision refuses overwrite with rc=1!
printf '%0.sX' {1..256} >"$work/r2/stable/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm"
set +e
bash "$work/repo/scripts/publish-package-repositories.sh" --mode promote --apply \
  --bucket olivares-packages-sandbox --tree "$work/tree" --staging-id run-1-attempt-1 --evidence-dir "$work/evidence" >/dev/null 2>&1
rc=$?
set -e
test "$rc" -eq 1

echo "test-package-publish-multipart: OK — 9/9 cases green"
