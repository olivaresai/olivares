#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Offline tests for scripts/userspace/ensure-pg16-client.sh and its workflow wiring."""
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / 'scripts/userspace/ensure-pg16-client.sh'
FETCHER = ROOT / 'scripts/fetch-pinned.sh'
PITR_SCRIPT = ROOT / 'scripts/ensure-pitr-pg-binaries.sh'
COMPAT = ROOT / 'scripts/userspace/compat.sh'
WORKFLOW = ROOT / '.github/workflows/pr-ci.yml'


def build_deb(staging: Path, out_deb: Path, pkg: str, ver: str, arch: str, files: dict[str, tuple[str, int]]) -> tuple[int, str]:
    """Create a real .deb with dpkg-deb --build and return (size, sha256)."""
    deb_root = staging / f'{pkg}-{ver}'
    debian = deb_root / 'DEBIAN'
    debian.mkdir(parents=True)
    (debian / 'control').write_text(
        f'Package: {pkg}\nVersion: {ver}\nArchitecture: {arch}\n'
        'Maintainer: Test <test@example.invalid>\nDescription: test fixture\n'
    )
    for rel, (content, mode) in files.items():
        target = deb_root / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)
        target.chmod(mode)
    subprocess.run(['dpkg-deb', '--build', '--root-owner-group', str(deb_root), str(out_deb)],
                   check=True, capture_output=True, text=True, timeout=30)
    data = out_deb.read_bytes()
    return len(data), hashlib.sha256(data).hexdigest()


def patched_script(dest: Path, *, pg_pins_file: Path | None, pg_packages: list[str], extra_rows: list[str]) -> Path:
    """Replace only the sentinel-delimited PINS block in a private copy of ensure-pg16-client.sh.

    The copy sits in dest/scripts/userspace/ with the real fetcher in dest/scripts/, where it looks for it."""
    text = SCRIPT.read_text()
    start = text.index('# >>> PINS\n')
    end = text.index('# <<< PINS\n') + len('# <<< PINS\n')
    pkgs_literal = ' '.join(pg_packages)
    block = (
        '# >>> PINS\n'
        'OS_SUPPORTED=Linux\n'
        'ARCH_SUPPORTED=x86_64\n'
        'DEB_ARCH=amd64\n'
        'PG_MAJOR=16\n'
        'LIBDIR=usr/lib/x86_64-linux-gnu\n'
        'TOOLS=(pg_dump pg_restore psql)\n'
        f'PG_PINS_FILE={str(pg_pins_file) if pg_pins_file else "/nonexistent"!r}\n'
        f'PG_PINS_PACKAGES=({pkgs_literal})\n'
        "EXTRA_ROWS='\n" + '\n'.join(extra_rows) + "\n'\n"
        '# <<< PINS\n'
    )
    copy = dest / 'scripts/userspace/ensure-pg16-client.sh'
    copy.parent.mkdir(parents=True)
    copy.write_text(text[:start] + block + text[end:])
    copy.chmod(0o755)
    shutil.copy(FETCHER, dest / 'scripts/fetch-pinned.sh')
    return copy


def serving_curl(artifacts: Path) -> str:
    """A curl port that serves the fixture named by the URL's last segment, and records nothing else."""
    return (
        '#!/bin/sh\n'
        'out=; url=\n'
        'while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift 2;; https://*) url=$1; shift;; *) shift;; esac; done\n'
        f'cp "{artifacts}/${{url##*/}}" "$out"\n'
    )


CANARY_CURL = '#!/bin/sh\necho "network canary: curl must not be invoked" >&2\nexit 97\n'


