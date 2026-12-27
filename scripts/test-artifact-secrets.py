#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Publication-boundary tests with synthetic canaries and the real scanner."""
import base64
import collections
import hashlib
import gzip
import io
import importlib.util
import itertools
import json
import os
from pathlib import Path
import re
import shutil
import string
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
RULES_SCRIPT = ROOT / 'scripts/artifact-secrets-binary-rules.py'
RULES_HELPER = ROOT / 'scripts/testdata/artifact-secrets-rules.go'
# The literals on either side of a planted token in a compiled program.
PACKED = ('rodataA', 'rodataB')
# What a compiled program carries that the rules the binary configuration leaves anchored (ANCHORED) match without
# their anchors, in the shapes measured on the release binaries: a Go type name, a go.sum hash of the build
# information, base64 data.
CARRIED = ('*tls.newSession2TicketStateFromBytes', 'h1:hSWxLTAI56Qd9xYz7Kp2Lm4Nb8Vc3Rf1Tg=',
           'AAAAEAAAAGxvY2FsaG9zdDo4MDgwL2FwaS92MQ')
GO_TARGETS = (('linux', 'amd64'), ('linux', 'arm64'), ('darwin', 'arm64'), ('windows', 'amd64'))
CHECKER_FILES = ('check-artifact-secrets.py', 'scan-secrets.py', 'package_repository_lib.py', 'artifact-secrets.toml',
                 'artifact-secrets-exemptions.json')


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


