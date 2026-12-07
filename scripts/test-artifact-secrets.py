#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Publication-boundary tests with synthetic canaries and the real scanner."""
import base64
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
import tomllib
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[1]
CHECK = ROOT / 'scripts/check-artifact-secrets.py'
CANARY = 'ghp_' + hashlib.sha256(b'Olivares synthetic artifact canary').hexdigest()[:36]
AWS_CANARY = 'AKIA' + base64.b32encode(hashlib.sha256(b'Olivares synthetic AWS canary').digest())[:16].decode('ascii')
ANTHROPIC_CANARY = (
    'sk-ant-api03-'
    + (
        base64.urlsafe_b64encode(hashlib.sha512(b'Olivares synthetic Anthropic canary A').digest()).decode('ascii').rstrip('=')
        + base64.urlsafe_b64encode(hashlib.sha256(b'Olivares synthetic Anthropic canary B').digest()).decode('ascii').rstrip('=')
    )[:93]
    + 'AA'
)
GENERIC_CANARY = hashlib.sha256(b'Olivares synthetic generic API secret').hexdigest()[:36]
SOURCEGRAPH_CANARY = 'sgp_' + hashlib.sha256(b'Olivares synthetic Sourcegraph token').hexdigest()[:40]


def synthetic_rsa_pem():
    body = base64.b64encode(
        hashlib.sha512(b'Olivares synthetic RSA block 1').digest()
        + hashlib.sha512(b'Olivares synthetic RSA block 2').digest()
        + hashlib.sha512(b'Olivares synthetic RSA block 3').digest()
    ).decode('ascii')
    lines = [body[index:index + 64] for index in range(0, len(body), 64)]
    return '-----BEGIN RSA PRIVATE KEY-----\n' + '\n'.join(lines) + '\n-----END RSA PRIVATE KEY-----\n'


