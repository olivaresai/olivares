#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Publication-boundary tests with synthetic canaries and the real scanner."""
import hashlib
import gzip
import io
import importlib.util
import itertools
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[1]
CHECK = ROOT / 'scripts/check-artifact-secrets.py'
CANARY = 'ghp_' + hashlib.sha256(b'Olivares synthetic artifact canary').hexdigest()[:36]


def tar_bytes(files):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode='w') as archive:
        for name, value in files.items():
            value = value.encode() if isinstance(value, str) else value
            member = tarfile.TarInfo(name)
            member.size = len(value)
            archive.addfile(member, io.BytesIO(value))
    return stream.getvalue()


class ArtifactSecrets(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='artifact-canary-')
        self.addCleanup(self.temporary.cleanup)
        self.scratch = Path(self.temporary.name)

    def check(self, *args, env=None):
        result = subprocess.run([sys.executable, str(CHECK), *map(str, args)],
                                capture_output=True, text=True, env=env)
        self.assertNotIn(CANARY, result.stdout + result.stderr)
        return result

    def test_clean_archive_passes(self):
        path = self.scratch / 'clean.tar.gz'
        with tarfile.open(path, 'w:gz') as archive:
            archive.addfile(tarfile.TarInfo('LICENSE'), io.BytesIO())
        self.assertEqual(self.check(path).returncode, 0)

    def test_nested_compressed_canary_blocks_without_logging_value(self):
        path = self.scratch / 'release.tar.gz'
        with tarfile.open(path, 'w:gz') as archive:
            data = tar_bytes({'nested/.env': 'token=' + CANARY})
            member = tarfile.TarInfo('inner.tar')
            member.size = len(data)
            archive.addfile(member, io.BytesIO(data))
        self.assertEqual(self.check(path).returncode, 1)

    def test_bundle_canary_blocks(self):
        path = self.scratch / 'console.zip'
        with zipfile.ZipFile(path, 'w', zipfile.ZIP_DEFLATED) as archive:
            archive.writestr('assets/main.js', 'const token="' + CANARY + '";')
        self.assertEqual(self.check(path).returncode, 1)

    def test_binary_canary_blocks(self):
        path = self.scratch / 'olivares'
        path.write_bytes(b'\x7fELF\x00\xff\x00token=' + CANARY.encode() + b'\x00\xff')
        self.assertEqual(self.check(path).returncode, 1)

    def test_current_german_locale_has_exact_provenance(self):
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        finding = {'RuleID': 'generic-api-key', 'FileSHA256': 'a' * 64,
                   'MatchSHA256': 'bb8d6b1587c15b8b30aecb426e47a772f90f034bffc1686bf4104877b9c726cb',
                   'Tags': []}
        rows = [row for row in gate.pinned_exemptions()
                if row['match_sha256'] == finding['MatchSHA256']]
        expected = {'kind': 'repository', 'path': 'web/src/features/nis2/i18n/de.json',
                    'line': 6,
                    'sha256': 'a773237aa9874b3a473064539e27cca3ad8e569904fb40e3998ada81dbffab59'}
        self.assertTrue(rows)
        for row in rows:
            self.assertEqual(row['sources'], [expected])
            self.assertEqual(row['max_occurrences_per_member'], 1)
        # The positive Business replay uses the actual assembled locale; the
        # release canary suite must also run in a Community checkout without it.

    def test_announced_binary_matches_have_exact_provenance(self):
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        matches = [
            '254d512a3baf6a7f8634c94128b16363e2180fc78f313d35c3f86f11fb3912e5',
            '88ab51444d7b2bdd1797891876872e71de5c4d368b3a03a6b52f14b7848890b5',
            '1baeac79a6986396ba786d67029f862b71f0a15956527bcb2ae41a99906d806e',
            '79fc498090d9d2ebf56dc324f5d1ad9b84c4d813b7943dccec8b65cc1c8df2a0',
            'c7541c0f92af95c6194910426ad7544c2d578085b05e30d029148fbce6a55c09',
        ]
        for digest in matches:
            rule = 'private-key' if digest == matches[2] else 'generic-api-key'
            with self.subTest(rule=rule, digest=digest):
                rows = [row for row in gate.pinned_exemptions()
                        if row['rule'] == rule and row['match_sha256'] == digest
                        and row['member_role'] == 'engine binary olivares']
                self.assertEqual(len(rows), 1)
                self.assertEqual(rows[0]['member_role'], 'engine binary olivares')
                self.assertEqual(rows[0]['max_occurrences_per_member'], 1)
                self.assertEqual(rows[0]['class'], 'third-party public test key'
                                 if rule == 'private-key' else 'random-looking non-secret')
                # Eligibility additionally requires these real source files.
                # Native replays verify them; this metadata regression must not
                # require a populated Go cache before release modules download.
                self.assertTrue(rows[0]['sources'])

    def test_container_hook_has_the_engine_binary_role(self):
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        for origin in ('package!usr/libexec/olivares-container-hook',
                       'package!data.tar.gz!./usr/libexec/olivares-container-hook'):
            with self.subTest(origin=origin):
                self.assertEqual(gate.member_role(origin), 'engine binary olivares')
        self.assertEqual(gate.member_role('package!usr/libexec/other-hook'),
                         'artifact member usr/libexec/other-hook')

    def test_no_exemption_pins_a_file_the_export_rewrites(self):
        # The public export drops private modules from go.work, so a dev pin of it can never
        # hold in the released tree: the release-0.1 rehearsal blocked six Go literal findings
        # whose Go source files still matched. Go literals pin their GOROOT sources.
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        pinned = {source['path'] for row in gate.pinned_exemptions() for source in row['sources']
                  if source['kind'] == 'repository'}
        self.assertNotIn('go.work', pinned)

    def pinned_fixture(self):
        checkout = self.scratch / 'checkout'
        scripts = checkout / 'scripts'
        scripts.mkdir(parents=True)
        for name in ('check-artifact-secrets.py', 'artifact-secrets.toml',
                     'package_repository_lib.py'):
            shutil.copyfile(ROOT / 'scripts' / name, scripts / name)
        source = checkout / 'fixture-source.txt'
        source.write_text('Public synthetic test fixture.\n')
        row = {'rule': 'github-pat', 'member_role': 'engine binary olivares',
               'max_occurrences_per_member': 1,
               'match_sha256': hashlib.sha256(CANARY.encode()).hexdigest(),
               'sources': [{'kind': 'repository', 'path': source.name, 'line': 1,
                            'sha256': hashlib.sha256(source.read_bytes()).hexdigest()}],
               'class': 'test fixture', 'reason': 'Synthetic regression test fixture.'}
        pins = scripts / 'artifact-secrets-exemptions.json'
        pins.write_text(json.dumps({'version': 1, 'scanned_tree': 'a' * 40, 'findings': [row]}))
        second = 'ghp_' + hashlib.sha256(b'Another synthetic artifact canary').hexdigest()[:36]

        def attempt(values, member='olivares', archive_name='fixture.tar.gz'):
            artifact = self.scratch / archive_name
            # The detector recognizes ELF only above its minimum header length.
            # Keep one finding in the printable representation of this fixture.
            artifact.write_bytes(gzip.compress(tar_bytes({member: b'\x7fELF' + b'\x00' * 64 +
                                  b'\x00'.join(value.encode() for value in values) + b'\x00\xff'})))
            result = subprocess.run([sys.executable, str(scripts / CHECK.name), str(artifact)],
                                    capture_output=True, text=True)
            for value in (CANARY, second):
                self.assertNotIn(value, result.stdout + result.stderr)
            return result.returncode

        return source, attempt, second

    def test_pinned_fixture_exempts_only_one_exact_finding(self):
        # A path-wide waiver or a missing hash/source/count check would let
        # one of these real-scanner publication attempts through.
        source, attempt, second = self.pinned_fixture()
        self.assertEqual(attempt([CANARY]), 0, 'the exact pinned fixture must pass')
        self.assertEqual(attempt([CANARY, second]), 1, 'a new finding must block')
        self.assertEqual(attempt([CANARY, CANARY]), 1, 'an extra identical finding must block')
        self.assertEqual(attempt([second]), 1, 'a changed match hash must block')
        self.assertEqual(attempt([CANARY], 'renamed'), 1, 'a different member must block')
        source.write_text('\nPublic synthetic test fixture.\n')
        self.assertEqual(attempt([CANARY]), 1, 'a moved source line must block')
        source.unlink()
        self.assertEqual(attempt([CANARY]), 1, 'a missing source must block')

    def test_renamed_release_archive_keeps_pinned_member(self):
        _, attempt, _ = self.pinned_fixture()
        self.assertEqual(attempt([CANARY], archive_name='olivares_26.10.0_linux_amd64.tar.gz'), 0)
        self.assertEqual(attempt([CANARY], archive_name='olivares_26.10.1_linux_amd64.tar.gz'), 0)

    def test_same_hash_at_moved_source_path_blocks(self):
        source, attempt, _ = self.pinned_fixture()
        self.assertEqual(attempt([CANARY]), 0)
        original_sha = hashlib.sha256(source.read_bytes()).hexdigest()
        moved = source.with_name('moved-source.txt')
        source.rename(moved)
        self.assertEqual(hashlib.sha256(moved.read_bytes()).hexdigest(), original_sha)
        self.assertEqual(attempt([CANARY]), 1, 'the same hash at another source path must block')

    def stamped_fixture(self):
        # A real checkout that holds the scanner and no pin: the Go toolchain stamps a program with the commit
        # of the checkout it is built in (vcs.revision), and the build information beside it names modules.
        checkout = self.scratch / 'stamped'
        scripts = checkout / 'scripts'
        scripts.mkdir(parents=True)
        for name in ('check-artifact-secrets.py', 'artifact-secrets.toml', 'package_repository_lib.py'):
            shutil.copyfile(ROOT / 'scripts' / name, scripts / name)
        (scripts / 'artifact-secrets-exemptions.json').write_text(
            json.dumps({'version': 1, 'scanned_tree': 'a' * 40, 'findings': []}))
        # Fixtures never inherit hook state or the caller's git configuration.
        env = {key: value for key, value in os.environ.items() if not key.startswith('GIT_')}
        env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_SYSTEM=os.devnull)

        def git(*args):
            return subprocess.run(['git', '-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid',
                                   *args], cwd=checkout, env=env, check=True, capture_output=True,
                                  text=True).stdout.strip()

        git('init', '-q')
        git('add', '-A')
        git('commit', '-q', '-m', 'fixture')

        def attempt(lines, member='olivares', scanner=scripts, env=None):
            artifact = self.scratch / 'stamped.tar.gz'
            body = b'\x00'.join(line.encode() for line in ('dep', 'github.com/sourcegraph/conc', *lines))
            artifact.write_bytes(gzip.compress(tar_bytes({member: b'\x7fELF' + b'\x00' * 64 + body + b'\x00\xff'})))
            return subprocess.run([sys.executable, str(scanner / CHECK.name), str(artifact)],
                                  capture_output=True, text=True, env=env).returncode

        return checkout, git, attempt

    def test_only_the_checkouts_own_commit_stamp_passes_without_a_pin(self):
        # Release 1.0.0 stopped at signing on this: no pin can hold the commit that contains the pin file.
        # Every other 40 hex, member, form and checkout still blocks.
        checkout, git, attempt = self.stamped_fixture()
        stamp = 'vcs.revision=' + git('rev-parse', 'HEAD')
        foreign = 'vcs.revision=' + hashlib.sha1(b'Olivares synthetic foreign commit').hexdigest()
        self.assertEqual(attempt([stamp]), 0, "the checkout's own commit stamp must pass")
        self.assertEqual(attempt([stamp, stamp]), 0, 'a program carries its build information twice')
        self.assertEqual(attempt([foreign]), 1, 'another 40 hex must block')
        self.assertEqual(attempt([stamp, foreign]), 1, 'a foreign value beside the stamp must block')
        self.assertEqual(attempt([stamp + ';']), 1, 'a match that is more than the commit must block')
        self.assertEqual(attempt([stamp], member='NOTICE'), 1, 'the stamp outside an engine binary must block')
        self.assertEqual(attempt([stamp] * 65), 1, 'more stamps than one program set carries must block')
        for name, parent in (('outside any checkout', self.scratch / 'bare'),
                             ('below the top of the checkout', checkout / 'nested')):
            with self.subTest(scanner=name):
                shutil.copytree(checkout / 'scripts', parent / 'scripts')
                self.assertEqual(attempt([stamp], scanner=parent / 'scripts'), 1)
        git('commit', '-q', '--allow-empty', '-m', 'next')
        self.assertEqual(attempt([stamp]), 1, 'a commit the checkout is no longer at must block')
        self.assertEqual(attempt(['vcs.revision=' + git('rev-parse', 'HEAD')]), 0)

    def test_a_redirected_git_environment_does_not_choose_the_commit(self):
        # A hook exports GIT_DIR from a linked worktree: the scanner must still answer for its own checkout.
        checkout, git, attempt = self.stamped_fixture()
        stamp = 'vcs.revision=' + git('rev-parse', 'HEAD')
        other = self.scratch / 'other'
        other.mkdir()
        env = {key: value for key, value in os.environ.items() if not key.startswith('GIT_')}
        env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_SYSTEM=os.devnull)
        for args in (('init', '-q'), ('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid',
                                      'commit', '-q', '--allow-empty', '-m', 'other')):
            subprocess.run(['git', *args], cwd=other, env=env, check=True, capture_output=True)
        elsewhere = 'vcs.revision=' + subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=other, env=env,
                                                              text=True).strip()
        redirected = dict(os.environ, GIT_DIR=str(other / '.git'))
        self.assertEqual(attempt([elsewhere], env=redirected), 1, "another repository's commit must block")
        self.assertEqual(attempt([stamp], env=redirected), 0, "the scanner's own checkout still answers")

    def test_source_and_inline_exemptions_do_not_apply(self):
        path = self.scratch / 'fixture.txt'
        path.write_text('token=' + CANARY + ' # gitleaks:allow\n')
        (self.scratch / '.gitleaksignore').write_text('*\n')
        env = dict(os.environ, GITLEAKS_CONFIG_TOML='[allowlist]\npaths=[".*"]')
        self.assertEqual(self.check(path, env=env).returncode, 1)

    def test_default_file_exemptions_do_not_hide_printable_secrets(self):
        for name in ('go.sum', 'payload.exe', 'package-lock.json'):
            with self.subTest(name=name):
                path = self.scratch / name
                path.write_text('token=' + CANARY)
                self.assertEqual(self.check(path).returncode, 1)

    def test_finding_locations_do_not_disclose_secret_file_names(self):
        path = self.scratch / (CANARY + '.txt')
        path.write_text('token=' + CANARY)
        self.assertEqual(self.check(path).returncode, 1)

    def test_missing_empty_and_malformed_input_blocks(self):
        self.assertEqual(self.check().returncode, 2)
        self.assertEqual(self.check(self.scratch / 'absent').returncode, 2)
        path = self.scratch / 'broken.tar.gz'
        path.write_bytes(b'\x1f\x8b\x08broken')
        self.assertEqual(self.check(path).returncode, 2)
        path = self.scratch / 'broken.tar'
        path.write_bytes(tar_bytes({'clean.txt': 'clean'}) + b'garbage'.ljust(512, b'\0'))
        self.assertEqual(self.check(path).returncode, 2)
        path.write_bytes(tar_bytes({'clean.txt': 'clean'})[:513])
        self.assertEqual(self.check(path).returncode, 2)

    def test_checksum_mutation_blocks(self):
        path = self.scratch / 'LICENSE'
        path.write_text('clean')
        checksum = self.scratch / 'checksums.txt'
        checksum.write_text(hashlib.sha256(b'clean').hexdigest() + '  LICENSE\n')
        self.assertEqual(self.check('--checksums', checksum).returncode, 0)
        path.write_text('changed')
        self.assertEqual(self.check('--checksums', checksum).returncode, 2)

    def test_release_evidence_rows_resolve_where_goreleaser_globbed_them(self):
        # checksum.extra_files globs release-commit.txt and release-build-context.json in the
        # working directory, not in dist/; run 38195427294 stopped at signing on exactly this.
        dist = self.scratch / 'dist'
        dist.mkdir()
        (dist / 'LICENSE').write_text('clean')
        checksum = dist / 'checksums.txt'
        names = ('release-commit.txt', 'release-build-context.json')

        def run(**evidence):
            for name in names:
                (self.scratch / name).write_text(evidence.get(name, 'clean ' + name))
            checksum.write_text(''.join(f'{hashlib.sha256(value.encode()).hexdigest()}  {name}\n'
                                        for name, value in (('LICENSE', 'clean'), *((n, evidence.get(n, 'clean ' + n))
                                                                                    for n in names))))
            return subprocess.run([sys.executable, str(CHECK), '--checksums', str(checksum)],
                                  capture_output=True, text=True, cwd=self.scratch)

        self.assertEqual(run().returncode, 0)
        for name in names:
            with self.subTest(name=name):
                result = run(**{name: 'token=' + CANARY})
                self.assertEqual(result.returncode, 1)
                self.assertNotIn(CANARY, result.stdout + result.stderr)
                run()
                (self.scratch / name).write_text('changed')
                self.assertEqual(subprocess.run([sys.executable, str(CHECK), '--checksums', str(checksum)],
                                                capture_output=True, cwd=self.scratch).returncode, 2)
                (self.scratch / name).unlink()
                self.assertEqual(subprocess.run([sys.executable, str(CHECK), '--checksums', str(checksum)],
                                                capture_output=True, cwd=self.scratch).returncode, 2)

    def test_missing_scanner_blocks(self):
        path = self.scratch / 'plain.txt'
        path.write_text('clean')
        self.assertEqual(self.check(path, env=dict(os.environ, PATH=str(self.scratch))).returncode, 2)

    def test_native_packages_are_unpacked_and_scanned(self):
        nfpm = shutil.which('nfpm')
        self.assertIsNotNone(nfpm, 'native-package canary requires the pinned nFPM')
        payload = self.scratch / 'canary.txt'
        payload.write_text('token=' + CANARY)
        config = self.scratch / 'package.json'
        config.write_text(json.dumps({'name': 'artifact-canary', 'arch': 'amd64', 'version': '1.0.0',
                                     'maintainer': 'Olivares <test@example.invalid>',
                                     'description': 'Synthetic canary',
                                     'contents': [{'src': str(payload), 'dst': '/usr/share/canary.txt'}]}))
        for fmt, suffix in [('deb', '.deb'), ('rpm', '.rpm'), ('apk', '.apk'),
                            ('archlinux', '.pkg.tar.zst')]:
            with self.subTest(format=fmt):
                package = self.scratch / ('canary' + suffix)
                subprocess.run([nfpm, 'package', '--config', str(config), '--packager', fmt,
                                '--target', str(package)], check=True, capture_output=True)
                if fmt == 'archlinux' and sys.version_info < (3, 14):
                    self.assertEqual(self.check(package).returncode, 2,
                                     'an unavailable zstd reader must block publication')
                else:
                    self.assertEqual(self.check(package).returncode, 1)

    def test_compressed_wrapper_bytes_are_not_read_as_text(self):
        # A gzip header's file name is raw wrapper bytes, not content: the wrapper is scanned through its
        # decompressed member, so a key-shaped run in the compressed bytes alone is no finding.
        path = self.scratch / 'clean-member.gz'
        stream = io.BytesIO()
        with gzip.GzipFile(filename='api_key=' + CANARY, mode='wb', fileobj=stream, mtime=0) as wrapper:
            wrapper.write(b'clean payload\n')
        path.write_bytes(stream.getvalue())
        self.assertIn(CANARY.encode(), path.read_bytes())
        self.assertEqual(self.check(path).returncode, 0)

    def test_a_secret_inside_a_compressed_member_still_blocks(self):
        cases = [('release.tar.gz', lambda data: gzip.compress(data, mtime=0))]
        if sys.version_info >= (3, 14):
            from compression import zstd
            cases.append(('release.tar.zst', zstd.compress))
        for name, compress in cases:
            with self.subTest(wrapper=name):
                path = self.scratch / name
                path.write_bytes(compress(tar_bytes({'etc/app.env': 'token=' + CANARY})))
                self.assertEqual(self.check(path).returncode, 1)

    def test_an_undecompressable_wrapper_keeps_its_printable_pass_and_fails_closed(self):
        path = self.scratch / 'broken.gz'
        path.write_bytes(b'\x1f\x8b\x08\x00 not a gzip stream token=' + CANARY.encode() + b'\n')
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        targets = self.scratch / 'targets'
        targets.mkdir()
        with self.assertRaises(Exception):
            gate.prepare(path, targets, itertools.count(), {}, path.name)
        self.assertIn(CANARY.encode(), (targets / '0' / 'printable.txt').read_bytes())
        self.assertEqual(self.check(path).returncode, 2)

    def push(self, saved, image='example.invalid/canary:1'):
        transport = self.scratch / 'docker'
        marker = self.scratch / 'pushed'
        marker.unlink(missing_ok=True)
        transport.write_text('#!' + sys.executable + '\n' +
                             'import os, pathlib, shutil, sys\n' +
                             'if sys.argv[1:3] == ["image", "inspect"]:\n' +
                             ' print("sha256:" + "a" * 64)\n' +
                             'elif sys.argv[1:3] == ["image", "save"]:\n' +
                             ' shutil.copyfile(os.environ["TEST_SAVED"], sys.argv[4])\n' +
                             'elif sys.argv[1] == "push":\n' +
                             ' pathlib.Path(os.environ["TEST_PUSHED"]).touch()\n')
        transport.chmod(0o755)
        env = dict(os.environ, OLIVARES_REAL_DOCKER=str(transport), TEST_SAVED=str(saved),
                   TEST_PUSHED=str(marker))
        result = subprocess.run([str(ROOT / 'scripts/artifact-scan-bin/docker'), 'push', image],
                                env=env, capture_output=True, text=True)
        self.assertNotIn(CANARY, result.stdout + result.stderr)
        return result, marker.exists()

    def test_saved_image_includes_deleted_layer_and_blocks_push(self):
        # A path the release Dockerfile copies from the build context, deleted by a later layer.
        saved = self.scratch / 'saved.tar'
        saved.write_bytes(tar_bytes({'blobs/sha256/old': gzip.compress(tar_bytes({'var/lib/olivares/auth.json': CANARY})),
                                    'new/layer.tar': tar_bytes({'var/lib/olivares/.wh.auth.json': ''}),
                                    'manifest.json': '[{"Layers":["blobs/sha256/old","new/layer.tar"]}]'}))
        self.assertEqual(self.check(saved).returncode, 1)
        result, pushed = self.push(saved)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(pushed, 'secret-bearing image reached Docker push')
        saved.write_bytes(tar_bytes({'layer.tar': tar_bytes({'usr/share/doc/olivares/LICENSE': 'clean'}),
                                     'config.json': '{}'}))
        result, pushed = self.push(saved)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(pushed, 'clean image did not reach Docker push')
        transport_env = dict(os.environ, OLIVARES_REAL_DOCKER=str(self.scratch / 'docker'))
        result = subprocess.run([str(ROOT / 'scripts/artifact-scan-bin/docker'), 'buildx', 'build', '--push', '.'],
                                env=transport_env, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)

    def test_unsupported_copy_forms_fail_closed(self):
        # A destination the scope cannot read exactly would drop its bytes from the scan.
        saved = self.scratch / 'saved.tar'
        saved.write_bytes(tar_bytes({'ours/layer.tar': tar_bytes({'usr/local/bin/olivares': 'clean'}),
                                     'config.json': '{}'}))
        for line in ('COPY ["extra.txt", "/opt/extra.txt"]', 'copy extra.txt /opt/extra.txt',
                     'ADD ["extra.txt", "/opt/"]', 'COPY extra.txt opt/extra.txt', 'COPY extra.txt $DEST',
                     'COPY extra.txt /opt/../etc/x', 'COPY extra.txt /opt/./x', 'COPY extra.txt /',
                     'COPY <<EOF /opt/x', 'COPY extra.txt \\'):
            with self.subTest(line=line):
                dockerfile = self.scratch / 'Dockerfile'
                dockerfile.write_text('FROM scratch\nCOPY olivares /usr/local/bin/olivares\n' + line + '\n')
                self.assertEqual(self.check('--image-dockerfile', dockerfile, saved).returncode, 2)

    def test_image_push_inspects_the_paths_the_release_dockerfile_copies(self):
        # Upstream base and package layers (Debian, Node/npm) carry public test keys and examples that
        # no pin can name; run 38195427294's image would have blocked on 73 such findings. The push
        # scan inspects what the release Dockerfile COPYs from the build context, plus image metadata.
        owned = {'usr/local/bin/olivares': 'clean binary', 'usr/share/doc/olivares/NOTICE': 'clean'}
        third_party = {'usr/lib/node_modules/npm/README.md': 'token=' + CANARY}
        saved = self.scratch / 'saved.tar'
        saved.write_bytes(tar_bytes({'base/layer.tar': tar_bytes(third_party),
                                     'ours/layer.tar': tar_bytes(owned), 'config.json': '{}'}))
        result, pushed = self.push(saved)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(pushed)
        saved.write_bytes(tar_bytes({'ours/layer.tar': tar_bytes(owned),
                                     'config.json': '{"config":{"Env":["TOKEN=' + CANARY + '"]}}'}))
        self.assertEqual(self.check('--image-dockerfile', ROOT / 'Dockerfile.release', saved).returncode, 1)
        result, pushed = self.push(saved)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(pushed, 'secret in image metadata reached Docker push')
        saved.write_bytes(tar_bytes({'base/layer.tar': tar_bytes({'usr/bin/env': 'clean'}), 'config.json': '{}'}))
        self.assertEqual(self.check('--image-dockerfile', ROOT / 'Dockerfile.release', saved).returncode, 2)
        result, pushed = self.push(saved)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(pushed, 'an image without the copied paths is not a scanned image')

if __name__ == '__main__':
    unittest.main(verbosity=2)
