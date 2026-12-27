#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Package the GoReleaser archives with their exact, unnormalized release version, beside the product's SELinux policy
package (olivares-selinux_VERSION_linux_noarch.rpm, which the rpm requires on a host with the targeted policy)."""
from __future__ import annotations
import argparse
import copy
import datetime
import gzip
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import tarfile
import tempfile

from package_repository_lib import read_checksum_rows, digest_file, regular_file, parse_deb, _parse_rpm_header, INTERNAL_ARCHES


def policy_package_name(version: str) -> str:
    return f'olivares-selinux_{version}_linux_noarch.rpm'


def documents_package_names(version: str) -> list[str]:
    return [
        f'olivares-documents_{version}_linux_{arch}.{fmt}'
        for arch in ('amd64', 'arm64')
        for fmt in ('deb', 'rpm')
    ]


def check_documents_package(path: Path, arch: str, fmt: str) -> None:
    """The offline document converter package: a regular deb or rpm whose header names olivares-documents for arch."""
    regular_file(path, 'documents package')
    want_arch = INTERNAL_ARCHES[fmt][arch]
    if fmt == 'deb':
        pkg = parse_deb(
            path,
            {
                'source_name': path.name,
                'source_path': path,
                'format': 'deb',
                'asset_arch': arch,
                'sha256': '',
                'size': path.stat().st_size,
            },
        )
        if (pkg.name, pkg.arch) != ('olivares-documents', want_arch):
            raise ValueError(f'{path.name} must be olivares-documents {want_arch}, not {pkg.name} {pkg.arch}')
        return
    data = path.read_bytes()
    try:
        _, signature_end = _parse_rpm_header(data, 96)
        tags, _ = _parse_rpm_header(data, (signature_end + 7) & ~7)
    except Exception as exc:
        raise ValueError(f'{path.name} is not an rpm: {exc}') from None
    if (tags.get(1000), tags.get(1022)) != ('olivares-documents', want_arch):
        raise ValueError(f'{path.name} must be olivares-documents {want_arch}, not {tags.get(1000)} {tags.get(1022)}')


def check_policy_package(path: Path) -> None:
    """The product's policy package: a regular noarch rpm whose header names olivares-selinux."""
    regular_file(path, 'policy package')
    data = path.read_bytes()
    try:
        _, signature_end = _parse_rpm_header(data, 96)
        tags, _ = _parse_rpm_header(data, (signature_end + 7) & ~7)
    except Exception as exc:  # the parser's ContractError and a truncated file alike
        raise ValueError(f'{path.name} is not an rpm: {exc}') from None
    if (tags.get(1000), tags.get(1022)) != ('olivares-selinux', 'noarch'):
        raise ValueError(f'{path.name} must be the noarch olivares-selinux package, not {tags.get(1000)} {tags.get(1022)}')


def valid_version(version: str, snapshot: bool, candidate: bool = False) -> bool:
    # Rehearsal drafts keep the bare version; local GoReleaser snapshots may
    # carry a commit suffix. Production never admits that suffix. A release
    # candidate (scripts/release/candidate.sh) may carry -rc.N, N from 1.
    shape = r"(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-SNAPSHOT-[A-Za-z0-9]+)?" if snapshot else r"(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)"
    if candidate:
        shape = r"(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-rc\.[1-9][0-9]*)?"
    return bool(re.fullmatch(shape, version))


# Debian's zsh reads vendor-completions; Fedora/RHEL and Alpine read site-functions.
COMPLETIONS = (('bash', None, '/usr/share/bash-completion/completions/olivares'),
               ('fish', None, '/usr/share/fish/vendor_completions.d/olivares.fish'),
               ('zsh', 'deb', '/usr/share/zsh/vendor-completions/_olivares'),
               ('zsh', 'rpm', '/usr/share/zsh/site-functions/_olivares'),
               ('zsh', 'apk', '/usr/share/zsh/site-functions/_olivares'))