class UserspacePg16ClientManifest(unittest.TestCase):
    def test_production_pins_share_pgdg_source_and_stage_only_client_packages(self) -> None:
        text = SCRIPT.read_text()
        block = text.split('# >>> PINS\n', 1)[1].split('# <<< PINS\n', 1)[0]
        # libpq5 and postgresql-client-16 must come from scripts/ensure-pitr-pg-binaries.sh,
        # never duplicated with separate URLs/digests inside ensure-pg16-client.sh.
        self.assertNotIn('apt-archive.postgresql.org', block)
        self.assertIn('ensure-pitr-pg-binaries.sh', block)
        extra_match = re.search(r"EXTRA_ROWS='\n(.*?)\n'", block, re.S)
        self.assertIsNotNone(extra_match)
        extra_rows = [line.split('|') for line in extra_match.group(1).splitlines() if line.strip()]
        self.assertEqual([row[0] for row in extra_rows], ['libreadline8t64'])

        # Resolve the shared PGDG rows from ensure-pitr-pg-binaries.sh and verify all three.
        pitr_block = PITR_SCRIPT.read_text().split('# >>> PINS\n', 1)[1].split('# <<< PINS\n', 1)[0]
        pitr_rows = {
            line.split('|', 1)[0]: line.split('|')
            for line in pitr_block.splitlines()
            if line.count('|') == 4
        }
        resolved = [pitr_rows['libpq5'], pitr_rows['postgresql-client-16'], *extra_rows]
        self.assertEqual([row[0] for row in resolved], ['libpq5', 'postgresql-client-16', 'libreadline8t64'])
        for pkg, ver, url, size, digest in resolved:
            self.assertTrue(ver, pkg)
            self.assertTrue(
                url.startswith(('https://apt-archive.postgresql.org/', 'https://snapshot.ubuntu.com/')),
                f'{pkg}: unexpected mirror {url}',
            )
            self.assertGreater(int(size), 0, pkg)
            self.assertRegex(digest, r'^[0-9a-f]{64}$', pkg)

    def test_compat_uses_client_stager_and_workflow_does_not_install_noble_only_libs(self) -> None:
        compat_text = COMPAT.read_text()
        self.assertIn('scripts/userspace/ensure-pg16-client.sh', compat_text)
        self.assertNotIn('ensure-pitr-pg-binaries.sh', compat_text)
        # Ubuntu 26.04 (ubuntu-latest) does not ship libicu74 or libxml2 (libxml2.so.2).
        # Installing them via apt fails with exit 100 before compat.sh runs.
        job = WORKFLOW.read_text().split('  userspace-compat:\n', 1)[1].split('\n  pr-static:\n', 1)[0]
        self.assertNotIn('libicu74', job)
        self.assertNotRegex(job, r'apt-get\s+install.*\blibxml2\b')


