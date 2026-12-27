#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Named, offline native-version qualification with the real pinned release tools."""
import ctypes
import gzip
import io
import json
import os
import platform
import re
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

import package_repository_lib as packages
from importlib.util import spec_from_file_location, module_from_spec
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
_spec = spec_from_file_location('native_builder', ROOT / 'scripts/build-native-release-packages.py')
builder = module_from_spec(_spec)
_spec.loader.exec_module(builder)
VERSIONS = ('1.0.0', '1.0.1', '1.1.0', '1.9.0', '1.10.0', '1.299.0', '2.0.0')


def numeric_segments(version):
    # Restricted to these numeric release versions. RPM compares numeric segments
    # numerically, then segment count (rpm-version(7)); APK compares successive
    # numeric tokens (apk-tools src/version.c). No general SemVer emulation here.
    return tuple(int(part) for part in version.split('.'))


# The installed release fixture, 0.9, as the package before ed562565 was: it depended on apparmor only.
INSTALLED_FIXTURE_DEPENDS = ('apparmor',)
# The upgrade the user is told to run (docs-site how-to/install-from-packages.md): the test runs exactly that command.
UPGRADE_DOC = ROOT / 'docs-site/src/content/docs/how-to/install-from-packages.md'


def documented_apt_upgrade():
    """The apt-get arguments of the documented repository upgrade («sudo apt-get update && sudo apt-get ...»)."""
    text = ' '.join(UPGRADE_DOC.read_text(encoding='utf-8').split())
    # The repository upgrade sentence («After that, `sudo apt-get update && sudo apt-get ...`»), not the setup steps.
    match = re.search(r'After that, `sudo apt-get update && sudo apt-get ([^`]+)`', text)
    if not match:
        raise AssertionError(f'{UPGRADE_DOC} gives no «After that, `sudo apt-get update && sudo apt-get ...`» upgrade')
    return match.group(1).split()


def candidate_dependencies(package):
    """(name, version) of what a .deb depends on (Pre-Depends and Depends; the first of each alternative), each at a
    version its constraint admits."""
    out = []
    for field in ('Pre-Depends', 'Depends'):
        value = subprocess.run(['dpkg-deb', '-f', str(package), field], capture_output=True, text=True, check=True).stdout.strip()
        for group in filter(None, (g.strip() for g in value.split(','))):
            first = group.split('|')[0].strip()
            name = first.split('(')[0].split(':')[0].strip()
            version = '999'
            if '(' in first:
                op, wanted = first.split('(', 1)[1].rstrip(')').split()
                version = wanted if op in ('=', '>=', '<=') else (wanted + '.1' if op == '>>' else '0')
            out.append((name, version))
    return out


def dependency_fixture(package, state):
    """The installed release's dependencies as installed (status stanzas), and every other dependency of the candidate
    as a real package in the isolated repository (Packages stanzas), the way the archive would offer it."""
    status, offered = [], []
    for name, version in candidate_dependencies(package):
        if name in INSTALLED_FIXTURE_DEPENDS:
            status.append(f'Package: {name}\nStatus: install ok installed\nArchitecture: all\nVersion: {version}\n'
                          f'Description: dependency of the installed release fixture\n\n')
            continue
        root = state / f'dep-{name}'
        (root / 'DEBIAN').mkdir(parents=True)
        (root / 'DEBIAN' / 'control').write_text(f'Package: {name}\nVersion: {version}\nArchitecture: all\n'
                                                 f'Maintainer: Olivares AI <dev@example.invalid>\nDescription: archive stand-in\n')
        deb = state / f'{name}_{version.replace(":", "%3a")}_all.deb'
        subprocess.run(['dpkg-deb', '--root-owner-group', '-b', str(root), str(deb)], check=True, capture_output=True)
        control = subprocess.check_output(['dpkg-deb', '-f', str(deb)], text=True)
        offered.append(control + f'Filename: {deb.name}\nSize: {deb.stat().st_size}\nSHA256: {packages.digest_file(deb)}\n\n')
    return ''.join(status), ''.join(offered)


def apt_upgrade_offer(package, version, parent):
    # An isolated APT state models an earlier two-number installation fixture.
    # No host package state, configured source or network is used.
    state = parent / ('apt-' + version)
    for directory in ('lists/partial', 'archives/partial', 'sourceparts', 'preferencesparts', 'configparts'):
        (state / directory).mkdir(parents=True)
    (state / 'apt.conf').write_text(f'Dir::Etc::parts {json.dumps(str(state / "configparts"))};\nDir::Etc::main {json.dumps(str(state / "apt.conf"))};\n')
    env = dict(os.environ, APT_CONFIG=str(state / 'apt.conf'), LC_ALL='C')
    shutil.copyfile(package, state / package.name)
    control = subprocess.check_output(['dpkg-deb', '-f', str(package)], text=True)
    # The installed host is the installed release with its own dependencies; a dependency the candidate adds (git since
    # ed562565) is offered by the repository, as the archive offers it, and the documented upgrade must install it.
    installed, offered = dependency_fixture(package, state)
    (state / 'Packages').write_text(control + f'Filename: {package.name}\nSize: {package.stat().st_size}\nSHA256: {packages.digest_file(package)}\n\n'
                                    + offered)
    installed_depends = ', '.join(INSTALLED_FIXTURE_DEPENDS)
    (state / 'status').write_text(f'Package: olivares\nStatus: install ok installed\nArchitecture: amd64\nVersion: 0.9\n'
                                  f'Depends: {installed_depends}\nDescription: installed release fixture\n\n' + installed)
    (state / 'sources.list').write_text(f'deb [trusted=yes] file:{state} ./\n')
    options = ['-o', f'Dir::State={state}', '-o', f'Dir::State::status={state / "status"}',
               '-o', f'Dir::Cache={state}', '-o', f'Dir::Etc::sourcelist={state / "sources.list"}',
               '-o', f'Dir::Etc::sourceparts={state / "sourceparts"}', '-o', f'Dir::Etc::preferencesparts={state / "preferencesparts"}',
               '-o', f'Dir::Etc::parts={state / "configparts"}', '-o', f'Dir::Etc::main={state / "apt.conf"}',
               '-o', 'APT::Architecture=amd64', '-o', 'APT::Sandbox::User=root', '-o', 'Debug::NoLocking=true']
    config = subprocess.check_output(['apt-config', *options, 'dump'], env=env, text=True)
    if 'Post-Invoke' in config:
        raise AssertionError('isolated APT fixture loaded host hooks')
    subprocess.run(['apt-get', *options, 'update', '-qq'], env=env, check=True)
    policy = subprocess.check_output(['apt-cache', *options, 'policy', 'olivares'], env=env, text=True)
    if 'Installed: 0.9' not in policy or f'Candidate: {version}' not in policy:
        raise AssertionError(policy)
    # Exactly the documented command, simulated (-s): a release that brings a new dependency must be taken, not kept back.
    documented = documented_apt_upgrade()
    upgrade = subprocess.check_output(['apt-get', *options, '-s', '-y', *documented], env=env, text=True)
    if f'Inst olivares [0.9] ({version} ' not in upgrade:
        raise AssertionError(f'the documented upgrade «apt-get {" ".join(documented)}» does not take {version}:\n{upgrade}')
    print(f'APT isolated repository: installed 0.9 -> candidate {version}; «apt-get {" ".join(documented)}» takes it')


