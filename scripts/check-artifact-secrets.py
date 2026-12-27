#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Scan built files, package payloads and saved image layers; never print matches.

It does not see a token split in pieces (across two literals that do not sit end to end, two runs of printable
bytes, or joined at run time), a secret base64-encoded with line breaks inside it (gitleaks decodes one unbroken
run at a time), or, in a compiled program, the token of a rule that has keywords when no keyword is in the same
chunk of printable text that gitleaks reads (it runs such a rule only on text that holds one)."""
import argparse
import base64
import gzip
import hashlib
import io
import itertools
import json
import lzma
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import tarfile
import zipfile

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from package_repository_lib import (digest_file, read_checksum_rows, read_documents_public_files, regular_file,
                                    _parse_rpm_header)


ARCHIVES = ('.tar', '.tar.gz', '.tgz', '.tar.xz', '.tar.zst', '.zip', '.deb', '.rpm', '.apk',
            '.gz', '.gzip', '.xz', '.zst', '.zstd', '.cpio')
MACHO_MAGICS = (
    b'\xfe\xed\xfa\xce',
    b'\xfe\xed\xfa\xcf',
    b'\xce\xfa\xed\xfe',
    b'\xcf\xfa\xed\xfe',
    b'\xca\xfe\xba\xbe',
    b'\xbe\xba\xfe\xca',
)
# A fat64 (universal) Mach-O: its magic, then the byte order of its header fields.
MACHO_FAT64 = {b'\xca\xfe\xba\xbf': 'big', b'\xbf\xba\xfe\xca': 'little'}
# .goreleaser.yaml checksum.extra_files globs these in the working directory, not in dist/.
RELEASE_EVIDENCE = ('release-commit.txt', 'release-build-context.json')
# The document converter's packages carry other projects' files. One that a rule matches is admitted by the SHA-256 of
# the whole file, in the list written from the pinned upstream archives, and only inside the package it is listed for.
DOCUMENTS_ASSET = re.compile(r'olivares-documents_[^_/!]+_linux_(amd64|arm64)\.(?:deb|rpm)')
DOCUMENTS_LIST = Path(__file__).resolve().parents[1] / 'packaging/documents/public-files.json'
EXEMPTION_CLASSES = (
    'test fixture',
    'documented example',
    'random-looking non-secret',
    'third-party public test key',
)


def pinned_exemptions():
    """Only reviewed exact secret digests scoped to a member role are eligible."""
    path = Path(__file__).with_name('artifact-secrets-exemptions.json')
    regular_file(path, 'pinned exemptions')
    data = json.loads(path.read_text())
    if data.get('version') != 2 or not isinstance(data.get('findings'), list):
        raise ValueError('invalid pinned exemptions')
    allowed_keys = {'rule', 'member_role', 'match_sha256', 'max_occurrences_per_member', 'class', 'reason'}
    for row in data['findings']:
        if (not isinstance(row, dict)
                or set(row.keys()) != allowed_keys
                or not isinstance(row.get('rule'), str) or not row['rule']
                or not isinstance(row.get('member_role'), str) or not row['member_role']
                or not re.fullmatch(r'[0-9a-f]{64}', row.get('match_sha256', ''))
                or type(row.get('max_occurrences_per_member')) is not int
                or row['max_occurrences_per_member'] < 1
                or row.get('class') not in EXEMPTION_CLASSES
                or not isinstance(row.get('reason'), str) or not row['reason']):
            raise ValueError('invalid pinned finding')
    return data['findings']


def member_role(origin):
    # Only the measured executable paths share the engine binary role. The outer
    # archive name and its release version never participate in an exemption lookup.
    member = origin.rsplit('!', 1)[-1].removeprefix('./').lstrip('/')
    if member in ('olivares-container-hook', 'usr/libexec/olivares-container-hook'):
        return 'engine binary olivares'
    for name in ('olivares', 'olivares-fips'):
        if member in (name, name + '.exe', 'usr/bin/' + name, 'usr/local/bin/' + name):
            return 'engine binary olivares'
    return 'artifact member ' + member


def unexempted_findings(findings, locations):
    pins = pinned_exemptions()
    occurrences = {}
    blocked = []
    for finding in findings:
        origin = locations[finding['FileSHA256']]
        key = (origin, finding['RuleID'], finding['SecretSHA256'])
        decoded = any(tag.startswith('decoded') for tag in finding.get('Tags', []))
        role = member_role(origin)
        accepted = next((row for row in pins
                         if row['rule'] == finding['RuleID']
                         and row['member_role'] == role
                         and row['match_sha256'] == finding['MatchSHA256']
                         and row['match_sha256'] == finding['SecretSHA256']
                         and not decoded
                         and occurrences.get(key, 0) < row['max_occurrences_per_member']), None)
        if accepted is None:
            blocked.append(finding)
        else:
            # Repeated delivery observations never widen one member's budget.
            occurrences[key] = occurrences.get(key, 0) + 1
    return blocked


def public_files_of(paths):
    """{asset name: {SHA-256: file}} for the olivares-documents packages among the inputs."""
    names = {path.name: DOCUMENTS_ASSET.fullmatch(path.name) for path in paths}
    return {name: read_documents_public_files(DOCUMENTS_LIST, match.group(1))
            for name, match in names.items() if match}


def is_fat64_macho(header, size):
    """A fat64 Mach-O whose slice table holds: 1 to 64 slices, each non-empty, past the table and inside the file.
    Anything else (truncated, a forged magic, slices out of bounds) is not a compiled program to this gate, so it gets
    the stricter text ruleset."""
    order = MACHO_FAT64.get(header[:4])
    if order is None or len(header) < 8:
        return False
    count = int.from_bytes(header[4:8], order)
    table = 8 + 32 * count
    if not 1 <= count <= 64 or len(header) < table:
        return False
    for at in range(8, table, 32):
        offset = int.from_bytes(header[at + 8:at + 16], order)
        length = int.from_bytes(header[at + 16:at + 24], order)
        if length == 0 or offset < table or offset + length > size:
            return False
    return True


def is_compiled_binary(path):
    """Classify native executables and libraries (ELF, Mach-O, Windows PE) by magic bytes."""
    size = path.stat().st_size
    with path.open('rb') as source:
        header = source.read(4096)
        if header.startswith(b'\x7fELF') or header[:4] in MACHO_MAGICS or is_fat64_macho(header, size):
            return True
        if header.startswith(b'MZ'):
            if len(header) >= 0x40:
                pe_offset = int.from_bytes(header[0x3c:0x40], 'little')
                if 64 <= pe_offset <= size - 4:
                    source.seek(pe_offset)
                    if source.read(4) == b'PE\x00\x00':
                        return True
    return False


def staged_text_name(origin):
    member = origin.rsplit('!', 1)[-1].removeprefix('./').lstrip('/')
    name = Path(member).name
    if re.fullmatch(r'NOTICE(?:-[A-Za-z0-9._-]+)?', name):
        return 'NOTICE'
    if name.endswith('.spdx.sbom.json'):
        return 'artifact.spdx.sbom.json'
    return None


def has_nul_bytes(path):
    with path.open('rb') as source:
        while block := source.read(1024 * 1024):
            if b'\x00' in block:
                return True
    return False


def ar_members(data):
    if not data.startswith(b'!<arch>\n'):
        raise ValueError('invalid ar archive')
    offset = 8
    while offset < len(data):
        header = data[offset:offset + 60]
        if len(header) != 60 or header[-2:] != b'`\n':
            raise ValueError('truncated ar header')
        name = header[:16].decode('ascii').strip().removesuffix('/')
        size = int(header[48:58])
        start = offset + 60
        if size < 0 or start + size + size % 2 > len(data) or name in ('', '/', '//'):
            raise ValueError('unsupported or truncated ar member')
        yield name, data[start:start + size]
        offset = start + size + size % 2


def cpio_members(data):
    offset = 0
    while True:
        header = data[offset:offset + 110]
        if len(header) != 110 or header[:6] not in (b'070701', b'070702'):
            raise ValueError('invalid newc payload')
        fields = [int(header[6 + n * 8:14 + n * 8], 16) for n in range(13)]
        size, namesize = fields[6], fields[11]
        start = offset + 110
        name = data[start:start + namesize]
        if not name.endswith(b'\0'):
            raise ValueError('truncated newc name')
        start = (start + namesize + 3) & ~3
        if start + size > len(data):
            raise ValueError('truncated newc content')
        if name == b'TRAILER!!!\0':
            if any(data[start + size:]):
                raise ValueError('unexpected bytes after newc trailer')
            return
        if fields[1] & 0o170000 in (0o100000, 0o120000):
            yield name[:-1].decode('utf-8'), data[start:start + size]
        offset = (start + size + 3) & ~3


def validate_tar(data):
    # tarfile with ignore_zeros also ignores invalid headers. Check every record
    # first, allowing the concatenated tar streams used by APK, without hiding
    # a truncated member or a corrupt header behind an apparent end-of-archive.
    if len(data) % tarfile.BLOCKSIZE:
        raise ValueError('truncated tar record')
    offset = 0
    while offset < len(data):
        header = data[offset:offset + tarfile.BLOCKSIZE]
        offset += tarfile.BLOCKSIZE
        if not any(header):
            continue
        member = tarfile.TarInfo.frombuf(header, 'utf-8', 'surrogateescape')
        if member.size < 0 or member.type == tarfile.GNUTYPE_SPARSE:
            raise ValueError('unsupported tar member')
        offset += (member.size + tarfile.BLOCKSIZE - 1) // tarfile.BLOCKSIZE * tarfile.BLOCKSIZE
        if offset > len(data):
            raise ValueError('truncated tar member')


def archive_members(data, name):
    if name.endswith('.deb'):
        yield from ar_members(data)
        return
    if name.endswith('.rpm'):
        if data[:4] != b'\xed\xab\xee\xdb':
            raise ValueError('invalid RPM lead')
        _, end = _parse_rpm_header(data, 96)
        tags, end = _parse_rpm_header(data, (end + 7) & ~7)
        if tags.get(1124) != 'cpio':
            raise ValueError('unsupported RPM payload format')
        yield 'rpm-header.bin', data[:end]
        yield 'payload.cpio.' + tags[1125], data[end:]
        return
    if name.endswith('.zip'):
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            if archive.comment:
                yield 'zip-comment.txt', archive.comment
            for member in archive.infolist():
                if not member.is_dir():
                    yield member.filename, archive.read(member)
        return
    if name.endswith(('.gz', '.tgz', '.apk', '.gzip')):
        data = gzip.decompress(data)
        if name.endswith(('.tar.gz', '.tgz', '.apk')):
            name = 'content.tar'
        else:
            name = name.rsplit('.', 1)[0]
    elif name.endswith('.xz'):
        data = lzma.decompress(data)
        name = name[:-3]
    elif name.endswith(('.zst', '.zstd')):
        # Python 3.14 supplies zstd in the standard library. Older runtimes fail
        # closed instead of treating a compressed native package as inspected.
        from compression import zstd
        data = zstd.decompress(data)
        name = name.rsplit('.', 1)[0]
    if name.endswith('.cpio'):
        yield from cpio_members(data)
    elif name.endswith('.tar'):
        # APK consists of concatenated gzip/tar streams. Inspect every stream.
        validate_tar(data)
        with tarfile.open(fileobj=io.BytesIO(data), mode='r:', ignore_zeros=True) as archive:
            for member in archive:
                if member.isfile():
                    yield member.name, archive.extractfile(member).read()
                elif member.issym() or member.islnk():
                    yield member.name + '.link', member.linkname.encode()
    else:
        yield name, data


def copied_paths(dockerfile):
    """The image paths a Dockerfile COPYs from its build context: the only image bytes this release adds. Only the
    plain form with a literal absolute destination is read; any other COPY/ADD form blocks rather than drop bytes."""
    paths = []
    for line in Path(dockerfile).read_text().splitlines():
        words = line.split()
        if not words or words[0].upper() not in ('COPY', 'ADD'):
            continue
        if words == ['COPY', '--from=base', '/', '/']:
            continue  # the runtime's own base stage, whole: upstream bytes, not this release's
        destination = words[-1]
        parts = destination.strip('/').split('/')
        if (words[0] not in ('COPY', 'ADD') or len(words) < 3 or any(c in line for c in '[]$<\\"\'')
                or not destination.startswith('/') or destination.strip('/') == ''
                or any(part in ('', '.', '..') for part in parts)):
            raise ValueError('unsupported COPY form')
        if not any(word.startswith('--from') for word in words):
            paths.append('/'.join(parts))
    if not paths:
        raise ValueError('no copied paths')
    return paths


def image_members(data, paths):
    """A saved image's metadata files and, in every layer (deleted ones too), only the copied paths. Upstream base
    and package layers carry public test keys and examples that no pin can name."""
    found = False
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:') as image:
        for entry in image:
            if not entry.isfile():
                continue
            blob = image.extractfile(entry).read()
            layer = gzip.decompress(blob) if blob[:2] == b'\x1f\x8b' else blob
            if layer[257:262] != b'ustar':
                yield entry.name, blob   # manifest, config, index
                continue
            validate_tar(layer)
            with tarfile.open(fileobj=io.BytesIO(layer), mode='r:') as files:
                for member in files:
                    name = member.name.removeprefix('./').lstrip('/')
                    if not any(name == path or name.startswith(path + '/') for path in paths):
                        continue
                    if member.isfile():
                        found = True
                        yield entry.name + '!' + name, files.extractfile(member).read()
                    elif member.issym() or member.islnk():
                        yield entry.name + '!' + name + '.link', member.linkname.encode()
    if not found:
        raise ValueError('no copied path in the image')


def write_printable(staged, destination):
    # Gitleaks skips binary files and files whose leading bytes match executable or media
    # magic headers (such as MZ or %PDF-). Leading newline forces text/plain classification.
    with staged.open('rb') as source, (destination / 'printable.txt').open('wb') as output:
        output.write(b'\n')
        tail = b''
        while block := source.read(1024 * 1024):
            block = tail + block
            tail = b''
            for match in re.finditer(rb'[\x20-\x7e]+', block):
                if match.end() == len(block):
                    tail = match.group()
                elif len(match.group()) >= 4:
                    output.write(match.group() + b'\n')
        if len(tail) >= 4:
            output.write(tail + b'\n')


def prepare(path, targets, counter, origins, origin, depth=0, binary_targets=None, digests=None):
    regular_file(path, 'artifact member')
    archive_name = path.name if path.name.endswith(ARCHIVES) else ''
    if not archive_name:
        # Docker/OCI saves can name layer blobs by digest without a suffix.
        # Detect their compression and tar header rather than silently scanning
        # only the compressed bytes. The decompressed result is inspected again.
        with path.open('rb') as source:
            prefix = source.read(tarfile.BLOCKSIZE)
        for magic, suffix in ((b'\x1f\x8b', '.gz'), (b'\xfd7zXZ\x00', '.xz'),
                              (b'\x28\xb5\x2f\xfd', '.zst'), (b'PK\x03\x04', '.zip'),
                              (b'PK\x05\x06', '.zip'), (b'070701', '.cpio'), (b'070702', '.cpio')):
            if prefix.startswith(magic):
                archive_name = path.name + suffix
                break
        if not archive_name and prefix[257:262] == b'ustar':
            archive_name = path.name + '.tar'
    index = str(next(counter))
    origins[index] = origin
    if digests is not None:
        digests[index] = digest_file(path)
    if archive_name:
        if depth >= 10:
            raise ValueError('archive nesting exceeds the inspection limit')
        with tempfile.TemporaryDirectory(prefix='artifact-unpack-') as temporary:
            try:
                for number, (name, data) in enumerate(archive_members(path.read_bytes(), archive_name)):
                    # Flatten members; archive paths and links never address host files.
                    member = Path(temporary) / str(number) / Path(name).name
                    member.parent.mkdir()
                    member.write_bytes(data)
                    prepare(member, targets, counter, origins, origin + '!' + name,
                            depth + 1, binary_targets, digests)
            except Exception:
                destination = targets / index
                destination.mkdir(exist_ok=True)
                write_printable(path, destination)
                raise
        return
    if is_compiled_binary(path):
        destination = (targets if binary_targets is None else binary_targets) / index
        destination.mkdir()
        write_printable(path, destination)
        return
    destination = targets / index
    destination.mkdir()
    # Stage general text files under a neutral name with a leading newline so gitleaks's
    # built-in filename allowlist and MIME magic detector never skip text or config bytes.
    nul = has_nul_bytes(path)
    named = staged_text_name(origin)
    if named and not nul:
        with path.open('rb') as source, (destination / named).open('wb') as output:
            output.write(b'\n')
            shutil.copyfileobj(source, output)
        return
    staged = destination / 'member.txt'
    with path.open('rb') as source, staged.open('wb') as output:
        output.write(b'\n')
        shutil.copyfileobj(source, output)
    if nul:
        write_printable(path, destination)


# >>> private-key judge. The same lines stand in scripts/release/check-release-assets-leak.py and in
# appliance/images/ci/check-server-public-leak.py (each must run alone); test_leak_gate_private_keys.py compares them.
# A compiled program may name a PEM header in a message or hand it to a parser (OpenSSH, GnuTLS and every Go program
# that links an SDK do): the header is not a key. A key is a header and the body after it, or a body alone.
# Sample keys that a library publishes in its own source and the linker copies into our programs: the SHA-256 of the exact
# block, from BEGIN to END, and where it is published. Nothing else admits a key, and one file may hold each only once.
PUBLIC_TEST_KEYS = {
    "8cee609888800efd19ea312ebfca9b66575f1d95c2cc88846c018efbfe671501":
        "Go standard library, net/http/internal/testcert/testcert.go: LocalhostKey, the key of a test certificate",
    "1baeac79a6986396ba786d67029f862b71f0a15956527bcb2ae41a99906d806e":
        "github.com/stripe/goproxy, certs.go and key.pem: the demonstration CA key",
}
KEY_HEADER_RE = re.compile(rb"-----BEGIN ([A-Za-z0-9 _-]{0,100}?(?:PRIVATE|TESTING) KEY(?: BLOCK)?)-----", re.I)
KEY_WINDOW = 65536  # an RSA-16384 key in PEM is under 13 KiB
# What can stand between two lines of a body: white space, NUL, quotes and commas of a list, or an escaped line end.
_KEY_GAP = rb"(?:[\s\x00\"'`,]|\\+(?:[nrt]|x0[9aAdD]|u000[9aAdD])|%0[aAdD]|&#(?:10|13|x[aAdD]);)"
_KEY_FIELD_RE = re.compile(_KEY_GAP + rb"*[A-Za-z][A-Za-z0-9-]{1,40}:[ \t]*[^\r\n\\\x00]{0,200}(?=" + _KEY_GAP + rb")")
_KEY_TOKEN_RE = re.compile(_KEY_GAP + rb"*([A-Za-z0-9+/=]+)")
# How JSON, JavaScript, HTML and URLs write the +, / and = of a body. The match starts at the first of several backslashes,
# so a long run of them is read once.
_KEY_ESCAPE_RE = re.compile(
    rb"(?<!\\)\\+(?:[+/=]|(?:u00|x)(?:2[bBfF]|3[dD])|u\{0*(?:2[bBfF]|3[dD])\}|0(?:53|57|75))|%(?:25)*(?:2[bBfF]|3[dD])|"
    rb"&(?:amp;)*(?:#0*(?:43|47|61)|#[xX]0*(?:2[bBfF]|3[dD])|plus|sol|equals);")
_KEY_MIN_BODY = 40  # the shortest real body, an Ed25519 key, has 64 characters
# The first characters of a key body in base64 when its header is missing or stands elsewhere: PKCS#8 (RSA, EC, Edwards,
# encrypted), PKCS#1, SEC1 and OpenSSH. A certificate or a public key starts differently.
KEY_BODY_B64_RE = re.compile(
    rb"MII[A-Za-z0-9+/]{3}IBADANBgkqhkiG9w0BAQEFAAS[A-Za-z0-9+/]|MII[A-Za-z0-9+/]{3}IBAAK[BC][A-Za-z0-9+/]|"
    rb"MI[GH][A-Za-z0-9+/]AgEAMB[AM]GByqGSM49AgEG|MHcCAQEEI|MIGkAgEBBD|MIHcAgEBBE|"
    rb"MC4CAQAwBQYDK2V[uw]BCIEI|MEcCAQAwBQYDK2VxBDsEO|MII[A-P][A-Za-z0-9+/]{4}BgkqhkiG9w0BBQ|"
    rb"MI[GH][A-Za-z0-9+/]MF[A-Za-z0-9+/]GCSqGSIb3DQEF|b3BlbnNzaC1rZXktdjEA"
)
KEY_BODY_DER_RE = re.compile(
    rb"\x30\x82..\x02\x01\x00\x30\x0d\x06\x09\x2a\x86\x48\x86\xf7\x0d\x01\x01\x01\x05\x00\x04\x82|"
    rb"\x30\x82[\x01-\x20].\x02\x01\x00\x02\x82[\x00-\x10].\x00[\x80-\xff]|"
    rb"\x02\x01\x00\x30[\x10\x13]\x06\x07\x2a\x86\x48\xce\x3d\x02\x01\x06[\x05\x08]|"
    rb"\x30\x2e\x02\x01\x00\x30\x05\x06\x03\x2b\x65[\x6e\x70]\x04\x22\x04\x20|"
    rb"\x30\x47\x02\x01\x00\x30\x05\x06\x03\x2b\x65\x71\x04\x3b\x04\x39|"
    rb"\x30(?:\x77|\x81[\x80-\xff])\x02\x01\x01\x04(?:\x20.{32}|\x30.{48}|\x42.{66})\xa0[\x05-\x0a]\x06[\x03-\x08]|"
    rb"openssh-key-v1\x00\x00\x00\x00[\x04-\x20](?:none|aes|chacha|3des)",
    re.DOTALL,
)
PEM_IN_B64_RE = re.compile(rb"LS0tLS1CRUdJTi[A-Za-z0-9+/]{24,}={0,2}")


# Starts of keys that our own public source carries as fixtures: a connector must refuse an inline credential, and the
# secret scanner's allowlist names the same strings. Each ends before the first private value of its kind of key. The
# SHA-256 of the exact block (BEGIN to END) or of the exact base64 run, then the kind, the number of bytes it decodes to
# and where it is published. A run one character longer, or the same start with the rest of a key after it, is another
# hash and is refused; check_key_prefixes() refuses to run with an entry that reaches a private value.
PUBLIC_KEY_PREFIXES = {
    "4eaacc72852aa39bda552b6b94a246a9ce69ce6356fea245842a69e13685f612": ("RSA-2048 PKCS#8", 40,
               "olivaresai/olivares 1.0.5: .github/linters/gitleaks.toml:284 and connectors/snowflake/snowflake_test.go:63"),
    "2d742314208a74563e3f7ff61260f1e576b28b643ff612b8b0767f4a7dd3c35f": ("RSA-2048 PKCS#8", 48,
               "olivaresai/olivares 1.0.5: .github/linters/gitleaks.toml:287 and connectors/salesforce/salesforce_test.go:60"),
}
# The DER every key of a kind starts with (None: any byte) and the byte where its first private value can begin. An
# RSA-2048 PKCS#8 key: SEQUENCE, version, rsaEncryption, OCTET STRING, RSAPrivateKey SEQUENCE, version, then the modulus
# (257 bytes with its leading zero) and the public exponent 65537, both public: the private exponent starts at byte 299.
KEY_PREFIX_KINDS = {
    "RSA-2048 PKCS#8": ((0x30, 0x82, 0x04, None, 0x02, 0x01, 0x00, 0x30, 0x0d, 0x06, 0x09, 0x2a, 0x86, 0x48, 0x86, 0xf7,
                         0x0d, 0x01, 0x01, 0x01, 0x05, 0x00, 0x04, 0x82, 0x04, None, 0x30, 0x82, 0x04, None, 0x02, 0x01,
                         0x00, 0x02, 0x82, 0x01, 0x01, 0x00), 299),
}
_KEY_RUN_RE = re.compile(rb"[A-Za-z0-9+/=]+")


def check_key_prefixes(table) -> None:
    """Refuse a list of key starts that names an unknown kind or reaches the private values of its kind."""
    for digest, (kind, length, origin) in table.items():
        if not re.fullmatch(r"[0-9a-f]{64}", digest) or kind not in KEY_PREFIX_KINDS or not origin:
            raise ValueError(f"PUBLIC_KEY_PREFIXES: invalid entry {digest!r}")
        start, private_from = KEY_PREFIX_KINDS[kind]
        if not len(start) * 2 // 3 <= length < private_from:
            raise ValueError(f"PUBLIC_KEY_PREFIXES: {digest[:12]} decodes to {length} bytes; a {kind} key's private "
                             f"values begin at byte {private_from}, and a start shorter than {len(start) * 2 // 3} "
                             "bytes does not show its kind")


def _key_body_follows(data, start: int) -> bool:
    """True when what follows a header is a key body: lines of base64 (40 characters or more), after any PEM fields."""
    limit = min(len(data), start + KEY_WINDOW)
    at = start
    while field := _KEY_FIELD_RE.match(data, at, limit):
        at = field.end()
    body_start = at
    total = 0
    tokens = []
    while token := _KEY_TOKEN_RE.match(data, at, limit):
        tok = token.group(1)
        tokens.append(tok)
        total += len(tok)
        at = token.end()
        if total >= _KEY_MIN_BODY:
            if all(len(t) >= 16 for t in tokens[:-1]) and (len(tokens) > 1 or len(tok) >= 16):
                return True
            joined = b"".join(tokens)
            if KEY_BODY_B64_RE.match(joined):
                return True
            if (len(tokens) >= 2 and all(len(t) >= 8 for t in tokens[:-1])
                    and any(65 <= b <= 90 for b in joined) and any(97 <= b <= 122 for b in joined)
                    and any(b in b"0123456789+/=" for b in joined)):
                return True
        if len(tok) < 16 and len(tokens) > 32:
            break  # prose or a short line that is not a wrapped key body
    # Lines broken shorter than 16 characters: still a body when nothing but base64 stands before the END line.
    end = data.find(b"-----END ", body_start, limit)
    if end < 0:
        return False
    inner = re.sub(_KEY_GAP, b"", bytes(data[body_start:end]))
    return len(inner) >= _KEY_MIN_BODY and re.fullmatch(rb"[A-Za-z0-9+/=]+", inner) is not None


def undo_escapes(data) -> bytes:
    """These bytes with every escaped +, / and = as the character itself."""
    def one(m):
        text = re.sub(rb"^%(?:25)+", b"%", m.group(0).lower())
        if text[-1:] in b"+/=":
            return text[-1:]
        return b"+" if re.search(rb"2b|43|53|plus", text) else b"=" if re.search(rb"3d|61|75|equals", text) else b"/"
    return _KEY_ESCAPE_RE.sub(one, data)


def private_keys(data) -> list:
    """Every private key in these bytes: (offset, kind, SHA-256 of its exact PEM block or base64 run, or "").

    They are read as they are, and again with the escapes of base64 undone: an escape ends a run of base64."""
    found = _keys_as_written(data)
    if _KEY_ESCAPE_RE.search(data):
        for offset, kind, digest in _keys_as_written(undo_escapes(data)):
            removed = 0  # by the escapes before it
            for m in _KEY_ESCAPE_RE.finditer(data):
                if m.start() - removed >= offset:
                    break
                removed += m.end() - m.start() - 1
            if (offset + removed, kind, digest) not in found:
                found.append((offset + removed, kind, digest))
    return found


def _keys_as_written(data) -> list:
    found, blocks = [], []
    for m in KEY_HEADER_RE.finditer(data):
        if not _key_body_follows(data, m.end()):
            continue
        close = b"-----END " + m.group(1) + b"-----"
        end = data.find(close, m.end(), m.end() + KEY_WINDOW)
        stop = end + len(close) if end >= 0 else m.end()
        digest = hashlib.sha256(bytes(data[m.start():stop])).hexdigest() if end >= 0 else ""
        blocks.append((m.start(), stop))
        found.append((m.start(), m.group(1).decode("ascii"), digest))
    for m in KEY_BODY_B64_RE.finditer(data):
        if not any(a <= m.start() < b for a, b in blocks) and _key_body_follows(data, m.start()):
            run = _KEY_RUN_RE.match(data, m.start())
            found.append((m.start(), "key body without its header", hashlib.sha256(bytes(run.group(0))).hexdigest()))
    for m in KEY_BODY_DER_RE.finditer(data):
        found.append((m.start(), "binary (DER or OpenSSH) key", ""))
    for m in PEM_IN_B64_RE.finditer(data):
        chunk = bytes(data[m.start():m.start() + min(m.end() - m.start(), KEY_WINDOW) // 4 * 4])
        try:
            inner = base64.b64decode(chunk)
        except ValueError:
            inner = b""
        if any(_key_body_follows(inner, h.end()) for h in KEY_HEADER_RE.finditer(inner)):
            found.append((m.start(), "PEM key in base64", ""))
    return found

def _key_body(data, offset: int) -> bytes:
    """The base64 of the key private_keys() found at offset: the body of its block, or the run that starts there."""
    header = KEY_HEADER_RE.match(data, offset)
    if header is None:
        run = _KEY_RUN_RE.match(data, offset)
        return bytes(run.group(0)) if run else b""
    end = data.find(b"-----END " + header.group(1) + b"-----", header.end(), header.end() + KEY_WINDOW)
    return re.sub(_KEY_GAP, b"", bytes(data[header.end():end])) if end >= 0 else b""


def _listed_key_start(data, offset: int, digest: str) -> bool:
    """Whether the key at offset is a start listed in PUBLIC_KEY_PREFIXES: its hash, its kind and its length."""
    entry = PUBLIC_KEY_PREFIXES.get(digest)
    if entry is None:
        return False
    kind, length, _ = entry
    start, private_from = KEY_PREFIX_KINDS[kind]
    body = _key_body(data, offset)
    body = body[:len(body) - (len(body) % 4 == 1)]  # a lone last character carries no whole byte
    try:
        der = base64.b64decode(body + b"=" * (-len(body) % 4), validate=True)
    except ValueError:
        return False
    return (len(der) == length < private_from and len(der) >= len(start) * 2 // 3
            and all(want is None or got == want for got, want in zip(der, start)))


# The rows of the two lists above that admitted something in this process.
KEYS_USED = set()


def refused_keys(data) -> list:
    """private_keys() without the first copy of each sample key of PUBLIC_TEST_KEYS and of each listed key start."""
    seen, out = set(), []
    for offset, kind, digest in private_keys(data):
        if digest and digest not in seen and (digest in PUBLIC_TEST_KEYS or _listed_key_start(data, offset, digest)):
            seen.add(digest)
            KEYS_USED.add(digest)
            continue
        out.append((offset, kind))
    return out


def unused_key_rows() -> list:
    """The rows of PUBLIC_TEST_KEYS and PUBLIC_KEY_PREFIXES that admitted nothing in this process, with their origin."""
    rows = {**PUBLIC_TEST_KEYS, **{digest: entry[2] for digest, entry in PUBLIC_KEY_PREFIXES.items()}}
    return sorted((digest, origin) for digest, origin in rows.items() if digest not in KEYS_USED)


try:
    check_key_prefixes(PUBLIC_KEY_PREFIXES)
except ValueError as _err:
    print(f"{Path(sys.argv[0]).name}: UNABLE TO LOOK — {_err}", file=sys.stderr)
    sys.exit(2)
# <<< private-key judge


# >>> header-only judge. The same lines stand in scripts/release/check-release-assets-leak.py and in
# scripts/check-artifact-secrets.py; test_leak_gate_private_keys.py compares them.
def finding_region(path: Path, finding: dict) -> bytes | None:
    """The exact bytes of a private-key finding, found again in its lines of path by their hash."""
    lines = path.read_bytes().split(b"\n")
    return _region_of(b"\n".join(lines[int(finding["StartLine"]) - 1:int(finding["EndLine"])]), finding["SecretSHA256"])


def _region_of(text: bytes, digest: str) -> bytes | None:
    """The bytes from a BEGIN to a KEY----- of text with this SHA-256."""
    starts = [m.start() for m in re.finditer(rb"-----BEGIN", text, re.I)]
    ends = [m.end() for m in re.finditer(rb"KEY(?: BLOCK)?-----", text, re.I)]
    regions = (text[a:b] for a in starts for b in ends if b > a)
    return next((r for r in regions if hashlib.sha256(r).hexdigest() == digest), None)


# What gitleaks 8.30.1 undoes in place before it looks again, up to --max-decode-depth times (detect/codec): %XX from the
# first to the last of a line, U+XXXX and \uXXXX. It also undoes hex and base64; a finding with those stays refused.
_SCANNER_ESCAPES_RE = re.compile(
    rb"(%[0-9A-Fa-f]{2}(?:.*%[0-9A-Fa-f]{2})?)|((?:U\+[0-9A-Fa-f]{4}(?:\s|$))+|(?:\\{1,2}[uU][0-9A-Fa-f]{4})+)|"
    rb"[\w/+-]{16,}={0,2}", re.A)


def undo_scanner_escapes(data: bytes) -> bytes:
    """data as the scanner reads it in its next pass."""
    percent_end = -1

    def one(m):
        nonlocal percent_end
        if m.group(1):
            percent_end = m.end()
            text = re.sub(rb"%([0-9A-Fa-f]{2})", lambda x: bytes([int(x.group(1), 16)]), m.group(1))
            codes = [int(code, 16) for code in re.findall(rb"%([0-9A-Fa-f]{2})", m.group(1))]
            return text if all(8 < code < 127 for code in codes) else m.group(0)
        # A code point that touches a percent run waits for the next pass.
        if m.group(2) and m.start() != percent_end and not re.match(rb"%[0-9A-Fa-f]{2}", data[m.end():m.end() + 3]):
            codes = [int(code, 16) for code in re.findall(rb"[uU]\+?([0-9A-Fa-f]{4})", m.group(2))]
            return "".join("\ufffd" if 0xD800 <= code < 0xE000 else chr(code) for code in codes).encode("utf-8")
        return m.group(0)
    return _SCANNER_ESCAPES_RE.sub(one, data)


def decoded_copies(path: Path, finding: dict) -> list:
    """Where a private-key finding that the scanner made after it undid escapes stands: (text, start, end) of each copy.

    Its hash is not of bytes of the file, so the same escapes are undone in its lines until the hash is found. Empty for
    a finding that is not of this kind and for one whose bytes are not found: both stay refused."""
    kinds = {tag for tag in finding.get("Tags") or [] if tag.startswith("decoded:")}
    if not kinds or not kinds <= {"decoded:percent", "decoded:unicode"}:
        return []
    lines = path.read_bytes().split(b"\n")
    first, last = int(finding["StartLine"]), int(finding["EndLine"])
    # The window after them is what names_only() reads next, and the scanner can give a last line that is too low.
    text = b"\n".join(lines[first - 1:last]) + b"\n" + b"\n".join(lines[last:])[:KEY_WINDOW]
    for _ in range(5):
        text = undo_scanner_escapes(text)
        region = _region_of(text, finding["SecretSHA256"])
        if region is not None:
            return [(text, m.start(), m.start() + len(region)) for m in re.finditer(b"(?=" + re.escape(region) + b")", text)]
    return []


def headers_only(region: bytes) -> bool:
    """Whether gitleaks' private-key rule matched two PEM headers and the text between them, with no key material.

    That rule reads BEGIN, any 64 characters or more, then KEY-----: in a program, two headers that messages or a parser
    name. The region must start and end with armor lines and have no private_keys() hit, and the bytes between those armor
    lines must hold no key-like base64 block."""
    if private_keys(region):
        return False
    open_m = KEY_HEADER_RE.match(region)
    close_m = re.search(rb"-----(?:BEGIN|END) [A-Za-z0-9 _-]{0,100}?KEY(?: BLOCK)?-----$", region, re.I)
    if open_m is None or close_m is None or close_m.start() < open_m.end():
        return False
    between = undo_escapes(region[open_m.end():close_m.start()])
    run_len, run_parts = 0, []
    for raw_line in between.splitlines():
        tok = raw_line.strip()
        if not tok:
            continue
        if re.fullmatch(rb"[A-Za-z0-9+/=]{12,}", tok) and not re.fullmatch(rb"[A-Za-z]+/[A-Za-z/]+", tok):
            run_parts.append(tok)
            run_len += len(tok)
            if run_len >= _KEY_MIN_BODY:
                joined = b"".join(run_parts)
                if (KEY_BODY_B64_RE.match(joined)
                        or (any(65 <= b <= 90 for b in joined) and any(97 <= b <= 122 for b in joined)
                            and any(b in b"0123456789+/=" for b in joined))):
                    return False
        else:
            run_len, run_parts = 0, []
    return True


def names_only(data, start, end):
    """Whether data[start:end], a match of the scanner's private-key rule, and what follows it hold no key.

    The match ends at the first KEY-----, which can be the BEGIN line of a real key, and the scanner then goes on after
    it and does not see that key. So after a match that ends in the BEGIN line of a private key, what follows that line is
    judged too, to the next KEY----- or for KEY_WINDOW bytes, and so on. No run of 40 base64 characters that looks like a
    key may stand in any of it, also inside a line."""
    while True:
        piece = undo_escapes(data[start:end])
        if not re.search(rb'KEY(?: BLOCK)?-----$', piece, re.I):
            piece += b'\n-----END PRIVATE KEY-----'  # the window ended first: judged as if the block closed here
        if not headers_only(piece) or any(
                re.search(rb'[A-Z]', run) and re.search(rb'[a-z]', run) and re.search(rb'[0-9+/=]', run)
                for run in re.findall(rb'[A-Za-z0-9+/=]{%d,}' % _KEY_MIN_BODY, piece)):
            return False
        last = [m for m in KEY_HEADER_RE.finditer(data, start, end) if m.end() == end]
        if not last:
            return True
        start = last[0].start()
        close = re.compile(rb'KEY(?: BLOCK)?-----', re.I).search(data, end, end + KEY_WINDOW)
        end = close.end() if close else min(len(data), end + KEY_WINDOW)
# <<< header-only judge


def names_headers_only(path, finding):
    """Whether a private-key finding in a program is only text between PEM headers that the program names.

    The finding does not say which copy of its text it is, so every copy in the file must be that."""
    if finding['RuleID'] != 'private-key':
        return False
    region = finding_region(path, finding)
    if region is None:
        copies = decoded_copies(path, finding)
        return bool(copies) and all(names_only(*copy) for copy in copies)
    data = path.read_bytes()
    at = data.find(region)
    while at >= 0:
        if not names_only(data, at, at + len(region)):
            return False
        at = data.find(region, at + 1)
    return True


def run_scanner(scratch, target_dir, config_path, label):
    """The findings of scan-secrets.py, which reads every staged file whole and reports hashes, never a value."""
    regular_file(config_path, label)
    if not any(target_dir.iterdir()):
        return []
    report = scratch / f'report-{label}.json'
    result = subprocess.run([sys.executable, '-IB', str(Path(__file__).with_name('scan-secrets.py')), '--source',
                             str(target_dir), '--config', str(config_path), '--report', str(report)],
                            cwd=scratch, capture_output=True, timeout=3700)
    if result.returncode not in (0, 1) or not report.is_file():
        raise ValueError('scanner did not completely inspect the artifacts')
    findings = json.loads(report.read_text())
    if not isinstance(findings, list) or bool(findings) != (result.returncode == 1):
        raise ValueError('scanner returned an invalid result')
    if label == 'binary':
        # The console's translations and the Go libraries name PEM headers. No value and no path is admitted by this.
        findings = [f for f in findings if not names_headers_only(target_dir / f['File'], f)]
    for finding in findings:
        finding['FileSHA256'] = hashlib.sha256(str(target_dir / finding.pop('File')).encode()).hexdigest()
    return findings


def inspect(paths, copied=None):
    """The scanner's findings over every member of the inputs, {FileSHA256: (origin, SHA-256 of the whole member)} for
    the scanned files, and {(input name, SHA-256)} of every member."""
    if not shutil.which('gitleaks'):
        raise ValueError('gitleaks is unavailable')
    text_config = Path(__file__).with_name('artifact-secrets.toml')
    binary_config = Path(__file__).with_name('artifact-secrets-binary.toml')
    with tempfile.TemporaryDirectory(prefix='artifact-secrets-') as temporary:
        scratch = Path(temporary)
        targets = scratch / 'targets'
        binary_targets = scratch / 'targets-binary'
        targets.mkdir()
        binary_targets.mkdir()
        origins = {}
        digests = {}
        counter = itertools.count()
        for path in paths:
            if copied is None:
                prepare(path, targets, counter, origins, path.name, 0, binary_targets, digests)
                continue
            regular_file(path, 'saved image')
            for number, (name, data) in enumerate(image_members(path.read_bytes(), copied)):
                member = scratch / 'image' / str(number) / Path(name).name
                member.parent.mkdir(parents=True)
                member.write_bytes(data)
                prepare(member, targets, counter, origins, path.name + '!' + name, 1, binary_targets)
        scanned = {hashlib.sha256(str(path).encode()).hexdigest(): (origins[path.parent.name], digests.get(path.parent.name))
                   for path in itertools.chain(targets.glob('*/*'), binary_targets.glob('*/*'))
                   if path.is_file()}
        members = {(origins[index].split('!', 1)[0], digest) for index, digest in digests.items()}
        findings = (run_scanner(scratch, targets, text_config, 'text')
                    + run_scanner(scratch, binary_targets, binary_config, 'binary'))
        # The scanner reports no key whose BEGIN line it read as the end of another match, or that shares a match with one
        # of its stop words. The gate of record looks for keys in every file by itself, and so does this.
        for path in itertools.chain(targets.glob('*/*'), binary_targets.glob('*/*')):
            data = path.read_bytes()
            findings += [{'RuleID': 'private-key', 'FileSHA256': hashlib.sha256(str(path).encode()).hexdigest(),
                          'SecretSHA256': '', 'MatchSHA256': '', 'StartLine': data.count(b'\n', 0, offset) + 1, 'Tags': []}
                         for offset, _ in refused_keys(data)]
        return findings, scanned, members


def scan(paths, copied=None):
    listed = {} if copied is not None else public_files_of(paths)
    findings, scanned, members = inspect(paths, copied)
    absent = [(name, digest) for name, files in listed.items() for digest in files if (name, digest) not in members]
    for name, digest in absent:
        print(json.dumps({'RuleID': 'unused-public-file', 'Package': name, 'SHA256': digest}), file=sys.stderr)
    if absent:
        print(f'artifact-secrets: BLOCKED ({len(absent)} files of {DOCUMENTS_LIST.name} are not in their package; '
              'a row nothing uses is refused)', file=sys.stderr)

    def public(finding):
        origin, digest = scanned[finding['FileSHA256']]
        return digest in listed.get(origin.split('!', 1)[0], ())

    judged = [finding for finding in findings if not public(finding)]
    locations = {key: origin for key, (origin, _) in scanned.items()}
    blocked = unexempted_findings(judged, locations)
    if blocked:
        print(f'artifact-secrets: BLOCKED ({len(blocked)} findings; values withheld)', file=sys.stderr)
        for finding in blocked:
            # A filename can itself contain a credential. Emit a stable member
            # identifier rather than disclosing filenames, matches or context.
            print(json.dumps({'RuleID': finding.get('RuleID'),
                              'FileSHA256': hashlib.sha256(locations[finding['FileSHA256']].encode()).hexdigest(),
                              'StartLine': finding.get('StartLine')}), file=sys.stderr)
    if blocked or absent:
        return 1
    if listed:
        print(f'artifact-secrets: {len(findings) - len(judged)} findings are in files that equal listed upstream files')
    print(f'artifact-secrets: PASS ({len(paths)} built files; {len(judged)} pinned findings)')
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--checksums', type=Path)
    parser.add_argument('files', type=Path, nargs='*')
    parser.add_argument('--image-dockerfile', type=Path,
                        help='inspect a saved image: metadata plus the paths this Dockerfile copies')
    args = parser.parse_args()
    paths = args.files
    if args.checksums:
        regular_file(args.checksums, 'checksums')
        for name, digest in read_checksum_rows(args.checksums).items():
            path = Path(name) if name in RELEASE_EVIDENCE else args.checksums.parent / name
            regular_file(path, 'checksummed artifact')
            if digest_file(path) != digest:
                raise ValueError('artifact changed after checksumming')
            paths.append(path)
        paths.append(args.checksums)
    if not paths:
        raise ValueError('no built artifacts supplied')
    if args.image_dockerfile:
        if args.checksums or len(paths) != 1:
            raise ValueError('an image scan takes exactly one saved image')
        return scan(paths, copied_paths(args.image_dockerfile))
    return scan(paths)


if __name__ == '__main__':
    try:
        sys.exit(main())
    except Exception:
        # Neither exception text nor scanner logs may disclose an artifact's contents.
        print('artifact-secrets: COULD NOT SCAN; publication blocked', file=sys.stderr)
        sys.exit(2)