def pe_stub(payload):
    dos = bytearray(64)
    dos[:2] = b'MZ'
    dos[0x3c:0x40] = (64).to_bytes(4, 'little')
    return bytes(dos) + b'PE\x00\x00' + b'\x00' * 20 + payload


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
        for secret in (CANARY, AWS_CANARY, ANTHROPIC_CANARY, GENERIC_CANARY, SOURCEGRAPH_CANARY):
            self.assertNotIn(secret, result.stdout + result.stderr)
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

    def test_structured_credentials_and_private_keys_block_in_elf_macho_and_pe_binaries(self):
        rsa_key = synthetic_rsa_pem()
        headers = (
            ('elf', b'\x7fELF' + b'\x00' * 60),
            ('macho64-le', b'\xcf\xfa\xed\xfe' + b'\x00' * 60),
            ('macho64-be', b'\xfe\xed\xfa\xcf' + b'\x00' * 60),
            ('macho-fat', b'\xca\xfe\xba\xbe' + b'\x00' * 60),
            ('pe', pe_stub(b'')),
        )
        canaries = (
            ('github-pat', 'token=' + CANARY),
            ('aws-access-token', 'id=' + AWS_CANARY),
            ('anthropic-api-key', 'val=' + ANTHROPIC_CANARY),
            ('private-key', rsa_key),
        )
        for fmt, magic in headers:
            for label, payload in canaries:
                with self.subTest(binary_format=fmt, canary=label):
                    binary = magic + b'\x00' + payload.encode() + b'\x00\xff'
                    direct = self.scratch / f'olivares-{fmt}-{label}'
                    direct.write_bytes(binary)
                    result = self.check(direct)
                    self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                    self.assertIn('artifact-secrets: BLOCKED', result.stderr)
                    archive = self.scratch / f'olivares-{fmt}-{label}.tar.gz'
                    archive.write_bytes(gzip.compress(tar_bytes({'usr/bin/olivares': binary})))
                    self.assertEqual(self.check(archive).returncode, 1)

    def test_compiled_binary_rodata_concatenation_and_vcs_stamps_pass_without_pins(self):
        rodata = b''.join((
            b'dnsmessage.SVCParam{Key: ',
            b'2910383045673370361328125',
            b'inconsistent poll.fdMutex\x00',
            b'allow_private_urls=forward_env_count=\x00',
            b'api_key = "' + GENERIC_CANARY.encode() + b'"\x00',
            b'dep\tgithub.com/sourcegraph/conc\tv0.3.0\x00',
            b'build\tvcs.revision=5827c82b73430123456789abcdef0123456789ab\x00',
        ))
        for name, binary in (
            ('olivares', b'\x7fELF' + b'\x00' * 60 + rodata),
            ('olivares-darwin', b'\xcf\xfa\xed\xfe' + b'\x00' * 60 + rodata),
            ('OlivaresAI-Setup-1.0.0-x64.exe', pe_stub(rodata)),
        ):
            with self.subTest(member=name):
                path = self.scratch / name
                path.write_bytes(binary)
                result = self.check(path)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn('artifact-secrets: PASS', result.stdout)
                tarball = self.scratch / (name + '.tar.gz')
                tarball.write_bytes(gzip.compress(tar_bytes({name: binary})))
                self.assertEqual(self.check(tarball).returncode, 0)

    def test_text_and_data_keep_generic_api_key_and_notice_controls(self):
        # Plain text, JSON, systemd units, NUL-bearing data blobs, and ASCII text starting with MZ
        # must stay classified as TEXT_OR_DATA so generic-api-key and sourcegraph-access-token block.
        env_file = self.scratch / 'config.env'
        env_file.write_text('api_key = "' + GENERIC_CANARY + '"\n')
        self.assertEqual(self.check(env_file).returncode, 1)

        mz_text = self.scratch / 'mz-prefixed.conf'
        mz_text.write_text('MZ_HEADER=1\napi_key = "' + GENERIC_CANARY + '"\n')
        self.assertEqual(self.check(mz_text).returncode, 1)

        nul_data = self.scratch / 'state.dat'
        nul_data.write_bytes(b'\x00\x01api_key = "' + GENERIC_CANARY.encode() + b'"\x00')
        self.assertEqual(self.check(nul_data).returncode, 1)

        non_notice = self.scratch / 'manifest.txt'
        non_notice.write_text('github.com/sourcegraph/conc\nff4177021cc41f7db950912b73ea4fdf7d01d8e7\n')
        self.assertEqual(self.check(non_notice).returncode, 1)

        # NOTICE files may carry public 40-hex commit/model hashes alongside Sourcegraph module attributions.
        notice_body = (ROOT / 'NOTICE').read_text() + '\ngithub.com/sourcegraph/conc v0.3.0\n'
        for name in ('NOTICE', 'NOTICE-community', 'NOTICE-enterprise'):
            with self.subTest(notice=name):
                notice = self.scratch / name
                notice.write_text(notice_body)
                self.assertEqual(self.check(notice).returncode, 0)
                packaged = self.scratch / (name + '.tar.gz')
                packaged.write_bytes(gzip.compress(tar_bytes({'usr/share/doc/olivares/' + name: notice_body})))
                self.assertEqual(self.check(packaged).returncode, 0)

        # Real credentials planted in NOTICE or SPDX SBOMs still block across every rule, including sgp_ tokens.
        sbom_body = '{"spdxVersion":"SPDX-2.3","packages":[{"name":"github.com/sourcegraph/conc","checksums":[{"algorithm":"SHA1","checksumValue":"ff4177021cc41f7db950912b73ea4fdf7d01d8e7"}]}]}\n'
        sbom = self.scratch / 'olivares-image-0.spdx.sbom.json'
        sbom.write_text(sbom_body)
        self.assertEqual(self.check(sbom).returncode, 0)
        for target_name, base_body in (('NOTICE', notice_body), ('olivares-image-0.spdx.sbom.json', sbom_body)):
            for planted in ('api_key = "' + GENERIC_CANARY + '"\n',
                            'token = "' + CANARY + '"\n',
                            'sourcegraph = "' + SOURCEGRAPH_CANARY + '"\n',
                            synthetic_rsa_pem()):
                with self.subTest(target=target_name, planted=planted.splitlines()[0][:24]):
                    doc = self.scratch / target_name
                    doc.write_text(base_body + '\n' + planted)
                    self.assertEqual(self.check(doc).returncode, 1)

    def test_exemptions_have_only_upstream_goproxy_demo_key_without_tree_or_toolchain_pins(self):
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        raw = json.loads((ROOT / 'scripts/artifact-secrets-exemptions.json').read_text())
        self.assertEqual(raw['version'], 2)
        self.assertNotIn('scanned_tree', raw)
        rows = gate.pinned_exemptions()
        self.assertEqual(len(rows), 1)
        row = rows[0]
        self.assertNotIn('sources', row)
        self.assertEqual(row['rule'], 'private-key')
        self.assertEqual(row['member_role'], 'engine binary olivares')
        self.assertEqual(row['match_sha256'], '1baeac79a6986396ba786d67029f862b71f0a15956527bcb2ae41a99906d806e')
        self.assertEqual(row['max_occurrences_per_member'], 1)
        self.assertEqual(row['class'], 'third-party public test key')

    def test_container_hook_and_fips_share_the_engine_binary_role(self):
        spec = importlib.util.spec_from_file_location('artifact_gate', CHECK)
        gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gate)
        for origin in ('olivares',
                       'olivares.exe',
                       'olivares-fips',
                       'package!usr/bin/olivares',
                       'package!usr/local/bin/olivares-fips',
                       'package!usr/libexec/olivares-container-hook',
                       'package!data.tar.gz!./usr/libexec/olivares-container-hook'):
            with self.subTest(origin=origin):
                self.assertEqual(gate.member_role(origin), 'engine binary olivares')
        self.assertEqual(gate.member_role('package!usr/libexec/other-hook'),
                         'artifact member usr/libexec/other-hook')

    def pinned_fixture(self):
        checkout = self.scratch / 'checkout'
        scripts = checkout / 'scripts'
        scripts.mkdir(parents=True)
        for name in ('check-artifact-secrets.py', 'artifact-secrets.toml',
                     'artifact-secrets-binary.toml', 'package_repository_lib.py'):
            shutil.copyfile(ROOT / 'scripts' / name, scripts / name)
        row = {'rule': 'github-pat', 'member_role': 'engine binary olivares',
               'max_occurrences_per_member': 1,
               'match_sha256': hashlib.sha256(CANARY.encode()).hexdigest(),
               'class': 'test fixture', 'reason': 'Synthetic regression test fixture.'}
        pins = scripts / 'artifact-secrets-exemptions.json'
        pins.write_text(json.dumps({'version': 2, 'findings': [row]}))
        second = 'ghp_' + hashlib.sha256(b'Another synthetic artifact canary').hexdigest()[:36]

        def attempt(values, member='olivares', archive_name='fixture.tar.gz'):
            artifact = self.scratch / archive_name
            artifact.write_bytes(gzip.compress(tar_bytes({member: b'\x7fELF' + b'\x00' * 64 +
                                  b'\n'.join(value.encode() for value in values) + b'\n\x00\xff'})))
            result = subprocess.run([sys.executable, str(scripts / CHECK.name), str(artifact)],
                                    capture_output=True, text=True)
            for value in (CANARY, second):
                self.assertNotIn(value, result.stdout + result.stderr)
            return result.returncode

        return attempt, second

    def test_pinned_fixture_exempts_only_one_exact_finding(self):
        attempt, second = self.pinned_fixture()
        self.assertEqual(attempt([CANARY]), 0, 'the exact pinned fixture must pass')
        self.assertEqual(attempt([CANARY], member='olivares-fips'), 0, 'FIPS engine binary shares engine role')
        self.assertEqual(attempt([CANARY, second]), 1, 'a new finding must block')
        self.assertEqual(attempt([CANARY, CANARY]), 1, 'an extra identical finding must block')
        self.assertEqual(attempt([second]), 1, 'a changed secret hash must block')
        self.assertEqual(attempt([CANARY], 'renamed'), 1, 'a different member must block')
        encoded = base64.b64encode(('token=' + CANARY).encode()).decode('ascii')
        self.assertEqual(attempt([encoded]), 1, 'a decoded finding must not use a raw secret pin')

    def test_renamed_release_archive_keeps_pinned_member(self):
        attempt, _ = self.pinned_fixture()
        self.assertEqual(attempt([CANARY], archive_name='olivares_1.0.0_linux_amd64.tar.gz'), 0)
        self.assertEqual(attempt([CANARY], archive_name='olivares_1.0.1_linux_amd64.tar.gz'), 0)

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
        # working directory, not in dist/.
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
        binary_payload = self.scratch / 'olivares-bin'
        binary_payload.write_bytes(b'\x7fELF' + b'\x00' * 60 + b'aws=' + AWS_CANARY.encode() + b'\x00\xff')
        for label, src, dst in (('text', payload, '/usr/share/canary.txt'),
                                ('binary', binary_payload, '/usr/bin/olivares')):
            config = self.scratch / f'package-{label}.json'
            config.write_text(json.dumps({'name': 'artifact-canary', 'arch': 'amd64', 'version': '1.0.0',
                                         'maintainer': 'Olivares <test@example.invalid>',
                                         'description': 'Synthetic canary',
                                         'contents': [{'src': str(src), 'dst': dst}]}))
            for fmt, suffix in [('deb', '.deb'), ('rpm', '.rpm'), ('apk', '.apk'),
                                ('archlinux', '.pkg.tar.zst')]:
                with self.subTest(payload=label, format=fmt):
                    package = self.scratch / (f'canary-{label}' + suffix)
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
        # no pin can name. The push scan inspects what the release Dockerfile COPYs from the build
        # context, plus image metadata.
        clean_elf = b'\x7fELF' + b'\x00' * 60 + b'api_key = "' + GENERIC_CANARY.encode() + b'"\x00'
        owned = {'usr/local/bin/olivares': clean_elf, 'usr/share/doc/olivares/NOTICE': (ROOT / 'NOTICE').read_text()}
        third_party = {'usr/lib/node_modules/npm/README.md': 'token=' + CANARY}
        saved = self.scratch / 'saved.tar'
        saved.write_bytes(tar_bytes({'base/layer.tar': tar_bytes(third_party),
                                     'ours/layer.tar': tar_bytes(owned), 'config.json': '{}'}))
        result, pushed = self.push(saved)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(pushed)
        # A real structured secret inside the image's ELF binary still blocks image push.
        leaked_elf = b'\x7fELF' + b'\x00' * 60 + b'token=' + CANARY.encode() + b'\x00'
        saved.write_bytes(tar_bytes({'ours/layer.tar': tar_bytes({'usr/local/bin/olivares': leaked_elf}),
                                     'config.json': '{}'}))
        self.assertEqual(self.check('--image-dockerfile', ROOT / 'packaging' / 'container' / 'Dockerfile.release', saved).returncode, 1)
        result, pushed = self.push(saved)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(pushed, 'secret in image ELF binary reached Docker push')
        saved.write_bytes(tar_bytes({'ours/layer.tar': tar_bytes(owned),
                                     'config.json': '{"config":{"Env":["TOKEN=' + CANARY + '"]}}'}))
        self.assertEqual(self.check('--image-dockerfile', ROOT / 'packaging' / 'container' / 'Dockerfile.release', saved).returncode, 1)
        result, pushed = self.push(saved)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(pushed, 'secret in image metadata reached Docker push')
        saved.write_bytes(tar_bytes({'base/layer.tar': tar_bytes({'usr/bin/env': 'clean'}), 'config.json': '{}'}))
        self.assertEqual(self.check('--image-dockerfile', ROOT / 'packaging' / 'container' / 'Dockerfile.release', saved).returncode, 2)
        result, pushed = self.push(saved)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(pushed, 'an image without the copied paths is not a scanned image')

    def test_installer_public_openpgp_fingerprint_allowlist_is_exact_and_pinned(self):
        desc = json.loads((ROOT / 'packaging/repositories/production-key-descriptor.json').read_text(encoding='utf-8'))
        fp = desc['openpgp_fingerprint']
        self.assertRegex(fp, r'^[0-9A-F]{40}$')

        cfg = tomllib.loads((ROOT / 'scripts/artifact-secrets.toml').read_text(encoding='utf-8'))
        want_desc = 'Production package-repository public OpenPGP signing-key fingerprint (non-secret; pinned by production-key-descriptor.json)'
        matches = [a for a in cfg.get('allowlists', []) if a.get('description') == want_desc]
        self.assertEqual(len(matches), 1)
        self.assertEqual(matches[0].get('targetRules'), ['generic-api-key'])
        self.assertEqual(matches[0].get('regexTarget'), 'secret')
        self.assertNotIn('paths', matches[0])
        self.assertEqual(matches[0].get('regexes'), [f'^{fp}$'])

        installer_src = (ROOT / 'scripts/install.sh').read_text(encoding='utf-8')
        self.assertIn(fp, installer_src)
        clean_installer = self.scratch / 'olivares-install-1.0.0.sh'
        clean_installer.write_text(installer_src, encoding='utf-8')
        self.assertEqual(self.check(clean_installer).returncode, 0)

        flipped = fp[:-1] + ('0' if fp[-1] != '0' else '1')
        mutated_hex = self.scratch / 'olivares-install-flipped.sh'
        mutated_hex.write_text(installer_src.replace(fp, flipped, 1), encoding='utf-8')
        self.assertEqual(self.check(mutated_hex).returncode, 1)

        mutated_cred = self.scratch / 'olivares-install-cred.sh'
        mutated_cred.write_text(installer_src.replace(fp, GENERIC_CANARY, 1), encoding='utf-8')
        self.assertEqual(self.check(mutated_cred).returncode, 1)

        mutated_other_rule = self.scratch / 'olivares-install-pat.sh'
        mutated_other_rule.write_text(installer_src + '\n# token=' + CANARY + '\n', encoding='utf-8')
        self.assertEqual(self.check(mutated_other_rule).returncode, 1)


if __name__ == '__main__':
    unittest.main(verbosity=2)