def arch_tar(path):
    zstd = ctypes.CDLL('libzstd.so.1')
    zstd.ZSTD_decompress.argtypes = [ctypes.c_void_p, ctypes.c_size_t, ctypes.c_void_p, ctypes.c_size_t]
    zstd.ZSTD_decompress.restype = ctypes.c_size_t
    zstd.ZSTD_isError.argtypes = [ctypes.c_size_t]
    zstd.ZSTD_isError.restype = ctypes.c_uint
    data = path.read_bytes()
    output = ctypes.create_string_buffer(16 * 1024 * 1024)
    size = zstd.ZSTD_decompress(output, len(output), data, len(data))
    if zstd.ZSTD_isError(size):
        raise ValueError('could not inspect the real Arch package')
    return tarfile.open(fileobj=io.BytesIO(output.raw[:size]))


def arch_version(path):
    with arch_tar(path) as bundle:
        text = bundle.extractfile('.PKGINFO').read().decode()
    return next(line.split(' = ', 1)[1] for line in text.splitlines() if line.startswith('pkgver = ')).rsplit('-', 1)[0]


def tar_owner(member):
    # nFPM's Arch payload carries uid 0 with no user name; pacman extracts by number.
    return member.uname or ('root' if member.uid == 0 else str(member.uid))


def payload_mode_owner(path, name):
    """Mode and owner name of NAME in a built package's payload, read from its own headers."""
    return payload_mode_owner_group(path, name)[:2]


def payload_mode_owner_group(path, name):
    """Mode, owner name and group name of NAME in a built .deb or .rpm payload, read from its own headers."""
    if path.suffix == '.deb':
        data = subprocess.check_output(['dpkg-deb', '--fsys-tarfile', str(path)])
        with tarfile.open(fileobj=io.BytesIO(data)) as bundle:
            member = bundle.getmember('.' + name)
            return member.mode & 0o7777, tar_owner(member), member.gname or str(member.gid)
    if path.suffix == '.rpm':
        data = path.read_bytes()
        _, signature_end = packages._parse_rpm_header(data, 96)
        tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
        listed = lambda tag: tags[tag] if isinstance(tags[tag], list) else [tags[tag]]
        dirs, bases, indexes = listed(1118), listed(1117), listed(1116)
        files = [dirs[i] + base for i, base in zip(indexes, bases)]
        at = files.index(name)
        return listed(1030)[at] & 0o7777, listed(1039)[at], listed(1040)[at]
    with arch_tar(path) as bundle:
        member = bundle.getmember(name.lstrip('/'))
        return member.mode & 0o7777, tar_owner(member), member.gname or str(member.gid)


# rpm header tags: the scriptlets and their interpreters, the triggers, the relations, and the payload's names, modes,
# owners, file flags (%config, noreplace, %ghost, %doc) and link targets (1036, read with the files).
RPM_SHAPE_TAGS = {1023: 'prein', 1024: 'postin', 1025: 'preun', 1026: 'postun', 1151: 'pretrans', 1152: 'posttrans',
                  1085: 'preinprog', 1086: 'postinprog', 1087: 'preunprog', 1088: 'postunprog',
                  1065: 'triggerscripts', 1066: 'triggername', 1067: 'triggerversion', 1068: 'triggerflags',
                  1069: 'triggerindex', 1092: 'triggerscriptprog',
                  1049: 'requirename', 1048: 'requireflags', 1050: 'requireversion', 5046: 'recommendname',
                  5049: 'suggestname', 1054: 'conflictname', 1090: 'obsoletename', 1047: 'providename',
                  # triggers: scripts, interpreters, names, versions, flags, index; then file triggers
                  # (5066-5072) and transaction file triggers (5076-5082).
                  1065: 'triggerscripts', 1066: 'triggername', 1067: 'triggerversion', 1068: 'triggerflags',
                  1069: 'triggerindex', 1092: 'triggerscriptprog',
                  **{tag: f'filetrigger{tag}' for tag in range(5066, 5073)},
                  **{tag: f'transfiletrigger{tag}' for tag in range(5076, 5083)}}
# deb control fields that differ between two builds of one recipe only by their version and payload size.
DEB_VERSIONED_FIELDS = ('Version', 'Installed-Size')


def deb_control(path):
    """Every field of a .deb's control paragraph, continuation lines kept with their field, but its Version and its
    Installed-Size (the payload's size: the candidate carries another binary, and sizes are not compared)."""
    fields, name = {}, None
    for line in subprocess.check_output(['dpkg-deb', '-f', str(path)], text=True).splitlines():
        if line[:1] in (' ', '\t') and name:
            fields[name] += '\n' + line
        else:
            name, _, value = line.partition(':')
            fields[name] = value.strip()
    del fields['Version'], fields['Installed-Size']
    return fields


def package_shape(path):
    """What a person's package manager acts on in a .deb or .rpm, but for the version: scriptlets, triggers, control
    fields and relations, and each payload entry's mode, owner, group, link target and (rpm) file flags."""
    if path.suffix == '.deb':
        control = subprocess.check_output(['dpkg-deb', '--ctrl-tarfile', str(path)])
        with tarfile.open(fileobj=io.BytesIO(control)) as bundle:
            scripts = {m.name.lstrip('./'): (m.mode & 0o7777, bundle.extractfile(m).read())
                       for m in bundle.getmembers() if m.isfile() and m.name.lstrip('./') not in ('control', 'md5sums')}
        data = subprocess.check_output(['dpkg-deb', '--fsys-tarfile', str(path)])
        with tarfile.open(fileobj=io.BytesIO(data)) as bundle:
            files = {m.name: (m.type, m.mode & 0o7777, tar_owner(m), m.gname or str(m.gid), m.linkname)
                     for m in bundle.getmembers()}
        return {'scripts': scripts, 'control': deb_control(path), 'files': files}
    data = path.read_bytes()
    _, signature_end = packages._parse_rpm_header(data, 96)
    tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
    listed = lambda tag: tags.get(tag) if isinstance(tags.get(tag), list) else [tags.get(tag)]
    shape = {name: listed(tag) for tag, name in RPM_SHAPE_TAGS.items()}
    # The package provides itself at its own version; the rest of what it provides is compared.
    provides = [(n, v) for n, v in zip(listed(1047), listed(1112)) if n != tags.get(1000)]
    shape['providename'] = provides
    dirs, bases, indexes = listed(1118), listed(1117), listed(1116)
    names = [dirs[i] + base for i, base in zip(indexes, bases)]
    # mode, user, group, file flags (1037: %config, noreplace, %ghost, %doc, ...) and link target (1036)
    flags = listed(1037) if 1037 in tags else [None] * len(names)
    shape['files'] = dict(zip(names, zip(listed(1030), listed(1039), listed(1040), flags, listed(1036))))
    return shape