def documentation(engine: Path, stage: Path, epoch: int, stamp: str) -> list[dict]:
    """Man pages and completions written by the release binary itself, as nFPM contents."""
    env = dict(os.environ, SOURCE_DATE_EPOCH=str(epoch))
    man = stage / 'man'
    man.mkdir()
    subprocess.run([str(engine), '__man', str(man)], env=env, check=True)
    if not (man / 'olivares.1').is_file():
        raise ValueError('the release binary wrote no olivares.1 man page')
    contents = []
    for page in sorted(man.glob('*.1')):
        packed = man / (page.name + '.gz')
        packed.write_bytes(gzip.compress(page.read_bytes(), mtime=0))
        contents.append({'src': str(packed), 'dst': f'/usr/share/man/man1/{packed.name}'})
    for shell, packager, dst in COMPLETIONS:
        script = stage / f'completion.{shell}'
        script.write_bytes(subprocess.check_output([str(engine), 'completion', shell], env=env))
        if script.stat().st_size == 0:
            raise ValueError(f'the release binary wrote an empty {shell} completion')
        contents.append({'src': str(script), 'dst': dst, **({'packager': packager} if packager else {})})
    for content in contents:
        content['file_info'] = {'mode': 0o644, 'mtime': stamp}
    return contents


def package_config(spec: dict, arch: str, version: str, prerelease: str, stamp: str, binary: Path, notice: Path,
                   unit: Path, docs: list[dict]) -> dict:
    """The nFPM configuration of one recipe of packages.json for one architecture: the recipe whole (its
    per-format overrides carry the scriptlets and dependencies), with the built binary, NOTICE and systemd unit."""
    config = copy.deepcopy(spec)
    config['name'] = config.pop('package_name')
    bindir = config.pop('bindir', '/usr/bin')
    for key in ('id', 'ids', 'formats'):
        config.pop(key, None)
    config.update(version=version, arch=arch, platform='linux', mtime=stamp)
    if prerelease:
        config['prerelease'] = prerelease
    for content in config['contents']:
        if content.get('src') == 'NOTICE':
            content['src'] = str(notice)
        if content.get('src') == 'packaging/systemd/olivares.service':
            content['src'] = str(unit)
        if content.get('src') == 'bin/olivares':
            content['src'] = str(binary)
    config['contents'].append({'src': str(binary), 'dst': f'{bindir}/olivares',
                               'file_info': {'mode': 0o755, 'mtime': stamp}})
    if spec['formats'] == ['deb', 'rpm', 'apk']:
        config['contents'].extend(docs)
    return config


def build_ci_candidate(root: Path, binary: Path, version: str, epoch: int, recipe: Path, out: Path) -> list[Path]:
    """The deb and rpm a CI check installs: the release's olivares-nfpm recipe through package_config, as build()
    makes them, from a binary built on this host (amd64 or arm64) and the source tree's NOTICE. Written as
    candidate.deb and candidate.rpm in out."""
    if not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+~ci\.[0-9]+', version):
        raise ValueError('a CI candidate version is MAJOR.MINOR.PATCH~ci.RUN')
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if arch is None:
        raise ValueError('build the CI candidate on a linux amd64 or arm64 host')
    regular_file(binary, 'candidate binary')
    stamp = datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).isoformat().replace('+00:00', 'Z')
    spec = next(s for s in json.loads(recipe.read_text())['nfpms'] if s['id'] == 'olivares-nfpm')
    nfpm = subprocess.run(['bash', str(root / 'scripts/ensure-nfpm.sh'), '--dest',
        os.environ.get('OLIVARES_NFPM_DIR', str(Path(os.environ.get('XDG_CACHE_HOME', str(Path.home() / '.cache'))) / 'olivares/nfpm'))],
        check=True, text=True, stdout=subprocess.PIPE).stdout.strip()
    out.mkdir(parents=True, exist_ok=True)
    outputs = []
    with tempfile.TemporaryDirectory(prefix='ci-candidate-', dir=out) as temporary:
        stage = Path(temporary)
        unit = stage / 'olivares.service'
        unit.write_bytes(subprocess.check_output(['sh', str(root / 'scripts/render-package-systemd.sh')]))
        unit.chmod(0o644)
        docs = documentation(binary.resolve(), stage, epoch, stamp)
        config = package_config(spec, arch, version, '', stamp, binary.resolve(), root / 'NOTICE', unit, docs)
        config_file = stage / 'config.json'
        config_file.write_text(json.dumps(config, indent=2) + '\n')
        for fmt in ('deb', 'rpm'):
            path = out / f'candidate.{fmt}'
            subprocess.run([nfpm, 'package', '--config', str(config_file), '--packager', fmt, '--target', str(path)],
                           cwd=root, check=True)
            regular_file(path, 'CI candidate package')
            outputs.append(path)
    return outputs