@unittest.skipUnless(shutil.which('dpkg-deb'), 'dpkg-deb is required for offline .deb staging tests')
class UserspacePg16ClientStaging(unittest.TestCase):
    def make_fixture(self, tmp: Path, *, major: str = '16', pkg_override: str | None = None,
                     ver_override: str | None = None, sha_override: str | None = None,
                     size_override: int | None = None, drop_file: str | None = None,
                     drop_shared_pin: bool = False) -> tuple[Path, Path]:
        artifacts = tmp / 'artifacts'
        artifacts.mkdir()
        build_dir = tmp / 'build'
        build_dir.mkdir()
        lib_deb = artifacts / 'libpq5_18.6-test_amd64.deb'
        lib_size, lib_sha = build_deb(build_dir, lib_deb, 'libpq5', '18.6-test', 'amd64', {
            'usr/lib/x86_64-linux-gnu/libpq.so.5': ('sentinel-libpq\n', 0o644),
        })
        client_files = {}
        for tool in ('pg_dump', 'pg_restore', 'psql'):
            client_files[f'usr/lib/postgresql/16/bin/{tool}'] = (
                '#!/bin/sh\n'
                'if [ "${1:-}" = "--print-ld" ]; then printf "%s\\n" "${LD_LIBRARY_PATH:-}"; exit 0; fi\n'
                f'printf "{tool} (PostgreSQL) {major}.15 (test)\\n"\n',
                0o755,
            )
        cli_deb = artifacts / 'postgresql-client-16_16.15-test_amd64.deb'
        cli_size, cli_sha = build_deb(
            build_dir, cli_deb,
            pkg_override or 'postgresql-client-16',
            ver_override or '16.15-test',
            'amd64',
            client_files,
        )
        rl_deb = artifacts / 'libreadline8t64_8.2-test_amd64.deb'
        rl_size, rl_sha = build_deb(build_dir, rl_deb, 'libreadline8t64', '8.2-test', 'amd64', {
            'usr/lib/x86_64-linux-gnu/libreadline.so.8': ('sentinel-readline\n', 0o644),
        })
        shared_pins = tmp / 'ensure-pitr-pg-binaries.sh'
        shared_lines = [
            f'libpq5|18.6-test|https://example.invalid/{lib_deb.name}|{lib_size}|{lib_sha}',
        ]
        if not drop_shared_pin:
            shared_lines.append(
                f'postgresql-client-16|16.15-test|https://example.invalid/{cli_deb.name}|'
                f'{cli_size if size_override is None else size_override}|{sha_override or cli_sha}'
            )
        shared_pins.write_text('# >>> PINS\nROWS=\'\n' + '\n'.join(shared_lines) + '\n\'\n# <<< PINS\n')
        extra_rows = [
            f'libreadline8t64|8.2-test|https://example.invalid/{rl_deb.name}|{rl_size}|{rl_sha}',
        ]
        if drop_file:
            (artifacts / drop_file).unlink()
        script = patched_script(
            tmp,
            pg_pins_file=shared_pins,
            pg_packages=['libpq5', 'postgresql-client-16'],
            extra_rows=extra_rows,
        )
        return script, artifacts

    def run_stager(self, script: Path, dest: str, artifacts: Path | None, *, ldd_output: str = '',
                   extra_shims: dict[str, str] | None = None,
                   cache_dir: str | None = None) -> subprocess.CompletedProcess:
        shim = script.parent / 'shim'
        shim.mkdir(exist_ok=True)
        (shim / 'ldd').write_text(f'#!/bin/sh\nprintf "%s\\n" {ldd_output!r}\n')
        (shim / 'ldd').chmod(0o755)
        for name, body in (extra_shims or {}).items():
            (shim / name).write_text(body)
            (shim / name).chmod(0o755)
        env = dict(os.environ, PATH=f'{shim}:{os.environ["PATH"]}')
        env.pop('LD_LIBRARY_PATH', None)
        argv = ['bash', str(script), '--dest', dest]
        if artifacts is not None:
            argv += ['--artifact-dir', str(artifacts)]
        if cache_dir is not None:
            argv += ['--cache-dir', cache_dir]
        return subprocess.run(argv, capture_output=True, text=True, timeout=30, env=env)

    def test_stages_verified_wrappers_with_scoped_library_path_and_reuses_valid_root(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp)
            dest = tmp / 'dest with space'
            first = self.run_stager(script, str(dest), artifacts, ldd_output='\tlibpq.so.5 => /staged/libpq.so.5')
            self.assertEqual(first.returncode, 0, first.stderr)
            bindir = Path(first.stdout.strip())
            self.assertEqual(bindir, dest / 'root/bin')
            for tool in ('pg_dump', 'pg_restore', 'psql'):
                out = subprocess.run([str(bindir / tool), '--version'], check=True, capture_output=True, text=True)
                self.assertRegex(out.stdout.strip(), rf'^{tool} \(PostgreSQL\) 16\.15')
                ld = subprocess.run([str(bindir / tool), '--print-ld'], check=True, capture_output=True, text=True,
                                    env={k: v for k, v in os.environ.items() if k != 'LD_LIBRARY_PATH'})
                self.assertEqual(ld.stdout.strip(), str(dest / 'root/usr/lib/x86_64-linux-gnu'))
            # Re-running against the already-verified root succeeds without re-staging.
            second = self.run_stager(script, str(dest), artifacts, ldd_output='\tlibpq.so.5 => /staged/libpq.so.5')
            self.assertEqual(second.returncode, 0, second.stderr)
            self.assertEqual(second.stdout.strip(), str(bindir))

    def test_refuses_http_404_as_download_error_not_size_mismatch(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, _ = self.make_fixture(tmp)
            dest = tmp / 'dest'
            # Simulate curl --fail encountering HTTP 404 (exit 22); fail if --fail was not passed.
            curl_stub = (
                '#!/bin/sh\n'
                'saw_fail=0\n'
                'for a in "$@"; do [ "$a" = "--fail" ] && saw_fail=1; done\n'
                'if [ "$saw_fail" -ne 1 ]; then printf "404 Not Found" > /dev/null; exit 0; fi\n'
                'echo "curl: (22) The requested URL returned error: 404" >&2\n'
                'exit 22\n'
            )
            res = self.run_stager(script, str(dest), None, extra_shims={'curl': curl_stub})
            self.assertEqual(res.returncode, 2)
            self.assertIn('HTTP or network error', res.stderr)
            self.assertNotIn('bytes, pinned', res.stderr)
            self.assertFalse((dest / 'root').exists())

    def test_refuses_unsupported_arch_with_path_guidance(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp)
            dest = tmp / 'dest'
            uname_stub = '#!/bin/sh\nif [ "$1" = "-m" ]; then echo aarch64; else echo Linux; fi\n'
            res = self.run_stager(script, str(dest), artifacts, extra_shims={'uname': uname_stub})
            self.assertEqual(res.returncode, 2)
            self.assertIn('Linux/aarch64', res.stderr)
            self.assertIn('pg_dump, pg_restore and psql on PATH', res.stderr)

    def test_refuses_missing_pin_in_shared_table(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp, drop_shared_pin=True)
            dest = tmp / 'dest'
            res = self.run_stager(script, str(dest), artifacts)
            self.assertEqual(res.returncode, 2)
            self.assertIn('expected exactly 1 pin for postgresql-client-16', res.stderr)
            self.assertFalse((dest / 'root').exists())

    def test_refuses_unresolved_shared_library_and_publishes_nothing(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp)
            dest = tmp / 'dest'
            res = self.run_stager(script, str(dest), artifacts,
                                  ldd_output='\tlibreadline.so.8 => not found')
            self.assertEqual(res.returncode, 2)
            self.assertIn('not found', res.stderr)
            self.assertFalse((dest / 'root').exists())

    def test_refuses_wrong_major_version_and_publishes_nothing(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp, major='18')
            dest = tmp / 'dest'
            res = self.run_stager(script, str(dest), artifacts)
            self.assertEqual(res.returncode, 2)
            self.assertIn('reported "pg_dump (PostgreSQL) 18.15', res.stderr)
            self.assertFalse((dest / 'root').exists())

    def test_refuses_bad_digest_size_control_or_missing_artifact(self) -> None:
        cases = (
            ('digest', {'sha_override': '0' * 64}, 'sha256'),
            ('size', {'size_override': 1}, 'bytes, pinned'),
            ('package', {'pkg_override': 'wrong-pkg'}, 'declares wrong-pkg/'),
            ('version', {'ver_override': '99.0'}, 'pinned postgresql-client-16/16.15-test'),
            ('missing', {'drop_file': 'postgresql-client-16_16.15-test_amd64.deb'}, 'is absent from --artifact-dir'),
        )
        for name, kwargs, expected_err in cases:
            with self.subTest(case=name), tempfile.TemporaryDirectory() as td:
                tmp = Path(td).resolve()
                script, artifacts = self.make_fixture(tmp, **kwargs)
                dest = tmp / 'dest'
                res = self.run_stager(script, str(dest), artifacts)
                self.assertEqual(res.returncode, 2, res.stderr)
                self.assertIn(expected_err, res.stderr)
                self.assertFalse((dest / 'root').exists())

    def test_cache_dir_is_filled_then_serves_offline_and_replaces_a_corrupt_entry(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp)
            cache = tmp / 'cache'
            ldd = '\tlibpq.so.5 => /staged/libpq.so.5'
            cold = self.run_stager(script, str(tmp / 'cold'), None, ldd_output=ldd, cache_dir=str(cache),
                                   extra_shims={'curl': serving_curl(artifacts)})
            self.assertEqual(cold.returncode, 0, cold.stderr)
            self.assertEqual(cold.stderr, '')
            entries = {entry.name: entry for entry in cache.glob('*/*.deb')}
            self.assertEqual(sorted(entries), sorted(deb.name for deb in artifacts.glob('*.deb')))
            for entry in entries.values():
                self.assertEqual(hashlib.sha256(entry.read_bytes()).hexdigest(), entry.parent.name)
            # A warm cache never reaches the network: curl is a canary that fails.
            warm = self.run_stager(script, str(tmp / 'warm'), None, ldd_output=ldd, cache_dir=str(cache),
                                   extra_shims={'curl': CANARY_CURL})
            self.assertEqual(warm.returncode, 0, warm.stderr)
            self.assertEqual(warm.stdout.strip(), str(tmp / 'warm/root/bin'))
            self.assertNotIn('network canary', warm.stderr)
            # A corrupt entry is named, downloaded again and replaced; the client checks still run on it.
            client = entries['postgresql-client-16_16.15-test_amd64.deb']
            client.write_bytes(b'corrupt')
            fixed = self.run_stager(script, str(tmp / 'fixed'), None, ldd_output=ldd, cache_dir=str(cache),
                                    extra_shims={'curl': serving_curl(artifacts)})
            self.assertEqual(fixed.returncode, 0, fixed.stderr)
            self.assertIn('does not match its pin', fixed.stderr)
            self.assertEqual(hashlib.sha256(client.read_bytes()).hexdigest(), client.parent.name)

    def test_refuses_bad_cache_dir_and_cache_dir_with_artifact_dir(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp)
            real = tmp / 'real'
            real.mkdir()
            link = tmp / 'link'
            link.symlink_to(real)
            for value, expected in (('relative/cache', 'absolute'), (f'{real}/', 'slash'), (str(link), 'symbolic link')):
                with self.subTest(cache_dir=value):
                    res = self.run_stager(script, str(tmp / 'dest'), None, cache_dir=value,
                                          extra_shims={'curl': CANARY_CURL})
                    self.assertEqual(res.returncode, 2)
                    self.assertIn('--cache-dir', res.stderr)
                    self.assertIn(expected, res.stderr)
                    self.assertFalse((tmp / 'dest').exists())
            both = self.run_stager(script, str(tmp / 'dest'), artifacts, cache_dir=str(tmp / 'cache'))
            self.assertEqual(both.returncode, 2)
            self.assertIn('--artifact-dir', both.stderr)
            self.assertFalse((tmp / 'dest').exists())

    def test_refuses_relative_or_symlink_dest(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td).resolve()
            script, artifacts = self.make_fixture(tmp)
            rel = self.run_stager(script, 'relative/dest', artifacts)
            self.assertEqual(rel.returncode, 2)
            real = tmp / 'real'
            real.mkdir()
            link = tmp / 'link'
            link.symlink_to(real)
            sym = self.run_stager(script, str(link), artifacts)
            self.assertEqual(sym.returncode, 2)
            self.assertIn('symbolic link', sym.stderr)


if __name__ == '__main__':
    unittest.main()