# The builder runs the archive's own binary for the man pages and completions.
FIXTURE_ENGINE = b'''#!/bin/sh
case "$1" in
__man) printf '.TH "OLIVARES" "1"\\n' >"$2/olivares.1"; printf '.TH "OLIVARES-SESSION-START" "1"\\n' >"$2/olivares-session-start.1" ;;
completion) echo "# olivares $2 completion" ;;
esac
'''
DOCS = ('/usr/share/man/man1/olivares.1.gz', '/usr/share/man/man1/olivares-session-start.1.gz',
        '/usr/share/bash-completion/completions/olivares', '/usr/share/fish/vendor_completions.d/olivares.fish')
# Debian's zsh reads vendor-completions; Fedora/RHEL and Alpine read site-functions.
ZSH = {'.deb': '/usr/share/zsh/vendor-completions/_olivares', '.rpm': '/usr/share/zsh/site-functions/_olivares',
       '.apk': '/usr/share/zsh/site-functions/_olivares'}


def nfpm_binary():
    """The pinned nFPM, as scripts/ensure-nfpm.sh provides it."""
    return subprocess.check_output(['bash', str(ROOT / 'scripts/ensure-nfpm.sh'), '--dest',
        os.environ.get('OLIVARES_NFPM_DIR', str(Path(os.environ.get('XDG_CACHE_HOME', str(Path.home() / '.cache'))) / 'olivares/nfpm'))],
        text=True).strip()


def policy_package(dist, version='1.11.0', name='olivares-selinux'):
    """A noarch rpm standing for the product's policy package, where scripts/build-selinux-package.sh writes it."""
    nfpm = nfpm_binary()
    module = dist / '.policy-fixture.cil.bz2'
    module.write_bytes(b'BZh9fixture')
    config = dist / '.policy-fixture.json'
    config.write_text(json.dumps({'name': name, 'arch': 'all', 'platform': 'linux', 'version': '1.0.0', 'release': '49.el10',
                                  'maintainer': 'Olivares.AI <enterprise@olivares.ai>', 'description': 'fixture',
                                  'license': 'AGPL-3.0-only', 'contents': [{'src': str(module),
                                  'dst': '/usr/share/selinux/packages/targeted/olivares.cil.bz2'}]}))
    target = dist / f'olivares-selinux_{version}_linux_noarch.rpm'
    subprocess.run([nfpm, 'package', '--config', str(config), '--packager', 'rpm', '--target', str(target)], check=True,
                   capture_output=True)
    module.unlink()
    config.unlink()
    return target


def policy_floor():
    """The product rpm's requirement on the policy package: this tree's olivares-selinux.spec Version-Release or newer."""
    spec = (ROOT / 'packaging/selinux/olivares-selinux.spec').read_text(encoding='utf-8')
    version = re.search(r'^Version:\s+(\S+)$', spec, re.M).group(1)
    release = re.search(r'^Release:\s+([0-9]+)', spec, re.M).group(1)
    return f'(olivares-selinux >= {version}-{release} if selinux-policy-targeted)'


def documents_packages(dist, version='1.11.0', name='olivares-documents', omit=()):
    """Stand-in deb and rpm files standing for olivares-documents, where scripts/build-documents-package.py writes them."""
    nfpm = nfpm_binary()
    marker = dist / '.documents-fixture.txt'
    marker.write_text('fixture\n', encoding='utf-8')
    core, _, rc = version.partition('-rc.')
    built = []
    for arch in ('amd64', 'arm64'):
        for fmt in ('deb', 'rpm'):
            if (arch, fmt) in omit:
                continue
            cfg = {
                'name': name,
                'arch': arch,
                'platform': 'linux',
                'version': core if rc else version,
                'version_schema': 'none',
                'maintainer': 'Olivares AI <enterprise@olivares.ai>',
                'description': 'fixture',
                'license': 'AGPL-3.0-only',
                'contents': [{'src': str(marker), 'dst': '/usr/share/doc/olivares-documents/fixture'}],
            }
            if rc:
                cfg['prerelease'] = f'rc.{rc}'
            config = dist / f'.documents-fixture-{arch}-{fmt}.json'
            config.write_text(json.dumps(cfg))
            target = dist / f'olivares-documents_{version}_linux_{arch}.{fmt}'
            subprocess.run([nfpm, 'package', '--config', str(config), '--packager', fmt, '--target', str(target)],
                           check=True, capture_output=True)
            config.unlink()
            built.append(target)
    marker.unlink()
    return built


def products(paths):
    """The product's own native packages of a build: policy and documents packages beside them have their own checks."""
    return [path for path in paths if not path.name.startswith(('olivares-selinux_', 'olivares-documents_'))]


def release_fixture(dist, policy=True, documents=True):
    if policy:
        policy_package(dist)
    if documents:
        documents_packages(dist)
    rows = []
    for arch in ('amd64', 'arm64'):
        archive = dist / f'olivares_1.11.0_linux_{arch}.tar.gz'
        with tarfile.open(archive, 'w:gz') as bundle:
            engine = tarfile.TarInfo('olivares')
            engine.size, engine.mode = len(FIXTURE_ENGINE), 0o755
            bundle.addfile(engine, io.BytesIO(FIXTURE_ENGINE))
            notice = tarfile.TarInfo('NOTICE')
            payload = b'Generated dependency attribution\n'
            notice.size = len(payload)
            bundle.addfile(notice, io.BytesIO(payload))
        rows.append(f'{packages.digest_file(archive)}  {archive.name}\n')
    (dist / 'checksums.txt').write_text(''.join(rows))



def builder_canon() -> str:
    return subprocess.check_output(['sh', str(ROOT / 'scripts/build-ldflags.sh'), '--version'], text=True).strip()


def native_fixture(project: Path):
    """A one-file Go project with a release-shaped GoReleaser config: (project, goreleaser, nfpm)."""
    (project / 'go.mod').write_text('module example.invalid/nativefixture\ngo 1.26\n')
    (project / 'main.go').write_text('package main\nimport ("fmt";"os")\nvar version="dev"\nfunc main(){if len(os.Args)==3&&os.Args[1]=="__man"{_=os.WriteFile(os.Args[2]+"/olivares.1",[]byte(".TH OLIVARES 1\\n"),0o644);return};fmt.Println("olivares "+version)}\n')
    for command in (['git', 'init', '-q'], ['git', 'add', '.'],
        ['git', '-c', 'core.hooksPath=', '-c', 'commit.gpgsign=false', '-c', 'user.name=fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-q', '--no-verify', '-m', 'test: native fixture'],
        ['git', 'remote', 'add', 'origin', 'https://example.invalid/olivares/olivares.git']):
        subprocess.run(command, cwd=project, check=True)
    goreleaser = subprocess.check_output(['bash', str(ROOT / 'scripts/ensure-goreleaser.sh'), '--dest', str(project / 'tools')], text=True).strip()
    nfpm = subprocess.check_output(['bash', str(ROOT / 'scripts/ensure-nfpm.sh'), '--dest', str(project / 'tools')], text=True).strip()
    (project / 'NOTICE').write_text('Generated dependency attribution\n')
    return project, goreleaser, nfpm