def fat64_macho(payload, *, count=1, offset=4096, length=None, order='big'):
    """A fat64 (universal) Mach-O: its header and slice table, then one thin 64-bit Mach-O slice carrying `payload`
    at `offset`. `count`, `offset` and `length` may lie, to build a malformed header."""
    magic = b'\xca\xfe\xba\xbf' if order == 'big' else b'\xbf\xba\xfe\xca'
    thin = b'\xcf\xfa\xed\xfe' + b'\x00' * 28 + payload
    entry = ((0x0100000c).to_bytes(4, order) + (0).to_bytes(4, order) + offset.to_bytes(8, order)
             + (len(thin) if length is None else length).to_bytes(8, order) + (14).to_bytes(4, order) + bytes(4))
    header = magic + count.to_bytes(4, order) + entry
    return header + b'\x00' * (offset - len(header)) + thin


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
            ('sourcegraph-access-token-prefixed', 'sgp=' + SOURCEGRAPH_CANARY),
            ('private-key', rsa_key),
        )
        builders = [(fmt, lambda payload, magic=magic: magic + payload) for fmt, magic in headers]
        builders += [('macho-fat64-be', fat64_macho), ('macho-fat64-le', lambda p: fat64_macho(p, order='little'))]
        for fmt, build in builders:
            for label, payload in canaries:
                with self.subTest(binary_format=fmt, canary=label):
                    binary = build(b'\x00' + payload.encode() + b'\x00\xff')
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
            ('olivares-darwin-universal', fat64_macho(rodata)),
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

        # Crafted MZ + NUL without a valid PE\0\0 header stays TEXT_OR_DATA so generic-api-key still blocks.
        mz_nul = self.scratch / 'mz-nul.dat'
        mz_nul.write_bytes(b'MZ\x00api_key = "' + GENERIC_CANARY.encode() + b'"\n')
        self.assertEqual(self.check(mz_nul).returncode, 1)

        # A fat64 magic whose slice table does not hold is no compiled program: it keeps the text rules, so a planted
        # generic key still blocks. The well-formed control proves the same bytes pass inside a real fat64 file.
        planted = b'\x00api_key = "' + GENERIC_CANARY.encode() + b'"\x00'
        well_formed = fat64_macho(planted)
        malformed = {
            'magic-only': well_formed[:4],
            'no-table': well_formed[:8],
            'cut-slice': fat64_macho(planted + bytes(16))[:-8],
            'zero-slices': fat64_macho(planted, count=0),
            'too-many-slices': fat64_macho(planted, count=65),
            'missing-slices': fat64_macho(planted, count=40),
            'slice-inside-table': fat64_macho(planted, offset=16),
            'empty-slice': fat64_macho(planted, length=0),
            'slice-past-end': fat64_macho(planted, length=1 << 40),
        }
        for name, data in malformed.items():
            with self.subTest(fat64=name):
                bad = self.scratch / f'fat64-{name}'
                bad.write_bytes(data + (b'' if planted in data else planted))
                self.assertEqual(self.check(bad).returncode, 1)
        good = self.scratch / 'fat64-well-formed'
        good.write_bytes(well_formed)
        self.assertEqual(self.check(good).returncode, 0)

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
        for name in ('check-artifact-secrets.py', 'scan-secrets.py', 'artifact-secrets.toml',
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

    def documents_fixture(self):
        """A checkout with its own list, which names one upstream file that holds a finding, and a package builder."""
        checkout = self.scratch / 'checkout'
        (checkout / 'scripts').mkdir(parents=True)
        (checkout / 'packaging/documents').mkdir(parents=True)
        for name in (*CHECKER_FILES, 'artifact-secrets-binary.toml'):
            shutil.copyfile(ROOT / 'scripts' / name, checkout / 'scripts' / name)
        upstream = ('key = "' + CANARY + '"\n').encode()
        self.rows = [{'package': 'olivares-documents', 'arch': arch, 'origin': 'PyPI x.whl, sha256 ' + 'a' * 64,
                      'files': {'lib/x.py': hashlib.sha256(upstream).hexdigest()}} for arch in ('amd64', 'arm64')]

        def judge(files, asset='olivares-documents_1.0.6_linux_amd64.deb', rows=None):
            (checkout / 'packaging/documents/public-files.json').write_text(json.dumps(self.rows if rows is None else rows))
            path = self.scratch / asset
            data = b'!<arch>\n'
            for name, body in (('debian-binary', b'2.0\n'), ('data.tar.gz', gzip.compress(tar_bytes(files)))):
                data += f'{name:<16}{0:<12}{0:<6}{0:<6}{100644:<8}{len(body):<10}`\n'.encode() + body + b'\n' * (len(body) % 2)
            path.write_bytes(data)
            result = subprocess.run([sys.executable, str(checkout / 'scripts' / CHECK.name), str(path)],
                                    capture_output=True, text=True)
            self.assertNotIn(CANARY, result.stdout + result.stderr)
            self.assertNotIn(AWS_CANARY, result.stdout + result.stderr)
            return result

        return upstream, judge

    def test_a_listed_upstream_file_passes_only_as_the_same_whole_file(self):
        upstream, judge = self.documents_fixture()
        path = 'usr/lib/olivares/markitdown/lib/x.py'
        self.assertEqual(judge({path: upstream}).returncode, 0)
        self.assertEqual(judge({'usr/share/doc/copy.txt': upstream}).returncode, 0, 'the bytes admit it, not the path')
        # The changed byte is outside the finding: the finding itself is the listed file's.
        changed = judge({path: upstream + b'#', 'listed': upstream})
        self.assertEqual(changed.returncode, 1, changed.stderr)
        self.assertNotIn('unused-public-file', changed.stderr)
        self.assertEqual(judge({path: upstream, 'usr/lib/olivares/markitdown/lib/y.py': b'key = "' + CANARY.encode() + b'"'}).returncode, 1,
                         'a key beside the listed file')
        self.assertEqual(judge({path: upstream, 'key.pem': synthetic_rsa_pem()}).returncode, 1, 'a private key beside it')
        self.assertEqual(judge({path: upstream + synthetic_rsa_pem().encode()}).returncode, 1, 'a private key in it')

    def test_a_listed_upstream_file_is_refused_in_every_other_asset(self):
        upstream, judge = self.documents_fixture()
        for asset in ('olivares_1.0.6_linux_amd64.deb', 'olivares-documents_1.0.6_linux_amd64.deb.zip',
                      'x-olivares-documents_1.0.6_linux_amd64.deb', 'olivares-documents_1.0.6_linux_riscv64.deb'):
            with self.subTest(asset=asset):
                self.assertNotEqual(judge({'lib/x.py': upstream}, asset).returncode, 0)
        # One architecture's row says nothing about the other's package.
        only_arm = [dict(self.rows[0], files={'lib/clean.py': hashlib.sha256(b'clean').hexdigest()}), self.rows[1]]
        self.assertEqual(judge({'lib/x.py': upstream, 'lib/clean.py': b'clean'}, rows=only_arm).returncode, 1)

    def test_a_list_row_nothing_uses_is_refused(self):
        upstream, judge = self.documents_fixture()
        absent = dict(self.rows[0], files={**self.rows[0]['files'], 'lib/gone.py': 'b' * 64})
        result = judge({'lib/x.py': upstream}, rows=[absent, self.rows[1]])
        self.assertEqual(result.returncode, 1)
        self.assertIn('unused-public-file', result.stderr)

    def test_a_malformed_list_blocks(self):
        upstream, judge = self.documents_fixture()
        good = self.rows[0]
        for rows in ([], {}, [self.rows[1]], [dict(good, arch='all')], [dict(good, package='olivares')],
                     [dict(good, files={})], [dict(good, files={'lib/x.py': '*'})], [dict(good, origin='somewhere')],
                     [{key: value for key, value in good.items() if key != 'origin'}], [dict(good, path='lib/')]):
            with self.subTest(rows=str(rows)[:120]):
                self.assertEqual(judge({'lib/x.py': upstream}, rows=rows).returncode, 2)

    def test_renamed_release_archive_keeps_pinned_member(self):
        attempt, _ = self.pinned_fixture()
        self.assertEqual(attempt([CANARY], archive_name='olivares_1.0.0_linux_amd64.tar.gz'), 0)
        self.assertEqual(attempt([CANARY], archive_name='olivares_1.0.1_linux_amd64.tar.gz'), 0)

    def test_source_and_inline_exemptions_do_not_apply(self):
        path = self.scratch / 'fixture.txt'
        path.write_text('token=' + CANARY + ' # gitleaks' ':allow\n')
        (self.scratch / '.gitleaksignore').write_text('*\n')
        env = dict(os.environ, GITLEAKS_CONFIG_TOML='[allowlist]\npaths=[".*"]')
        self.assertEqual(self.check(path, env=env).returncode, 1)

    def test_default_file_exemptions_do_not_hide_printable_secrets(self):
        for name in ('go.sum', 'payload.exe', 'package-lock.json'):
            with self.subTest(name=name):
                path = self.scratch / name
                path.write_text('token=' + CANARY)
                self.assertEqual(self.check(path).returncode, 1)

    def test_a_secret_that_gitleaks_alone_passes_over_blocks(self):
        # Across the end of the piece it reads (125,000 bytes without a blank line), and with "false" or "null" in it.
        for name, text in (('cut', ('a line of text\n' * 9000)[:124_979] + '\n' + CANARY),
                           ('false', 'token=' + CANARY[:20] + 'false' + CANARY[25:]), ('null', 'token=' + CANARY[:-4] + 'null')):
            for prefix in (b'', b'\x7fELF\0\xff\0'):
                with self.subTest(name, program=bool(prefix)):
                    path = self.scratch / f'{name}{len(prefix)}'
                    path.write_bytes(prefix + text.encode() + b'\n')
                    self.assertEqual(self.check(path).returncode, 1)

    def test_a_program_that_only_names_key_headers_passes_and_a_key_between_them_blocks(self):
        # Two messages of the console name a header, with translated text between them: the scanner's private-key rule
        # reads from one to the next. A key, or a base64 block without its header, anywhere there still blocks.
        header, footer = (b'-' * 5 + word + b' PRIVATE KEY' + b'-' * 5 for word in (b'BEGIN', b'END'))
        words = 'The key cannot be read. Paste the whole file — also the line that begins with '.encode()
        text = b'"fix": "' + words * 40 + b'",\n'
        named = b'"keyUnreadableFix": "' + words + header + b'.",\n'
        key = subprocess.run(['openssl', 'genpkey', '-algorithm', 'ED25519'], capture_output=True, check=True).stdout
        rsa = subprocess.run(['openssl', 'genrsa', '2048'], capture_output=True, check=True).stdout
        body = b''.join(rsa.split(b'\n')[1:-2])
        noise = base64.b64encode(hashlib.sha512(b'Olivares synthetic key block').digest())
        head = b'\x7fELF\0\xff\0'

        def blocks(name, content):
            path = self.scratch / name
            path.write_bytes(head + content + b'\0\xff')
            result = self.check(path)
            self.assertNotIn(key.split(b'\n')[1].decode(), result.stdout + result.stderr)
            return result.returncode

        for name, content in (('two', named + text + named), ('three', named + text + named + text * 3 + named),
                              ('closed', named + text + b'"end": "' + footer + b'"\n'),
                              ('far', named + text + named + text * 40 + noise + b'\n')):
            with self.subTest('headers only', case=name):
                self.assertEqual(blocks('pass-' + name, content), 0)
        planted = {
            'ED25519 key': key, 'RSA key': rsa, 'RSA key with escaped line ends': rsa.replace(b'\n', b'\\n'),
            'RSA key with CRLF': rsa.replace(b'\n', b'\r\n'), 'RSA body on one line': body + b'\n',
            'RSA body in lines': b'\n'.join(rsa.split(b'\n')[1:-2]) + b'\n', 'base64 block': noise + b'\n',
            'base64 block in a line': b'"note": "' + noise + b'",\n',
            'base64 block in short lines': b'\n'.join(noise[i:i + 16] for i in range(0, 88, 16)) + b'\n',
        }
        for name, secret in planted.items():
            for place, content in (('first', named + secret + text + named), ('middle', named + text + secret + text + named),
                                   ('last', named + text + secret + named),
                                   ('after the second', named + text + named + secret + text + named)):
                with self.subTest(name, place=place):
                    self.assertEqual(blocks(f'{name} {place}'.replace(' ', '-'), content), 1)
        for name in ('ED25519 key', 'RSA key'):
            # The match ends in the key's own BEGIN line, and no other header follows.
            with self.subTest(name, place='after the last header'):
                self.assertEqual(blocks(f'{name} end'.replace(' ', '-'), named + text + planted[name] + text), 1)

    def test_an_escape_between_two_key_headers_does_not_block_and_a_key_behind_escapes_does(self):
        # The scanner undoes %XX, \\uXXXX and U+XXXX and looks again: the same two messages are then a second finding, whose
        # hash is not of bytes of the program. That refused the arm64 programs of Community 1.0.5 and no other of them.
        header, footer = (b'-' * 5 + word + b' PRIVATE KEY' + b'-' * 5 for word in (b'BEGIN', b'END'))
        words = b'"fix": "The key cannot be read. Paste the whole file, also the line that begins it.",\n' * 9
        named = b'"unreadable": "The file begins with ' + header + b'.",\n'
        key = subprocess.run(['openssl', 'genpkey', '-algorithm', 'ED25519'], capture_output=True, check=True).stdout
        rsa = subprocess.run(['openssl', 'genrsa', '2048'], capture_output=True, check=True).stdout

        def program(name, content):
            path = self.scratch / name.replace(' ', '-')
            path.write_bytes(b'\x7fELF\0\xff\0' + content + b'\0\xff')
            return self.check(path).returncode

        def escaped(pem, how):
            # Every fifth character of the body, so that no run of base64 is long enough to be seen as it stands.
            begin, *body, end = pem.strip().split(b'\n')
            return b'\\n'.join((begin, *(b''.join(how % c if i % 5 == 4 else bytes([c]) for i, c in enumerate(line))
                                        for line in body), end)) + b'\n'

        escapes = {'percent': b'"path": "a%20b"\n', 'unicode': b'"html": "\\u003cb\\u003e"\n', 'code point': b'"note": "U+0041 here"\n',
                   'percent twice': b'"path": "a%2541b"\n', 'percent, then unicode': b'"path": "a%5Cu0041b"\n',
                   'half a pair': b'"icon": "\\ud83d\\ude00"\n', 'touching': b'"mixed": "\\u0041%42"\n',
                   'not text': b'"name": "%C3%A9"\n"path": "a%20b"\n'}
        for name, text in escapes.items():
            with self.subTest('headers only', escape=name):
                self.assertEqual(program('names ' + name, named + words + text + words + named + words), 0)
        everything = b''.join(escapes.values())
        for how in (b'%%%02x', b'\\u%04x', b'%%25%02x'):
            for kind, pem in (('Ed25519', key), ('RSA', rsa)):
                secret = escaped(pem, how)
                for place, content in (('between', named + words + everything + secret + words + named),
                                       ('after', named + words + everything + named + words + secret + words),
                                       ('alone', words + secret + words)):
                    with self.subTest(kind, how=how, place=place):
                        self.assertEqual(program(f'{kind} {place} {how.hex()}', content), 1)
        # A key whose own BEGIN line ends the scanner's match, once its escapes are undone.
        hidden = escaped(key, b'\\u%04x').replace(header, header.replace(b'P', b'\\u0050'))
        self.assertEqual(program('hidden header', named + words + hidden + words), 1)
        # Hexadecimal and base64 are undone by the scanner too, and never judged here.
        for name, text in (('hexadecimal', key.hex().encode()), ('base64', base64.b64encode(key))):
            with self.subTest(name):
                self.assertEqual(program('encoded ' + name, named + words + b'"blob": "' + text + b'"\n' + words + named), 1)

    def test_a_private_key_finding_whose_bytes_are_not_found_stays(self):
        path = ROOT / 'scripts/check-artifact-secrets.py'
        spec = importlib.util.spec_from_file_location('artifact_check', path)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        header = b'-' * 5 + b'BEGIN PRIVATE KEY' + b'-' * 5
        region = header + b' names a header, and a%20b is an escape ' + header
        program = self.scratch / 'printable.txt'
        program.write_bytes(b'\n' + region + b'.",\n')
        finding = {'RuleID': 'private-key', 'StartLine': 2, 'EndLine': 2,
                   'SecretSHA256': hashlib.sha256(region.replace(b'%20', b' ')).hexdigest(), 'Tags': ['decoded:percent', 'decode-depth:1']}
        self.assertTrue(module.names_headers_only(program, finding))
        for name, change in (('another hash', {'SecretSHA256': '0' * 64}), ('no tag', {'Tags': []}), ('base64', {'Tags': ['decoded:base64']}),
                             ('percent and hex', {'Tags': ['decoded:percent', 'decoded:hex']}), ('another line', {'StartLine': 3, 'EndLine': 3}),
                             ('another rule', {'RuleID': 'github-pat'})):
            with self.subTest(name):
                self.assertFalse(module.names_headers_only(program, finding | change))

    def test_a_key_that_the_scanner_does_not_report_blocks(self):
        header, footer = (b'-' * 5 + word + b' PRIVATE KEY' + b'-' * 5 for word in (b'BEGIN', b'END'))
        words = b'"fix": "The key cannot be read. Paste the whole file, also the line that begins it.",\n' * 9
        named = b'"unreadable": "The file begins with ' + header + b'.",\n'
        alphabet = string.ascii_letters.encode() + b'\0'
        key = subprocess.run(['openssl', 'genpkey', '-algorithm', 'ED25519'], capture_output=True, check=True).stdout
        rsa = subprocess.run(['openssl', 'genrsa', '2048'], capture_output=True, check=True).stdout
        example = (b'# The file begins with ' + header + b'\nserver:\n  listen: 0.0.0.0:8443\n  name: an example of a server, to be filled in\n'
                   b'  key: |\n' + header + b'\n')
        region = named + words + header + b'\n'
        # A body of 64 characters where no run between its escaped characters reaches 40.
        body = b'MC4CAQAwBQYDK2VwBCIEI' + b'Ab/3dE+fGh1' * 3 + b'Jk4+Lm/N5='
        self.assertEqual(len(body), 64)
        cases = {
            # The match of the scanner is there twice, and only the second is followed by a key.
            'the second copy': region + b'plain words.\n' * 6000 + region + key.split(b'\n', 1)[1] + words,
            'an example and its copy': example + b'(your key here)\n' + b'plain words.\n' * 6000 + example
            + key.split(b'\n', 1)[1],
            # The match holds a stop word of the scanner, which drops it with the BEGIN line of the key at its end.
            'Ed25519 after an alphabet': named + words + alphabet + words + key + words,
            'RSA after an alphabet': named + words + alphabet + words + rsa + words,
        }
        for name, slash, plus in (('JSON', b'\\/', b'+'), ('HTML', b'&#47;', b'&#43;'), ('HTML in hexadecimal', b'&#x2F;', b'&#x2B;'),
                                  ('JavaScript', b'\\x2f', b'\\u002B'), ('a URL', b'%2F', b'%2b'), ('a URL twice', b'%252F', b'%252B')):
            escaped = body.replace(b'/', slash).replace(b'+', plus)
            if name == 'JSON':
                escaped = (b'MC4CAQAwBQYDK2VwBCIEI' + b'Ab/3dE/fGh1' * 3 + b'Jk4/Lm/N5=').replace(b'/', slash)
            cases['escaped for ' + name] = b'"key": "' + header + b'\\n' + escaped + b'\\n' + footer + b'\\n"\n'
            cases['escaped, after a header name, for ' + name] = named + words + cases['escaped for ' + name] + words
        for name, content in cases.items():
            for kind, prefix, suffix in (('program', b'\x7fELF\0\xff\0', b'\0\xff'), ('text', b'', b'')):
                with self.subTest(name, kind=kind):
                    path = self.scratch / f'{kind} {name}'.replace(' ', '-')
                    path.write_bytes(prefix + content + suffix)
                    self.assertEqual(self.check(path).returncode, 1)
        public = b'-' * 5 + b'BEGIN PUBLIC KEY' + b'-' * 5
        spki = subprocess.run(['openssl', 'pkey', '-pubout'], input=key, capture_output=True, check=True).stdout
        for name, content in (('an alphabet between two names', named + words + alphabet + words),
                              ('a named public header', named + words + b'"public": "' + public + b'"\n' + words),
                              ('a public key', named + words + spki + words), ('names twice', (named + words + named + words) * 2)):
            with self.subTest(name):
                path = self.scratch / name.replace(' ', '-')
                path.write_bytes(b'\x7fELF\0\xff\0' + content + b'\0\xff')
                self.assertEqual(self.check(path).returncode, 0)
        # Base64 of a PEM header between two names: read, and refused as a run that looks like a key.
        certificate = base64.b64encode(b'-' * 5 + b'BEGIN CERTIFICATE' + b'-' * 5 + b'\n' + b'example text of a manual ' * 4)
        path = self.scratch / 'encoded'
        path.write_bytes(b'\x7fELF\0\xff\0' + named + words + certificate + b'\n' + named + b'\0\xff')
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


def load_rules_script():
    spec = importlib.util.spec_from_file_location('artifact_secrets_binary_rules', RULES_SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def go_env(**extra):
    # A module of its own, built with the Go on PATH and nothing of this tree's workspace or flags.
    env = dict(os.environ, GOWORK='off', GOTOOLCHAIN='local', GOFLAGS='', CGO_ENABLED='0', GO111MODULE='on')
    env.update(extra)
    return env


def go_module(directory, source):
    directory.mkdir(parents=True)
    version = subprocess.run(['go', 'env', 'GOVERSION'], capture_output=True, text=True, check=True,
                             env=go_env()).stdout.strip()
    language = re.match(r'go([0-9]+\.[0-9]+)', version).group(1)
    (directory / 'go.mod').write_text(f'module example.invalid/{directory.name}\n\ngo {language}\n')
    (directory / 'main.go').write_text(source)


def go_string(value):
    return '"' + ''.join(char if char.isascii() and char.isalnum() else f'\\x{ord(char):02x}' for char in value) + '"'


def packed_program(tokens, carried=()):
    """A program whose string pool holds each token between two other literals. The compiler folds the constant
    concatenation into one literal, so the bytes on either side of the token are word characters on every target,
    the same bytes the linker leaves when it packs separate literals end to end. A token is (value, keyword): gitleaks
    runs a rule that has keywords only on a chunk of text that holds one of them, so a keyword the value lacks stands
    on both sides of it, each behind a NUL byte that ends a run of printable bytes and keeps it off the value's line;
    a chunk ends between two lines, so one of them is in the value's chunk. A keyword shorter than the four bytes of
    a run check-artifact-secrets.py writes is padded with spaces."""
    rows = []
    for value, keyword in tokens:
        side = (keyword or '').ljust(4)
        before, after = (go_string(side + chr(0)) + ' + ', ' + ' + go_string(chr(0) + side)) if keyword else ('', '')
        rows.append(f'\t{before}{go_string(PACKED[0])} + {go_string(value)} + {go_string(PACKED[1])}{after},')
    rows = rows or [f'\t{go_string(PACKED[0])} + {go_string(PACKED[1])},']
    rows += [f'\t{go_string(value)},' for value in carried]
    return ('// Synthetic tokens for scripts/test-artifact-secrets.py; this program is built, never run.\n'
            'package main\n\nimport "os"\n\nvar literals = []string{\n' + '\n'.join(rows) + '\n}\n\n'
            'func main() {\n\tos.Stdout.WriteString(literals[len(os.Args)%len(literals)][:1])\n}\n')


def rule_family(regex):
    """The shape of a default rule's anchors: the families the compiled programs group their tokens by."""
    body = regex.removeprefix('(?i)')
    if regex.startswith('(?i)[\\w.-]{0,50}?'):
        return 'keyword-assignment'
    if body.startswith('\\b') and regex.endswith('\\b'):
        return 'word-bounded'
    if body.startswith('\\b'):
        return 'prefixed-terminated'
    return 'edge-groups'


class PackedLiterals(unittest.TestCase):
    """The binary rules on real compiled Go programs: every rule whose match began or ended on an anchor blocks its
    token packed between two literals, on linux amd64 and arm64, darwin arm64 and windows amd64, and misses it with
    the anchors put back (the configuration as it was before), so each token proves its own rule's change. Gitleaks
    runs a rule that has keywords only on text that holds one, with or without anchors, so a program carries the
    keyword of each rule whose token lacks it (see packed_program)."""

    @classmethod
    def setUpClass(cls):
        for tool in ('go', 'gitleaks'):
            if not shutil.which(tool):
                raise AssertionError(f'{tool} is unavailable: the compiled programs cannot be built and scanned')
        temporary = tempfile.TemporaryDirectory(prefix='artifact-packed-')
        cls.addClassCleanup(temporary.cleanup)
        cls.scratch = Path(temporary.name)
        cls.generator = load_rules_script()
        scanner = cls.generator.scanner_path()
        allowlist, cls.defaults = cls.generator.default_config(scanner)
        cls.version = cls.generator.scanner_version(scanner)
        committed = tomllib.loads((ROOT / 'scripts/artifact-secrets-binary.toml').read_text())
        effective = {rule['id']: rule['regex'] for rule in committed['rules']}
        cls.rules = []
        for own in cls.generator.OWN_RULES:
            cls.rules.append({'id': own['id'], 'upstream': own['regex'], 'effective': effective[own['id']],
                              'secretGroup': 0, 'entropy': float(own.get('entropy', 0.0)), 'allow': [],
                              'keywords': own['keywords'], 'kept': False, 'token': True})
        for rule_id, rule in sorted(cls.defaults.items()):
            if rule['regex'] is None or rule_id in cls.generator.DISABLED:
                continue
            # A token for every rule whose match begins or ends on an anchor, whatever the file applies, so a rule
            # the file leaves anchored fails the compiled programs. A rule bound to a file name (a .php, .tf or
            # .yaml path) never reads the printable runs of a program.
            anchored = cls.generator.unanchored(rule['regex']) != rule['regex']
            kept = rule_id in cls.generator.ANCHORED
            cls.rules.append({'id': rule_id, 'upstream': rule['regex'],
                              'effective': effective.get(rule_id, rule['regex']),
                              'secretGroup': rule['secretGroup'], 'entropy': rule['entropy'], 'allow': rule['allow'],
                              'keywords': rule['keywords'], 'kept': kept,
                              'token': anchored and not kept and not rule['path']})
        helper = cls.scratch / 'helper'
        go_module(helper, RULES_HELPER.read_text())
        result = subprocess.run(['go', 'run', '.'], cwd=helper, capture_output=True, text=True, env=go_env(),
                                input=json.dumps({'prefix': PACKED[0], 'suffix': PACKED[1], 'rules': cls.rules,
                                                  'allowlist': {'regexes': allowlist['regexes'],
                                                                'stopwords': allowlist['stopwords']}}),
                                timeout=900)
        if result.returncode:
            raise AssertionError('the rule reader failed: ' + result.stderr[-2000:])
        cls.reading = json.loads(result.stdout)
        cls.tokens = cls.reading['tokens']
        cls.families = collections.defaultdict(dict)
        cls.keywords = {}
        for rule in cls.rules:
            if rule['id'] in cls.tokens:
                cls.families[rule_family(rule['upstream'])][rule['id']] = cls.tokens[rule['id']]
                value = cls.tokens[rule['id']].lower()
                if not any(keyword.lower() in value for keyword in rule['keywords']):
                    cls.keywords[rule['id']] = rule['keywords'][0]
        cls.binaries = {}
        for family, planted in [*cls.families.items(), ('clean', {})]:
            module = cls.scratch / 'programs' / family
            go_module(module, packed_program([(value, cls.keywords.get(rule_id)) for rule_id, value in planted.items()],
                                             CARRIED if family == 'clean' else ()))
            for goos, goarch in GO_TARGETS:
                name = f'{family}-{goos}-{goarch}' + ('.exe' if goos == 'windows' else '')
                output = cls.scratch / 'binaries' / name
                build = subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', '-o', str(output), '.'],
                                       cwd=module, capture_output=True, text=True, timeout=900,
                                       env=go_env(GOOS=goos, GOARCH=goarch))
                if build.returncode:
                    raise AssertionError(f'{name} did not build: ' + build.stderr[-2000:])
                cls.binaries[name] = planted
        control = cls.scratch / 'control'
        control.mkdir()
        for name in CHECKER_FILES:
            shutil.copyfile(ROOT / 'scripts' / name, control / name)
        (control / 'artifact-secrets-binary.toml').write_text(
            cls.generator.render(cls.defaults, cls.version, anchored=True))
        cls.control_checker = control / CHECK.name
        unkept = cls.scratch / 'unkept'
        unkept.mkdir()
        for name in CHECKER_FILES:
            shutil.copyfile(ROOT / 'scripts' / name, unkept / name)
        (unkept / 'artifact-secrets-binary.toml').write_text(cls.generator.render(cls.defaults, cls.version, keep=()))
        cls.unkept_checker = unkept / CHECK.name

    def scan(self, checker, names):
        paths = [self.scratch / 'binaries' / name for name in names]
        result = subprocess.run([sys.executable, str(checker), *map(str, paths)],
                                capture_output=True, text=True, timeout=1800)
        for value in self.tokens.values():
            self.assertNotIn(value, result.stdout + result.stderr)
        by_hash = {hashlib.sha256(name.encode()).hexdigest(): name for name in names}
        found = collections.defaultdict(set)
        for line in result.stderr.splitlines():
            if line.startswith('{'):
                row = json.loads(line)
                found[by_hash.get(row['FileSHA256'], '?')].add(row['RuleID'])
        return result, found

    def test_the_binary_configuration_is_written_from_the_pinned_scanner(self):
        result = subprocess.run([sys.executable, str(RULES_SCRIPT), '--check'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        action = (ROOT / '.github/actions/olivares-tool-cache/action.yml').read_text()
        pinned = re.search(r'gitleaks_version:\n(?:    .*\n)*?    default: "([0-9.]+)"', action).group(1)
        self.assertEqual(self.version, pinned)
        self.assertIn(f'default rules of gitleaks {pinned} (MIT)',
                      (ROOT / 'scripts/artifact-secrets-binary.toml').read_text())

    def test_no_rule_begins_or_ends_its_match_on_an_anchor(self):
        self.assertEqual(self.reading['problems'], [])
        planted = [rule['id'] for rule in self.rules if rule['token']]
        self.assertEqual(sorted(self.tokens), sorted(planted))
        self.assertGreaterEqual(len(planted), 150)
        self.assertEqual(set(self.families), {'word-bounded', 'prefixed-terminated', 'keyword-assignment',
                                              'edge-groups'})
        self.assertEqual({rule['id'] for rule in self.rules if rule['kept']}, set(self.generator.ANCHORED))

    def test_a_token_between_two_literals_blocks_in_every_compiled_program(self):
        names = [name for name, planted in self.binaries.items() if planted]
        result, found = self.scan(CHECK, names)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr[-2000:])
        for name in names:
            data = (self.scratch / 'binaries' / name).read_bytes()
            for rule_id, value in self.binaries[name].items():
                with self.subTest(binary=name, rule=rule_id):
                    self.assertIn((PACKED[0] + value + PACKED[1]).encode(), data)
                    self.assertIn(rule_id, found[name])

    def test_each_token_passes_with_its_rules_anchors_put_back(self):
        names = [name for name, planted in self.binaries.items() if planted]
        _, found = self.scan(self.control_checker, names)
        for name in names:
            with self.subTest(binary=name):
                self.assertEqual(set(self.binaries[name]) & found[name], set())

    def test_a_compiled_program_without_tokens_passes(self):
        names = [name for name in self.binaries if name.startswith('clean-')]
        result, found = self.scan(CHECK, names)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr[-2000:])
        self.assertEqual(dict(found), {})

    def test_the_anchors_kept_are_what_keeps_a_program_without_tokens_passing(self):
        """The same programs with the anchors of ANCHORED taken too: each of those rules matches what the program
        carries, on every target, and no other rule does."""
        names = [name for name in self.binaries if name.startswith('clean-')]
        result, found = self.scan(self.unkept_checker, names)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr[-2000:])
        for name in names:
            with self.subTest(binary=name):
                self.assertEqual(found[name], set(self.generator.ANCHORED))

    def test_packed_sourcegraph_bytes_block_and_pass_with_the_anchors_back(self):
        path = self.scratch / 'binaries' / 'olivares'
        path.write_bytes(b'\x7fELF' + b'\x00' * 60 + PACKED[0].encode() + SOURCEGRAPH_CANARY.encode()
                         + PACKED[1].encode() + b'\x00')
        for checker, code in ((CHECK, 1), (self.control_checker, 0)):
            with self.subTest(checker=checker.parent.name):
                result, found = self.scan(checker, ['olivares'])
                self.assertNotIn(SOURCEGRAPH_CANARY, result.stdout + result.stderr)
                self.assertEqual(result.returncode, code, result.stdout + result.stderr)
                self.assertEqual('sourcegraph-access-token-prefixed' in found['olivares'], code == 1)

    def test_packed_split_prefixed_tokens_block_and_pass_with_the_anchors_back(self):
        vault_canary = 'hvs.' + (
            base64.urlsafe_b64encode(hashlib.sha512(b'Olivares synthetic Vault A').digest()).decode('ascii').rstrip('=')
            + base64.urlsafe_b64encode(hashlib.sha512(b'Olivares synthetic Vault B').digest()).decode('ascii').rstrip('=')
        )[:92]
        square_canary = 'sq0atp-' + base64.urlsafe_b64encode(
            hashlib.sha256(b'Olivares synthetic Square token').digest()
        ).decode('ascii').rstrip('=')[:26]
        alibaba_canary = 'LTAI5t' + base64.b32encode(
            hashlib.sha256(b'Olivares synthetic Alibaba key').digest()
        ).decode('ascii')[:18]
        for rule_id, canary in (
            ('vault-service-token-prefixed', vault_canary),
            ('square-access-token-prefixed', square_canary),
            ('alibaba-access-key-id-prefixed', alibaba_canary),
        ):
            name = f'olivares-{rule_id}'
            path = self.scratch / 'binaries' / name
            path.write_bytes(b'\x7fELF' + b'\x00' * 60 + PACKED[0].encode() + canary.encode()
                             + PACKED[1].encode() + b'\x00')
            for checker, code in ((CHECK, 1), (self.control_checker, 0)):
                with self.subTest(rule=rule_id, checker=checker.parent.name):
                    result, found = self.scan(checker, [name])
                    self.assertNotIn(canary, result.stdout + result.stderr)
                    self.assertEqual(result.returncode, code, result.stdout + result.stderr)
                    self.assertEqual(rule_id in found[name], code == 1)