def build(root: Path, dist: Path, version: str, epoch: int, recipe: Path, snapshot: bool,
          candidate: bool = False) -> list[Path]:
    if not valid_version(version, snapshot, candidate):
        raise ValueError('version must be MAJOR.MINOR.PATCH (or its build snapshot, or a candidate MAJOR.MINOR.PATCH-rc.N)')
    # The package version of candidate N is MAJOR.MINOR~rc.N (nFPM's prerelease), which every packager sorts
    # before MAJOR.MINOR; the file names keep the build's own spelling, MAJOR.MINOR-rc.N.
    core, _, rc = version.partition('-rc.')
    if epoch < 0:
        raise ValueError('source date epoch must be nonnegative')
    stamp = datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).isoformat().replace('+00:00', 'Z')
    specs = json.loads(recipe.read_text())['nfpms']
    if len(specs) != 2 or any(s.get('version_schema') != 'none' for s in specs):
        raise ValueError('the two native payload recipes must use version_schema=none')
    checksum_file = dist / 'checksums.txt'
    rows = read_checksum_rows(checksum_file)
    policy = dist / policy_package_name(version)
    if not policy.exists():
        raise ValueError(f'{policy.name} is missing: build it with scripts/build-selinux-package.sh --dist {dist} --version {version}')
    check_policy_package(policy)
    documents_packages: list[Path] = []
    for arch in ('amd64', 'arm64'):
        for fmt in ('deb', 'rpm'):
            doc_pkg = dist / f'olivares-documents_{version}_linux_{arch}.{fmt}'
            if not doc_pkg.exists():
                raise ValueError(
                    f'{doc_pkg.name} is missing: build it with scripts/build-documents-package.py --dist {dist} --version {version}'
                )
            check_documents_package(doc_pkg, arch, fmt)
            documents_packages.append(doc_pkg)
    result = subprocess.run(['bash', str(root / 'scripts/ensure-nfpm.sh'), '--dest',
        os.environ.get('OLIVARES_NFPM_DIR', str(Path(os.environ.get('XDG_CACHE_HOME', str(Path.home() / '.cache'))) / 'olivares/nfpm'))],
        check=True, text=True, stdout=subprocess.PIPE)
    nfpm = result.stdout.strip()
    outputs: list[Path] = []
    # A private stage keeps a failed build from replacing an admitted artifact set.
    with tempfile.TemporaryDirectory(prefix='native-release-', dir=dist) as temporary:
        stage = Path(temporary)
        unit = stage / 'olivares.service'
        unit.write_bytes(subprocess.check_output(['sh', str(root / 'scripts/render-package-systemd.sh')]))
        unit.chmod(0o644)
        binaries: dict[str, Path] = {}
        notices: dict[str, Path] = {}
        for arch in ('amd64', 'arm64'):
            archive = dist / f'olivares_{version}_linux_{arch}.tar.gz'
            regular_file(archive, 'base archive')
            if rows.get(archive.name) != digest_file(archive):
                raise ValueError(f'base archive does not match checksums.txt: {archive.name}')
            with tarfile.open(archive, 'r:gz') as bundle:
                members = [m for m in bundle.getmembers() if Path(m.name).name == 'olivares']
                if len(members) != 1 or not members[0].isfile() or not members[0].mode & 0o111:
                    raise ValueError('archive must carry exactly one regular executable olivares binary')
                notice_members = [m for m in bundle.getmembers() if m.name == 'NOTICE']
                if len(notice_members) != 1 or not notice_members[0].isfile() or notice_members[0].size == 0:
                    raise ValueError('archive must carry exactly one nonempty regular NOTICE')
                notice = stage / f'NOTICE-{arch}'
                with bundle.extractfile(notice_members[0]) as source, notice.open('wb') as target:
                    shutil.copyfileobj(source, target)
                notices[arch] = notice
                binary = stage / f'olivares-{arch}'
                with bundle.extractfile(members[0]) as source, binary.open('wb') as target:
                    shutil.copyfileobj(source, target)
                binary.chmod(0o755)
                os.utime(binary, (epoch, epoch))
                binaries[arch] = binary
        # Pages and completions do not depend on the architecture: the binary this host runs writes them.
        host = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
        if host is None:
            raise ValueError('package on a linux amd64 or arm64 host: it runs the release binary for the man pages')
        docs = documentation(binaries[host], stage, epoch, stamp)
        for spec in specs:
            formats = spec['formats']
            if formats not in (['deb', 'rpm', 'apk'], ['archlinux']):
                raise ValueError('native format inventory differs from the seven-asset contract')
            arches = ('amd64',) if formats == ['archlinux'] else ('amd64', 'arm64')
            for arch in arches:
                config = package_config(spec, arch, core if rc else version, f'rc.{rc}' if rc else '', stamp,
                                        binaries[arch], notices[arch], unit, docs)
                config_file = stage / f'config-{arch}.json'
                config_file.write_text(json.dumps(config, indent=2) + '\n')
                for fmt in formats:
                    ext = 'pkg.tar.zst' if fmt == 'archlinux' else fmt
                    path = stage / f'olivares_{version}_linux_{arch}.{ext}'
                    subprocess.run([nfpm, 'package', '--config', str(config_file), '--packager', fmt,
                                    '--target', str(path)], cwd=root, check=True)
                    regular_file(path, 'native package')
                    if path.stat().st_size == 0:
                        raise ValueError('nFPM produced an empty package')
                    outputs.append(path)
        if len(outputs) != 7:
            raise ValueError('native package inventory must have exactly seven assets')
        additions = {path.name: digest_file(path) for path in outputs}
        additions[policy.name] = digest_file(policy)
        for doc_pkg in documents_packages:
            additions[doc_pkg.name] = digest_file(doc_pkg)
        updated = dict(rows, **additions)
        for path in outputs:
            os.replace(path, dist / path.name)
        next_checksums = stage / 'checksums.next'
        next_checksums.write_text(''.join(f'{digest}  {name}\n' for name, digest in sorted(updated.items())))
        os.replace(next_checksums, checksum_file)
    return [dist / path.name for path in outputs] + [policy] + documents_packages


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--version', required=True)
    parser.add_argument('--dist', type=Path, required=True)
    parser.add_argument('--root', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--recipe', type=Path)
    parser.add_argument('--source-date-epoch', type=int)
    parser.add_argument('--snapshot', action='store_true')
    parser.add_argument('--candidate', action='store_true', help='a release candidate: admits MAJOR.MINOR.PATCH-rc.N')
    parser.add_argument('--ci-binary', type=Path,
                        help="a CI check's candidate: package this binary as --dist/candidate.deb and candidate.rpm "
                             '(version MAJOR.MINOR.PATCH~ci.RUN)')
    args = parser.parse_args()
    root, dist = args.root.resolve(), args.dist.resolve()
    epoch = args.source_date_epoch
    if epoch is None:
        epoch = int(subprocess.check_output(['git', 'show', '-s', '--format=%ct', 'HEAD'], cwd=root, text=True).strip())
    if args.ci_binary:
        for path in build_ci_candidate(root, args.ci_binary, args.version, epoch,
                                       args.recipe or root / 'packaging/nfpm/packages.json', dist):
            print(path.name)
        return
    if not (dist / policy_package_name(args.version)).exists():
        subprocess.run(['bash', str(root / 'scripts/build-selinux-package.sh'), '--dist', str(dist), '--version', args.version],
                       check=True, stdout=subprocess.DEVNULL)
    if any(not (dist / name).exists() for name in documents_package_names(args.version)):
        subprocess.run(
            ['python3', str(root / 'scripts/build-documents-package.py'), '--dist', str(dist),
             '--version', args.version, '--source-date-epoch', str(epoch)],
            check=True, stdout=subprocess.DEVNULL,
        )
    for path in build(root, dist, args.version, epoch, args.recipe or root / 'packaging/nfpm/packages.json', args.snapshot,
                      args.candidate):
        print(path.name)


if __name__ == '__main__':
    main()