def goreleaser_snapshot(project: Path, goreleaser: str, version: str) -> Path:
    config = {'version': 2, 'project_name': 'olivares', 'snapshot': {'version_template': version},
        'checksum': {'name_template': 'checksums.txt', 'algorithm': 'sha256'},
        'builds': [{'id': 'base', 'main': '.', 'binary': 'olivares', 'env': ['CGO_ENABLED=0'],
            'ldflags': ['-X main.version={{ .Version }}'], 'goos': ['linux'], 'goarch': ['amd64', 'arm64']}],
        'archives': [{'ids': ['base'], 'formats': ['tar.gz'], 'files': ['NOTICE'], 'name_template': 'olivares_{{ .Version }}_{{ .Os }}_{{ .Arch }}'}]}
    (project / '.goreleaser.yaml').write_text(json.dumps(config))
    env = dict(os.environ, GOWORK='off', GORELEASER_CURRENT_TAG=version)
    subprocess.run([goreleaser, 'release', '--snapshot', '--clean', '--parallelism', '2',
        '--skip=before,publish,sign,sbom,docker,validate,homebrew,ko,nix,scoop,snapcraft,winget,aur,announce,notarize,chocolatey,flatpak,makeself,mcp,srpm'], cwd=project, env=env, check=True)
    return project / 'dist'