class DurableReleaseFiles(unittest.TestCase):
    """Durable release files uploaded outside checksums.txt are secret-scanned before signing, attestation, or upload."""

    def test_release_workflow_scans_all_four_durable_files_before_publish(self):
        wf = (ROOT / '.github/workflows/release.yml').read_text(encoding='utf-8')
        exec_lines = [ln for ln in wf.splitlines() if not ln.lstrip().startswith('#')]
        joined = '\n'.join(exec_lines)
        for target, publish_marker in (
            ('dist/stable-manifest.json', 'gh release upload "${RELEASE_TAG}" dist/stable-manifest.json'),
            ('dist/security-manifest.json', 'gh release upload "${RELEASE_TAG}" dist/security-manifest.json'),
            ('olivares.spdx.sbom.json', 'cosign-verified.sh attest --yes --type spdxjson --predicate olivares.spdx.sbom.json'),
            ('olivares.vex.openvex.json', 'cosign-verified.sh attest --yes --type openvex --predicate olivares.vex.openvex.json'),
        ):
            with self.subTest(durable_file=target):
                scan_cmd = f'python3 -I scripts/check-artifact-secrets.py {target}'
                self.assertIn(scan_cmd, joined)
                self.assertIn(publish_marker, joined)
                self.assertLess(joined.index(scan_cmd), joined.index(publish_marker))

    def test_durable_release_json_files_pass_clean_and_block_on_planted_secret(self):
        if not shutil.which('gitleaks'):
            self.skipTest('gitleaks is unavailable on this host')
        clean_payloads = {
            'stable-manifest.json': json.dumps({
                'schema': 'olivares.ai/ota-manifest/v1', 'channel': 'stable', 'version': '1.0.2',
                'artifacts': {'linux_amd64': {'sha256': '0' * 64}},
            }, indent=2) + '\n',
            'security-manifest.json': json.dumps({
                'schema': 'olivares.ai/ota-manifest/v1', 'channel': 'security', 'version': '1.0.2',
                'advisories': ['CVE-2026-0001'],
            }, indent=2) + '\n',
            'olivares.spdx.sbom.json': json.dumps({
                'spdxVersion': 'SPDX-2.3', 'SPDXID': 'SPDXRef-DOCUMENT', 'name': 'olivares',
                'packages': [{'name': 'olivares', 'versionInfo': '1.0.2'}],
            }, indent=2) + '\n',
            'olivares.vex.openvex.json': json.dumps({
                '@context': 'https://openvex.dev/ns/v0.2.0', 'author': 'Olivares AI', 'statements': [],
            }, indent=2) + '\n',
        }
        with tempfile.TemporaryDirectory(prefix='durable-secrets-') as tmp:
            root = Path(tmp)
            paths = []
            for name, body in clean_payloads.items():
                p = root / name
                p.write_text(body, encoding='utf-8')
                paths.append(p)
            clean = subprocess.run([sys.executable, '-I', str(CHECK), *map(str, paths)], capture_output=True, text=True)
            self.assertEqual(clean.returncode, 0, clean.stdout + clean.stderr)

            for name, body in clean_payloads.items():
                with self.subTest(planted=name):
                    p = root / name
                    p.write_text(body.replace('1.0.2', CANARY).replace('Olivares AI', CANARY), encoding='utf-8')
                    try:
                        bad = subprocess.run([sys.executable, '-I', str(CHECK), str(p)], capture_output=True, text=True)
                        self.assertEqual(bad.returncode, 1, bad.stdout + bad.stderr)
                        self.assertNotIn(CANARY, bad.stdout + bad.stderr)
                    finally:
                        p.write_text(body, encoding='utf-8')


class Unanchored(unittest.TestCase):
    """The transformation alone: only the anchors at the edges of a match go, and nothing a rule consumes."""

    def setUp(self):
        self.unanchored = load_rules_script().unanchored

    def test_edges(self):
        for regex, expected in (
            (r'\b((?:A3T[A-Z0-9]|AKIA)[A-Z2-7]{16})\b', r'((?:A3T[A-Z0-9]|AKIA)[A-Z2-7]{16})'),
            (r'\b(npm_[a-z0-9]{36})(?:[\x60' + "'" + r'"\s;]|\\[nr]|$)', r'(npm_[a-z0-9]{36})'),
            (r'(?i)\bhttps?://([a-f0-9]{8})@x\.com(?:[\/|\#|\?|:]|$)', r'(?i)https?://([a-f0-9]{8})@x\.com'),
            (r'(?:^|[\\\s>=:(,)])([a-z]{3}\dQ~[a-z]{31})(?:$|[\\\s<),])', r'([a-z]{3}\dQ~[a-z]{31})'),
            (r'\b(pat[[:alnum:]]{14}\.[a-f0-9]{64})\b', r'(pat[[:alnum:]]{14}\.[a-f0-9]{64})'),
            (r'\b(sha256~[\w-]{43})(?:[^\w-]|\z)', r'(sha256~[\w-]{43})'),
            (r'\bEZAK(?i)[a-z0-9]{54}\b', r'EZAK(?i)[a-z0-9]{54}'),
            (r'\b(sk-[a-z]{4}\b|sk-[A-Z]{20})(?:\s|$)', r'(sk-[a-z]{4}|sk-[A-Z]{20})'),
            (r'(?i)\bcurl\b -H (x+)(?:\B|\s|\z)', r'(?i)curl\b -H (x+)'),
            (r'(?i)(?:\bkind: \bsecret\b data|\bdata: x \bsecret\b["' + "'" + r']?)',
             r'(?i)(?:kind: \bsecret\b data|data: x \bsecret["' + "'" + r']?)'),
            (r'a(?:b|$)c', r'a(?:b|$)c'),
            (r'[\w.-]{0,50}?(?:key)=([a-z]{8})', r'[\w.-]{0,50}?(?:key)=([a-z]{8})'),
        ):
            with self.subTest(regex=regex):
                self.assertEqual(self.unanchored(regex), expected)

    def test_refusals(self):
        for regex in (r'x(\s|$)', r'x|$', r'\bx\Qy\E'):
            with self.subTest(regex=regex):
                with self.assertRaises(ValueError):
                    self.unanchored(regex)

if __name__ == '__main__':
    unittest.main(verbosity=2)