class NativeReleaseVersions(unittest.TestCase):
    def test_rpm_requires_its_scriptlet_interpreter(self) -> None:
        with tempfile.TemporaryDirectory(prefix='native-rpm-shell-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            for path in products(paths):
                if path.suffix != '.rpm':
                    continue
                data = path.read_bytes()
                _, signature_end = packages._parse_rpm_header(data, 96)
                tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
                self.assertIn('/bin/sh', tags.get(1049, []), f'{path.name}: RPM may run %post before bash is installed')

    def test_rpm_names_each_distributions_package_of_a_shared_dependency(self) -> None:
        # openSUSE Leap 16.0 has shadow, not shadow-utils, and libstdc++6, not libstdc++: zypper refused an rpm that
        # required libstdc++ ("nothing provides 'libstdc++'"). The built rpm names either package of each.
        with tempfile.TemporaryDirectory(prefix='native-rpm-either-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            rpms = [path for path in products(paths) if path.suffix == '.rpm']
            self.assertTrue(rpms)
            for path in rpms:
                data = path.read_bytes()
                _, signature_end = packages._parse_rpm_header(data, 96)
                tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
                requires = tags.get(1049, [])
                for either in ('(shadow-utils or shadow)', '(libstdc++ or libstdc++6)'):
                    self.assertIn(either, requires, f'{path.name}: {either} is not required')
                for bare in ('shadow-utils', 'shadow', 'libstdc++', 'libstdc++6'):
                    self.assertNotIn(bare, requires, f'{path.name}: {bare} alone has no provider on one family')

    def test_rpm_requires_bubblewrap_except_on_rhel_where_it_recommends_it(self) -> None:
        # Grok Build's own sandbox runs bubblewrap. The repositories of the RHEL 10 UBI image do not carry it, so an
        # rpm that required it could not be resolved there. A RHEL host is the one whose release package provides
        # config(redhat-release) (AlmaLinux's and Rocky Linux's provide redhat-release, not that): there the rpm
        # recommends bubblewrap, which dnf installs where a repository carries it. Every other system keeps it
        # required, the Server's image too, which installs no recommended package.
        with tempfile.TemporaryDirectory(prefix='native-rpm-bwrap-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            rpms = [path for path in products(paths) if path.suffix == '.rpm']
            self.assertTrue(rpms)
            for path in rpms:
                data = path.read_bytes()
                _, signature_end = packages._parse_rpm_header(data, 96)
                tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
                # RPMTAG_REQUIRENAME 1049, RPMTAG_RECOMMENDNAME 5046
                self.assertIn('(bubblewrap or config(redhat-release))', tags.get(1049, []), path.name)
                self.assertNotIn('bubblewrap', tags.get(1049, []), f'{path.name}: RHEL 10 UBI cannot resolve it')
                self.assertEqual(
                    sorted(tags.get(5046, [])),
                    ['(olivares-documents unless olivares-appliance-base)', 'bubblewrap', 'htop'],
                    path.name,
                )

    def test_rpm_restores_a_replaced_packages_service_state_in_posttrans(self) -> None:
        # "dnf swap" runs the replaced package's %preun after this package's %post; the %posttrans
        # (RPMTAG_POSTTRANS 1152, run by RPMTAG_POSTTRANSPROG 1154) restores the service once the erase is done.
        # The deb and the apk have no such step and need none.
        script = (ROOT / 'packaging/nfpm/rpm-posttrans.sh').read_text()
        with tempfile.TemporaryDirectory(prefix='native-rpm-posttrans-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            rpms = [path for path in products(paths) if path.suffix == '.rpm']
            self.assertEqual(len(rpms), 2)
            for path in rpms:
                data = path.read_bytes()
                _, signature_end = packages._parse_rpm_header(data, 96)
                tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
                self.assertEqual(str(tags.get(1152, '')).strip(), script.strip(), f'{path.name}: %posttrans is not rpm-posttrans.sh')
                prog = tags.get(1154, '')
                self.assertEqual(prog if isinstance(prog, str) else ' '.join(prog), '/bin/sh', f'{path.name}: %posttrans interpreter')

    def test_the_release_lists_the_products_policy_package_beside_it(self) -> None:
        # The rpm requires olivares-selinux on a host with the targeted policy, so the release carries that package:
        # built from appliance/selinux/olivares-selinux.spec in the pinned almalinux:10 builder, named for the
        # release and listed in the signed checksums with the other native assets.
        with tempfile.TemporaryDirectory(prefix='native-policy-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            policy = dist / 'olivares-selinux_1.11.0_linux_noarch.rpm'
            self.assertEqual(len(paths), 12)
            self.assertIn(policy, paths)
            self.assertEqual(packages.read_checksum_rows(dist / 'checksums.txt').get(policy.name), packages.digest_file(policy))
            for arch in ('amd64', 'arm64'):
                for fmt in ('deb', 'rpm'):
                    doc_pkg = dist / f'olivares-documents_1.11.0_linux_{arch}.{fmt}'
                    self.assertIn(doc_pkg, paths)
                    self.assertEqual(
                        packages.read_checksum_rows(dist / 'checksums.txt').get(doc_pkg.name),
                        packages.digest_file(doc_pkg),
                    )

    def test_a_release_without_documents_package_is_refused(self) -> None:
        with tempfile.TemporaryDirectory(prefix='native-docs-missing-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist, documents=False)
            before = (dist / 'checksums.txt').read_bytes()
            with self.assertRaisesRegex(ValueError, 'olivares-documents'):
                builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            self.assertEqual((dist / 'checksums.txt').read_bytes(), before, 'a refused build changes no checksum')

    def test_a_release_without_the_policy_package_or_with_another_is_refused(self) -> None:
        for label, name in (('absent', None), ('another package', 'olivares-appliance-selinux')):
            with self.subTest(label), tempfile.TemporaryDirectory(prefix='native-policy-', dir=os.environ.get('TMPDIR')) as tmp:
                dist = Path(tmp)
                release_fixture(dist, policy=False)
                if name:
                    policy_package(dist, name=name)
                before = (dist / 'checksums.txt').read_bytes()
                with self.assertRaisesRegex(ValueError, 'olivares-selinux'):
                    builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
                self.assertEqual((dist / 'checksums.txt').read_bytes(), before, 'a refused build changes no checksum')

    def test_rpm_requires_the_selinux_module_on_a_selinux_host(self) -> None:
        # On AlmaLinux with SELinux enforcing, the engine, its session helpers and a person's tools
        # ran as unconfined_service_t and /usr/bin/olivares was bin_t: the rpm shipped no policy.
        # On a host with the targeted policy the rpm pulls the product's policy module package
        # (olivares-selinux: the engine, sessions, terminal, tools and data, nothing of the host).
        with tempfile.TemporaryDirectory(prefix='native-rpm-selinux-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            rpms = [path for path in products(paths) if path.suffix == '.rpm']
            self.assertTrue(rpms)
            for path in rpms:
                data = path.read_bytes()
                _, signature_end = packages._parse_rpm_header(data, 96)
                tags, _ = packages._parse_rpm_header(data, (signature_end + 7) & ~7)
                self.assertIn(policy_floor(), tags.get(1049, []),
                              f'{path.name}: no policy module of its own build on a SELinux host')

    def test_deb_ships_engine_userns_profile_only(self) -> None:
        profile_path = '/usr/share/olivares/apparmor/usr.bin.olivares'
        with tempfile.TemporaryDirectory(prefix='native-apparmor-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            for path in products(paths):
                if path.suffix == '.deb':
                    extracted = dist / path.stem
                    subprocess.run(['dpkg-deb', '-x', str(path), str(extracted)], check=True)
                    profile = extracted / profile_path.lstrip('/')
                    self.assertTrue(profile.is_file(), f'{path.name}: missing engine userns profile')
                    self.assertEqual(profile.read_bytes(), (ROOT / 'packaging/apparmor/olivares-engine.conf').read_bytes())
                    self.assertEqual(payload_mode_owner(path, profile_path), (0o644, 'root'))
                    control = dist / (path.stem + '-control')
                    subprocess.run(['dpkg-deb', '-e', str(path), str(control)], check=True)
                    conffiles = control / 'conffiles'
                    self.assertNotIn(profile_path, conffiles.read_text() if conffiles.exists() else '')
                elif path.suffix == '.rpm':
                    with self.assertRaises(ValueError):
                        payload_mode_owner(path, profile_path)
                elif path.suffix == '.apk':
                    with tarfile.open(path, 'r:gz', ignore_zeros=True) as bundle:
                        self.assertNotIn(profile_path.lstrip('/'), bundle.getnames())
                else:
                    with arch_tar(path) as bundle:
                        self.assertNotIn(profile_path.lstrip('/'), bundle.getnames())

    def test_packages_render_systemd_from_template(self) -> None:
        with tempfile.TemporaryDirectory(prefix='native-unit-', dir=os.environ.get('TMPDIR')) as tmp:
            project = Path(tmp)
            # Deliberately leave the checked-in package copy stale. The release
            # builder must use the template, not silently ship that stale copy.
            shutil.copytree(ROOT / 'packaging', project / 'packaging')
            for name in ('LICENSE', 'NOTICE', 'LICENSING.md', 'DISCLAIMER.md', 'LICENSES'):
                (project / name).symlink_to(ROOT / name)
            # The renderer resolves its root from its own location.
            (project / 'scripts').mkdir()
            for name in ('ensure-nfpm.sh', 'render-package-systemd.sh'):
                shutil.copyfile(ROOT / 'scripts' / name, project / 'scripts' / name)
            # A stale local build at the root must never reach a package: every
            # copy of the engine comes from that architecture's release archive.
            (project / 'bin').mkdir()
            (project / 'bin/olivares').write_bytes(b'stale local build\n')
            template = project / 'packaging/service/systemd.service'
            template.write_text(template.read_text().replace('RestartSec=5s', 'RestartSec=7s'))
            expected = subprocess.check_output(['sh', str(project / 'scripts/render-package-systemd.sh')])
            dist = project / 'dist'
            dist.mkdir()
            release_fixture(dist)
            builder.build(project, dist, '1.11.0', 1790812800,
                          project / 'packaging/nfpm/packages.json', False)
            for arch in ('amd64', 'arm64'):
                extracted = project / arch
                subprocess.run(['dpkg-deb', '-x', str(dist / f'olivares_1.11.0_linux_{arch}.deb'),
                                str(extracted)], check=True)
                installed = extracted / 'usr/lib/systemd/system/olivares.service'
                self.assertEqual(installed.read_bytes(), expected)
                self.assertEqual(installed.stat().st_mode & 0o777, 0o644)
                self.assertEqual((extracted / 'usr/share/doc/olivares/NOTICE').read_bytes(),
                                 b'Generated dependency attribution\n')
                # The container hook is a second copy of the engine kept for the SELinux
                # policy's own label. Only the rpm ships it: a copy in every package doubled
                # the deb, the apk and the Arch package.
                hook = '/usr/libexec/olivares-container-hook'
                self.assertFalse((extracted / hook.lstrip('/')).exists())
                self.assertEqual(payload_mode_owner(dist / f'olivares_1.11.0_linux_{arch}.rpm', hook), (0o755, 'root'))
                if arch == 'amd64':  # the Arch package is built for amd64 only
                    with arch_tar(dist / 'olivares_1.11.0_linux_amd64.pkg.tar.zst') as bundle:
                        self.assertNotIn(hook.lstrip('/'), bundle.getnames())
            self.assertIn(b'RestartSec=5s', (project / 'packaging/systemd/olivares.service').read_bytes())
            before = {path.name: packages.digest_file(path) for path in dist.iterdir()}
            template.write_text(template.read_text() + '@UNRENDERED@\n')
            with self.assertRaises(subprocess.CalledProcessError):
                builder.build(project, dist, '1.11.0', 1790812800,
                              project / 'packaging/nfpm/packages.json', False)
            self.assertEqual(before, {path.name: packages.digest_file(path) for path in dist.iterdir()})

    def test_packages_ship_the_env_file_closed_to_other_users(self) -> None:
        # The env file carries the listen, TLS and DSN flags. nFPM takes an unset mode
        # from the source (git 0644), so the payload must name 0640 itself; the
        # postinstall then gives the group to the service account.
        with tempfile.TemporaryDirectory(prefix='native-env-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            got = {path.name: payload_mode_owner(path, '/etc/olivares/olivares.env')
                   for path in products(paths) if path.suffix in ('.deb', '.rpm')}
            want = ['olivares_1.11.0_linux_amd64.deb', 'olivares_1.11.0_linux_amd64.rpm',
                    'olivares_1.11.0_linux_arm64.deb', 'olivares_1.11.0_linux_arm64.rpm']
            self.maxDiff = None
            self.assertEqual(got, {name: (0o640, 'root') for name in want})
            # The Arch package carries the example only: nFPM's .MTREE records no owner, so pacman -Qkk, the check
            # its install message names, would compare a packaged env file with root:root while the scriptlet gives
            # it to the olivares group, whose id differs on every machine. Its post_install makes the file.
            arch = [path for path in products(paths) if path.name.endswith('.pkg.tar.zst')]
            self.assertEqual([path.name for path in arch], ['olivares_1.11.0_linux_amd64.pkg.tar.zst'])
            with arch_tar(arch[0]) as bundle:
                names = set(bundle.getnames())
            self.assertNotIn('etc/olivares/olivares.env', names)
            self.assertIn('usr/share/olivares/olivares.env.example', names)

    def test_deb_and_rpm_declare_the_owners_their_postinstall_gives(self) -> None:
        # The install message offers `sudo rpm -Vf /usr/bin/olivares` (and `sudo dpkg --verify olivares`) as the check
        # of the installed files. rpm compares each file with what the package declares, and postinstall.sh gives
        # the data directory to the service account (olivares:olivares 0750) and the env file to its group
        # (root:olivares 0640): declared root:root, every clean install was reported as altered and the check
        # exited 1. preinstall.sh creates the accounts before the files are unpacked, so the owners apply.
        with tempfile.TemporaryDirectory(prefix='native-owner-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            declared = {'/etc/olivares/olivares.env': (0o640, 'root', 'olivares'),
                        '/var/lib/olivares': (0o750, 'olivares', 'olivares')}
            got = {(path.name, name): payload_mode_owner_group(path, name)
                   for path in products(paths) if path.suffix in ('.deb', '.rpm') for name in declared}
            want = {(f'olivares_1.11.0_linux_{arch}.{fmt}', name): owner
                    for arch in ('amd64', 'arm64') for fmt in ('deb', 'rpm') for name, owner in declared.items()}
            self.maxDiff = None
            self.assertEqual(got, want)
        postinstall = (ROOT / 'packaging/nfpm/postinstall.sh').read_text(encoding='utf-8')
        for line in ('chmod 0750 /var/lib/olivares', 'chown "$olivares_uid:$olivares_gid" /var/lib/olivares',
                     'chown "root:$olivares_gid" /etc/olivares/olivares.env'):
            self.assertIn(line, postinstall, 'the declared owners must be the ones postinstall.sh gives')

    def test_the_ci_candidate_is_the_release_package_but_for_its_version(self) -> None:
        # pr-ci installs a candidate built in the check. Built apart from the release, it once lost the
        # deb's preinst, which creates the service account before dpkg unpacks /var/lib/olivares/public:
        # that directory came out root's, and the candidate's engine failed at every start while the
        # release package started. Both now come from package_config; this holds them equal in
        # scriptlets, dependencies, file list, owners and modes.
        epoch = 1790812800
        with tempfile.TemporaryDirectory(prefix='native-ci-candidate-', dir=os.environ.get('TMPDIR')) as tmp:
            dist, out = Path(tmp) / 'dist', Path(tmp) / 'ci'
            dist.mkdir()
            release_fixture(dist)
            released = builder.build(ROOT, dist, '1.11.0', epoch, ROOT / 'packaging/nfpm/packages.json', False)
            engine = Path(tmp) / 'olivares'
            engine.write_bytes(FIXTURE_ENGINE)
            engine.chmod(0o755)
            candidate = builder.build_ci_candidate(ROOT, engine, '1.11.0~ci.7', epoch,
                                                   ROOT / 'packaging/nfpm/packages.json', out)
            arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}[platform.machine()]
            self.maxDiff = None
            for fmt in ('deb', 'rpm'):
                release_path = next(p for p in released if p.name == f'olivares_1.11.0_linux_{arch}.{fmt}')
                candidate_path = next(p for p in candidate if p.name == f'candidate.{fmt}')
                with self.subTest(fmt=fmt):
                    self.assertEqual(package_shape(candidate_path), package_shape(release_path))

    def test_the_package_shape_reads_where_a_link_points(self) -> None:
        # No package ships a link today. The day one does, the candidate comparison must hold the link's target, not
        # only its mode and owner: two packages that differ only in where a link points differ, and two built alike
        # are equal.
        nfpm = nfpm_binary()
        with tempfile.TemporaryDirectory(prefix='native-link-', dir=os.environ.get('TMPDIR')) as tmp:
            def build(fmt, tag, target):
                config = Path(tmp) / f'{tag}.json'
                config.write_text(json.dumps({'name': 'link-fixture', 'arch': 'amd64', 'platform': 'linux', 'version': '1.0.0',
                                              'maintainer': 'Olivares AI <fixture@example.org>', 'description': 'fixture',
                                              'license': 'AGPL-3.0-only', 'contents': [
                                                  {'src': target, 'dst': '/usr/bin/olivares-link', 'type': 'symlink'}]}))
                package = Path(tmp) / f'{tag}.{fmt}'
                subprocess.run([nfpm, 'package', '--config', str(config), '--packager', fmt, '--target', str(package)],
                               check=True, capture_output=True)
                return package_shape(package)
            for fmt in ('deb', 'rpm'):
                with self.subTest(fmt=fmt):
                    one, alike, other = (build(fmt, f'{fmt}-{tag}', target)
                                         for tag, target in (('one', '/usr/bin/a'), ('alike', '/usr/bin/a'), ('other', '/usr/bin/b')))
                    link = next(name for name in one['files'] if name.lstrip('.') == '/usr/bin/olivares-link')
                    self.assertIn('/usr/bin/a', one['files'][link])
                    self.assertEqual(one, alike)
                    self.assertNotEqual(one, other)

    def test_deb_and_rpm_ship_the_host_firewall_definitions(self) -> None:
        # A default RHEL/AlmaLinux server runs firewalld, and an Ubuntu one may run ufw: the console is reached from
        # other machines only once IT opens its ports. The packages declare them (firewalld's olivares service, ufw's
        # «Olivares AI» application profile) and open nothing themselves.
        with tempfile.TemporaryDirectory(prefix='native-fw-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            got = {}
            for path in paths:
                # The product's packages declare the ports; the policy package beside them (olivares-selinux) does not.
                if path.suffix not in ('.deb', '.rpm') or not path.name.startswith('olivares_'):
                    continue
                got[(path.name, 'firewalld')] = payload_mode_owner(path, '/usr/lib/firewalld/services/olivares.xml')
                if path.suffix == '.deb':
                    got[(path.name, 'ufw')] = payload_mode_owner(path, '/etc/ufw/applications.d/olivares')
            want = {}
            for name in ('olivares_1.11.0_linux_amd64.deb', 'olivares_1.11.0_linux_amd64.rpm',
                         'olivares_1.11.0_linux_arm64.deb', 'olivares_1.11.0_linux_arm64.rpm'):
                want[(name, 'firewalld')] = (0o644, 'root')
                if name.endswith('.deb'):
                    want[(name, 'ufw')] = (0o644, 'root')
            self.maxDiff = None
            self.assertEqual(got, want)

    def test_the_firewall_definitions_are_exactly_the_engine_listeners(self) -> None:
        import configparser
        import xml.etree.ElementTree as ET
        binds = (ROOT / 'cmd/olivares/binddefaults.go').read_text()
        listeners = sorted(re.findall(r'default(?:HTTP|GRPC)Listen\s*=\s*":(\d+)"', binds))
        self.assertEqual(len(listeners), 2, binds)
        service = ET.parse(ROOT / 'packaging/firewalld/olivares.xml').getroot()
        self.assertEqual(service.tag, 'service')
        self.assertEqual(sorted((p.get('port'), p.get('protocol')) for p in service.iter('port')),
                         [(port, 'tcp') for port in listeners])
        # The bytes olivares-appliance-base shipped at this path up to 1.0-rc.1: an rpm transaction that upgrades only one
        # of the two packages on a Server then finds the same file in both, which rpm shares instead of refusing as a
        # conflict, and the file never goes missing while the base package lets it go.
        import hashlib
        self.assertEqual(hashlib.sha256((ROOT / 'packaging/firewalld/olivares.xml').read_bytes()).hexdigest(),
                         'af9afe3e520dd4e4cf4cefc83a4acdf18146ae83ea7cf08d06cd55aed30a51bc')
        profile = configparser.ConfigParser(interpolation=None)
        profile.read(ROOT / 'packaging/ufw/olivares')
        self.assertEqual(profile.sections(), ['Olivares AI'])
        self.assertEqual(profile['Olivares AI']['ports'], '%s/tcp' % ','.join(listeners))

    def test_deb_rpm_apk_ship_man_pages_and_completions(self) -> None:
        with tempfile.TemporaryDirectory(prefix='native-docs-', dir=os.environ.get('TMPDIR')) as tmp:
            dist = Path(tmp)
            release_fixture(dist)
            paths = builder.build(ROOT, dist, '1.11.0', 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
            for path in products(paths):
                if path.suffix == '.deb':
                    extracted = dist / path.stem
                    subprocess.run(['dpkg-deb', '-x', str(path), str(extracted)], check=True)
                    for name in DOCS + (ZSH['.deb'],):
                        self.assertEqual(payload_mode_owner(path, name), (0o644, 'root'), f'{path.name}: {name}')
                    self.assertEqual(gzip.decompress((extracted / DOCS[0].lstrip('/')).read_bytes()), b'.TH "OLIVARES" "1"\n')
                    self.assertEqual((extracted / DOCS[2].lstrip('/')).read_bytes(), b'# olivares bash completion\n')
                elif path.suffix == '.rpm':
                    for name in DOCS + (ZSH['.rpm'],):
                        self.assertEqual(payload_mode_owner(path, name), (0o644, 'root'), f'{path.name}: {name}')
                elif path.suffix == '.apk':
                    with tarfile.open(path, 'r:gz', ignore_zeros=True) as bundle:
                        names = set(bundle.getnames())
                    for name in DOCS + (ZSH['.apk'],):
                        self.assertIn(name.lstrip('/'), names, path.name)

    def test_producer_shapes_and_historical_zero(self):
        for version in VERSIONS:
            self.assertTrue(builder.valid_version(version, False), version)
        for version in ('1.0', '26.10.2', 'v1.0.0', '1.0.0-rc.1', '1.0.0.0'):
            self.assertFalse(builder.valid_version(version, False), version)

    # A release candidate is MAJOR.MINOR-rc.N (owner of the release, 2026-11-17 08:10Z): N from 1, no leading zero.
    # Only the candidate build admits it; a release never does (above).
    def test_candidate_shapes(self):
        for version in ('1.0.0-rc.1', '1.0.0-rc.2', '1.0.0-rc.10', '2.1.0-rc.3') + VERSIONS:
            self.assertTrue(builder.valid_version(version, False, candidate=True), version)
        for version in ('1.0.0-rc.0', '1.0.0-rc.01', '1.0.0-rc1', '1.0-rc.1', '1.0.0-RC.1', '1.0.0-rc.1-SNAPSHOT-abc1234', 'v1.0.0-rc.1'):
            self.assertFalse(builder.valid_version(version, False, candidate=True), version)

    def test_the_build_stamp_admits_a_candidate_of_the_release_version_only(self):
        canon = builder_canon()
        for version, code in ((canon, 0), (f'{canon}-rc.1', 0), (f'{canon}-rc.12', 0), (f'{canon}-rc.0', 2),
                              (f'{canon}-rc.01', 2), (f'{canon}-rc1', 2), (f'{canon}.0-rc.1', 2), ('9.9.0-rc.1', 2)):
            with self.subTest(version=version):
                got = subprocess.run(['sh', str(ROOT / 'scripts/build-ldflags.sh'), '--check-version', version],
                                     capture_output=True, text=True).returncode
                self.assertEqual(got, code)

    def test_candidate_package_versions_sort_before_their_release(self):
        # The packages of candidate N carry MAJOR.MINOR~rc.N: N < N+1 < the release, in dpkg and RPM.
        for left, right in (('1.0.0~rc.1', '1.0.0~rc.2'), ('1.0.0~rc.9', '1.0.0~rc.10'), ('1.0.0~rc.10', '1.0.0')):
            subprocess.run(['dpkg', '--compare-versions', left, 'lt', right], check=True)
            if shutil.which('rpm'):
                result = subprocess.check_output(['rpm', '--eval', f'%{{lua:print(rpm.vercmp("{left}", "{right}"))}}'], text=True)
                self.assertLess(int(result.strip()), 0)

    def test_native_upgrade_order(self):
        for left, right in zip(VERSIONS, VERSIONS[1:]):
            self.assertLess(numeric_segments(left), numeric_segments(right))
            subprocess.run(['dpkg', '--compare-versions', left, 'lt', right], check=True)
            if shutil.which('rpm'):
                result = subprocess.check_output(['rpm', '--eval', f'%{{lua:print(rpm.vercmp("{left}", "{right}"))}}'], text=True)
                self.assertLess(int(result.strip()), 0)
            if shutil.which('apk'):
                self.assertEqual(subprocess.check_output(['apk', 'version', '-t', left, right], text=True).strip(), '<')
        print('native comparators: dpkg real; RPM/APK real when installed, otherwise documented numeric-token domain')

    def test_real_candidate_packages_carry_their_rc(self):
        with tempfile.TemporaryDirectory(prefix='native-candidate-', dir=os.environ.get('TMPDIR')) as tmp:
            project, goreleaser, nfpm = native_fixture(Path(tmp))
            debs = {}
            for version in ('1.0.0-rc.1', '1.0.0-rc.2'):
                dist = goreleaser_snapshot(project, goreleaser, version)
                policy_package(dist, version)
                documents_packages(dist, version)
                with patch.dict(os.environ, OLIVARES_NFPM=nfpm):
                    paths = builder.build(ROOT, dist, version, 1790812800, ROOT / 'packaging/nfpm/packages.json', False,
                                          candidate=True)
                self.assertEqual(len(paths), 12)
                deb = dist / f'olivares_{version}_linux_amd64.deb'
                rpm = dist / f'olivares_{version}_linux_amd64.rpm'
                self.assertIn(deb, paths)
                self.assertIn(rpm, paths)
                field = subprocess.check_output(['dpkg-deb', '-f', str(deb), 'Version'], text=True).strip()
                self.assertEqual(field, version.replace('-rc.', '~rc.'), deb.name)
                debs[version] = field
            subprocess.run(['dpkg', '--compare-versions', debs['1.0.0-rc.1'], 'lt', debs['1.0.0-rc.2']], check=True)
            subprocess.run(['dpkg', '--compare-versions', debs['1.0.0-rc.2'], 'lt', '1.0.0'], check=True)
            print('candidate packages: 1.0.0~rc.1 < 1.0.0~rc.2 < 1.0.0, file names keep 1.0.0-rc.N')

    def test_real_two_number_package_metadata_and_reproducibility(self):
        with tempfile.TemporaryDirectory(prefix='native-version-', dir=os.environ.get('TMPDIR')) as tmp:
            project = Path(tmp)
            (project / 'go.mod').write_text('module example.invalid/nativefixture\ngo 1.26\n')
            (project / 'main.go').write_text('package main\nimport ("fmt";"os")\nvar version="dev"\nfunc main(){if len(os.Args)==3&&os.Args[1]=="__man"{_=os.WriteFile(os.Args[2]+"/olivares.1",[]byte(".TH OLIVARES 1\\n"),0o644);return};fmt.Println("olivares "+version)}\n')
            for command in (['git', 'init', '-q'], ['git', 'add', '.'],
                ['git', '-c', 'core.hooksPath=', '-c', 'commit.gpgsign=false', '-c', 'user.name=fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-q', '--no-verify', '-m', 'test: native fixture'],
                ['git', 'remote', 'add', 'origin', 'https://example.invalid/olivares/olivares.git']):
                subprocess.run(command, cwd=project, check=True)
            goreleaser = subprocess.check_output(['bash', str(ROOT / 'scripts/ensure-goreleaser.sh'), '--dest', str(project / 'tools')], text=True).strip()
            (project / 'NOTICE').write_text('Generated dependency attribution\n')
            for version in ('1.0.0', '1.1.0'):
                config = {'version': 2, 'project_name': 'olivares', 'snapshot': {'version_template': version},
                    'checksum': {'name_template': 'checksums.txt', 'algorithm': 'sha256'},
                    'builds': [{'id': 'base', 'main': '.', 'binary': 'olivares', 'env': ['CGO_ENABLED=0'],
                        'ldflags': ['-X main.version={{ .Version }}'], 'goos': ['linux'], 'goarch': ['amd64', 'arm64']}],
                    'archives': [{'ids': ['base'], 'formats': ['tar.gz'], 'files': ['NOTICE'], 'name_template': 'olivares_{{ .Version }}_{{ .Os }}_{{ .Arch }}'}]}
                (project / '.goreleaser.yaml').write_text(json.dumps(config))
                subprocess.run([goreleaser, 'check'], cwd=project, check=True)
                env = dict(os.environ, GOWORK='off', GORELEASER_CURRENT_TAG=version, GORELEASER_PREVIOUS_TAG='0.9')
                subprocess.run([goreleaser, 'release', '--snapshot', '--clean', '--parallelism', '2',
                    '--skip=before,publish,sign,sbom,docker,validate,homebrew,ko,nix,scoop,snapcraft,winget,aur,announce,notarize,chocolatey,flatpak,makeself,mcp,srpm'], cwd=project, env=env, check=True)
                dist = project / 'dist'
                policy_package(dist, version)
                documents_packages(dist, version)
                nfpm = subprocess.check_output(['bash', str(ROOT / 'scripts/ensure-nfpm.sh'), '--dest', str(project / 'tools')], text=True).strip()
                with patch.dict(os.environ, OLIVARES_NFPM=nfpm):
                    paths = builder.build(ROOT, dist, version, 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
                self.assertEqual(len(paths), 12)
                for path in paths:
                    if path.name.startswith('olivares-selinux_'):
                        continue  # the policy package keeps its own version (appliance/selinux/olivares-selinux.spec)
                    if path.name.endswith('.pkg.tar.zst'):
                        got = arch_version(path)
                    else:
                        fmt = path.suffix[1:]
                        obj = getattr(packages, 'parse_' + fmt)(path, {'source_name': path.name, 'source_path': path,
                            'format': fmt, 'asset_arch': 'arm64' if '_arm64.' in path.name else 'amd64',
                            'sha256': packages.digest_file(path), 'size': path.stat().st_size})
                        got = packages._base_version(obj)
                    self.assertEqual(got, version, path.name)
                # Six product packages, four document converter packages, and the noarch policy package.
                released = packages.load_release_packages(dist / 'checksums.txt', dist, version, inventory='community-build')
                self.assertEqual(sorted(p.source_name for p in released if p.arch == 'noarch'),
                                 [f'olivares-selinux_{version}_linux_noarch.rpm'])
                self.assertEqual(len(released), 11)
                apt_upgrade_offer(dist / f'olivares_{version}_linux_amd64.deb', version, project)
                hashes = {p.name: packages.digest_file(p) for p in paths}
                with patch.dict(os.environ, OLIVARES_NFPM=nfpm):
                    repeated = builder.build(ROOT, dist, version, 1790812800, ROOT / 'packaging/nfpm/packages.json', False)
                self.assertEqual(hashes, {p.name: packages.digest_file(p) for p in repeated})
                print(f'{version}: all seven native metadata values exact and the policy package listed; strict repository reader accepts seven; reproducible bytes')
                for left in ('0.9', '0.99'):
                    subprocess.run(['dpkg', '--compare-versions', left, 'lt', version], check=True)


class IsolatedAptFixture(unittest.TestCase):
    def test_installed_dependencies_are_installed_and_new_ones_offered(self):
        # 2026-11-19, in review: the installed release (0.9) depended on apparmor; git came with ed562565. The fixture
        # installs only the installed release's dependencies and offers git in the repository, as the archive does.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / 'pkg'
            (root / 'DEBIAN').mkdir(parents=True)
            (root / 'DEBIAN' / 'control').write_text(
                'Package: olivares\nVersion: 1.0\nArchitecture: amd64\nMaintainer: Olivares AI <dev@example.invalid>\n'
                'Depends: apparmor, git (>= 1:2.0) | git-core\nDescription: fixture\n')
            deb = Path(tmp) / 'olivares.deb'
            subprocess.run(['dpkg-deb', '--root-owner-group', '-b', str(root), str(deb)], check=True, capture_output=True)
            state = Path(tmp) / 'state'
            state.mkdir()
            installed, offered = dependency_fixture(deb, state)
        self.assertEqual([l for l in installed.splitlines() if l.startswith('Package: ')], ['Package: apparmor'])
        self.assertIn('Package: git\n', offered)
        self.assertIn('Version: 1:2.0\n', offered)

    def test_the_documented_upgrade_is_one_command_that_takes_new_dependencies(self):
        # `apt-get upgrade` keeps back a release that brings a new dependency; every page gives the same command.
        args = documented_apt_upgrade()
        self.assertEqual(args, ['install', '--only-upgrade', 'olivares'])
        guide = (ROOT / 'docs/UPGRADE-AND-ROLLBACK.md').read_text(encoding='utf-8')
        self.assertIn('sudo apt-get install --only-upgrade olivares', guide)


if __name__ == '__main__':
    unittest.main(verbosity=2)
