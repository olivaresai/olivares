#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Resolve the rpm's dependencies against each supported rpm system's own repositories.

One .rpm serves every system of the rpm and zypper routes in packaging/supported-systems.json. A capability that
only one family carries refuses the install everywhere else: 1.0.0 required shadow-utils, and 1.0.1 also libstdc++
and bare bubblewrap; openSUSE Leap 16.0 names the first two shadow and libstdc++6, RHEL 10's UBI repositories carry no
bubblewrap, and the package manager stopped with «nothing provides». This check asks
each system's package manager, in a container of the system's pinned image, to resolve the two files the install
guide installs together, olivares-selinux and olivares, in a test transaction (nothing is installed):

  rpm route     dnf install --setopt=tsflags=test --repo=…
  zypper route  zypper install --dry-run --allow-unsigned-rpm --repo …

Each system is asked with its distribution's own repositories and no other (REPOSITORIES). The images also enable a
codec repository (Fedora's and openSUSE's openh264) and, on AlmaLinux and RHEL's UBI, a builder repository; they are
left out: they carry nothing the packages need, a dependency found only there must fail, and one of them down must
not decide anything. A repository that cannot be reached, or a package manager that does not answer within
ATTEMPT_LIMIT seconds, is asked again, up to ATTEMPTS times with a pause, before the system is reported as «could not
look», with the repository and the error the package manager named. A repository id the image does not have is «could
not look» at once. The whole run stops asking at DEADLINE seconds, under the workflow step's limit, and reports every
system it did not reach as «could not look».

By default it builds the two files from this tree: the policy package with scripts/build-selinux-package.sh (the
release's own build, so its requirements are the release's), and a stand-in olivares rpm with the release's nFPM
(scripts/ensure-nfpm.sh) from packaging/nfpm/packages.json, with the release recipe's dependencies, scriptlets and
metadata and no payload. --assets DIR resolves a release's own two files instead: the policy package and olivares,
or a paid edition's package built from the same recipe (olivares-engineer, olivares-business).

  --system ID          only these listed systems (repeatable); default every rpm and zypper system of the list
  --extra ID=ROUTE=IMG also this system, not in the list (repeatable; always asked): to measure a system before it is listed
  --mutate OLD=NEW     replace the stand-in's dependency OLD with NEW (the self-test's mutants)
  --selftest           prove the check can fail: a dependency only one family names must be refused on the other

Three answers, apart in the output and the exit status:
  0  RESOLVES          every system resolves both files;
  1  DOES NOT RESOLVE  a system's package manager refused them: the system and the requirement it named are printed;
  2  COULD NOT LOOK    a system could not be asked after the retries (the repository and its error are printed), or
                       no docker, an image that cannot be pulled, a build that failed. Red too: it is not a pass.
"""
from __future__ import annotations

import argparse
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import importlib.util
import itertools
import os

ROOT = Path(__file__).resolve().parents[1]
RECIPE = ROOT / 'packaging/nfpm/packages.json'
SYSTEMS = ROOT / 'packaging/supported-systems.json'
ROUTES = ('rpm', 'zypper')
# A dependency only one family names: each mutant must be refused on the system named, which proves the check
# reads the package manager's verdict rather than its own list. Leap 16.0 has shadow and libstdc++6 (1.0.0 required
# shadow-utils, 1.0.1 also libstdc++, and zypper refused both); the RHEL family has libstdc++. (AlmaLinux 10's shadow-utils also
# provides shadow, so shadow is no mutant there: measured.)
SELFTEST = (('(shadow-utils or shadow)', 'shadow-utils', 'zypper-opensuse-leap-16'),
            ('(libstdc++ or libstdc++6)', 'libstdc++', 'zypper-opensuse-leap-16'),
            ('(libstdc++ or libstdc++6)', 'libstdc++6', 'rpm-almalinux-10'))
# What a package manager prints when it cannot resolve: the lines kept from a refusal.
PROBLEM = re.compile(r'nothing provides|problem|conflict|requires|error|cannot|failed', re.IGNORECASE)
# The distribution's own repositories of each listed system, by the id its image gives them (measured with
# `dnf repolist --enabled` / `zypper lr` in each pinned image). Left out, though the images enable them:
# fedora-cisco-openh264 and openSUSE's repo-openh264 (codecs), AlmaLinux's crb and UBI's codeready-builder (builder
# repositories): they carry nothing the packages need, and a dependency found only there must fail. A system added to
# packaging/supported-systems.json needs its line here (the unit test says so); an --extra system is asked with every
# repository its image enables.
REPOSITORIES = {
    'rpm-almalinux-10': ('baseos', 'appstream', 'extras'),
    'rpm-rocky-10': ('baseos', 'appstream', 'extras'),
    'rpm-rhel-10': ('ubi-10-for-x86_64-baseos-rpms', 'ubi-10-for-x86_64-appstream-rpms'),
    'rpm-fedora-44': ('fedora', 'updates'),
    'rpm-fedora-45': ('fedora', 'updates'),
    'zypper-opensuse-leap-16': ('openSUSE:repo-oss',),
}
# A repository or registry that does not answer is asked again: ATTEMPTS in all, PAUSE seconds apart. One attempt's
# pull and its package manager share ATTEMPT_LIMIT seconds (a resolve took 2 to 17 s and a host that never answered
# 182 s with zypper and 362 s with dnf 4, measured); past it the container is killed (KILL_LIMIT seconds for that) and
# the attempt counts as a transport failure. DEADLINE bounds one run, builds included, under the workflow step's
# timeout-minutes (40) for its two runs, the self-test and the check: a system not reached by then is «could not look».
ATTEMPTS = 3
PAUSE = 30
ATTEMPT_LIMIT = 240
KILL_LIMIT = 30
DEADLINE = 1080
# A repository id the image does not have (an image bump that renamed a repository): REPOSITORIES is wrong, and the
# package manager said nothing about the package. dnf 4 «Error: Unknown repo: 'x'» (exit 1), dnf 5 «No matching
# repositories for x» (exit 2), zypper «Repository 'x' not found by its alias, number, or URI.» (exit 3).
WRONG_REPOSITORY = re.compile(r'Unknown repo:|No matching repositories for|not found by its alias, number, or URI', re.IGNORECASE)
# What a package manager prints when it could not read a repository: not a verdict on the package.
UNREACHABLE = re.compile(r'(cannot|could not|failed to) (download|retrieve|refresh|load|synchroni[sz]e)|curl\)? error|'
                         r'problem retrieving|timed out|repository .* (is invalid|could not)|temporary failure in name resolution',
                         re.IGNORECASE)
# The repository a transport error names: dnf «for repo 'baseos'», dnf5 «for repository "fedora"», zypper «from
# 'repo-oss (16.0)'» or «Repository 'repo-oss (16.0)' is invalid».
REPOSITORY_NAMED = re.compile(r'''(?:for repo(?:sitory)?|from|[Rr]epository)\s+['"]([^'"]+)['"]''')
# The requirement a refusal names: dnf «nothing provides X needed by», zypper «nothing provides 'X' needed by».
REQUIREMENT_NAMED = re.compile(r'''nothing provides '?(.+?)'? needed by (?:the to be installed )?(\S+)''')


# The run's clock and its containers' numbers.
STARTED = time.monotonic()
RUNS = itertools.count(1)


class CouldNotLook(Exception):
    pass


def release_builder():
    """scripts/build-native-release-packages.py, whose package_config is the release's composition of the rpm's
    nFPM config (it imports package_repository_lib from its own directory)."""
    sys.path.insert(0, str(ROOT / 'scripts'))
    try:
        spec = importlib.util.spec_from_file_location('build_native_release_packages', ROOT / 'scripts/build-native-release-packages.py')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module
    finally:
        sys.path.remove(str(ROOT / 'scripts'))


def release_version() -> str:
    lines = [ln.strip() for ln in (ROOT / 'RELEASE-VERSION').read_text(encoding='utf-8').splitlines()]
    values = [ln for ln in lines if ln and not ln.startswith('#')]
    if len(values) != 1 or not re.fullmatch(r'[1-9][0-9]*\.[0-9]+\.[0-9]+', values[0]):
        raise CouldNotLook(f'RELEASE-VERSION holds no single MAJOR.MINOR.PATCH: {values!r}')
    return values[0]


def systems(only: list[str], extra: list[str]) -> list[dict]:
    listed = [s for s in json.loads(SYSTEMS.read_text(encoding='utf-8'))['systems'] if s['route'] in ROUTES]
    added = set()
    for item in extra:
        parts = item.split('=', 2)
        if len(parts) != 3 or parts[1] not in ROUTES or not parts[0] or not parts[2]:
            raise CouldNotLook(f'--extra wants ID=ROUTE=IMAGE with ROUTE rpm or zypper, not {item!r}')
        listed.append({'id': parts[0], 'route': parts[1], 'system': parts[0], 'base': parts[2]})
        added.add(parts[0])
    if only:
        unknown = sorted(set(only) - {s['id'] for s in listed})
        if unknown:
            raise CouldNotLook(f'no rpm or zypper system {", ".join(unknown)} in {SYSTEMS.relative_to(ROOT)}')
        listed = [s for s in listed if s['id'] in only or s['id'] in added]
    if not listed:
        raise CouldNotLook(f'no rpm or zypper system in {SYSTEMS.relative_to(ROOT)}')
    return listed


def product_recipe(nfpm_inputs: Path, version: str, mutate: dict[str, str]) -> dict:
    """The olivares rpm's nFPM config as the release builder composes it (package_config), with no payload."""
    spec = next(s for s in json.loads(RECIPE.read_text(encoding='utf-8'))['nfpms'] if 'rpm' in s['formats'])
    core, _, rc = version.partition('-rc.')
    placeholder = nfpm_inputs / 'stand-in'
    placeholder.write_text('a stand-in olivares rpm: its dependencies are the release\'s, its payload is not\n')
    config = release_builder().package_config(spec, 'amd64', core if rc else version, f'rc.{rc}' if rc else '',
                                              '2000-01-01T00:00:00Z', placeholder, placeholder, placeholder, [])
    depends = config['overrides']['rpm']['depends']
    for old, new in mutate.items():
        if old not in depends:
            raise CouldNotLook(f'--mutate: {old!r} is not a dependency of the rpm ({depends})')
        depends[depends.index(old)] = new
    # The scriptlets are the release's (nFPM adds their interpreter's requirement; nFPM runs in this tree, as the
    # builder's does); a test transaction runs none.
    config['contents'] = [{'src': str(placeholder), 'dst': '/usr/share/doc/olivares-requires-check/stand-in'}]
    return config


def build(dist: Path, version: str, mutate: dict[str, str], policy_from: Path | None = None) -> None:
    if policy_from is not None:
        # The self-test's mutants change the product rpm only: they share the one policy package it built.
        shutil.copy2(policy_from, dist / policy_from.name)
    else:
        policy = subprocess.run(['bash', str(ROOT / 'scripts/build-selinux-package.sh'), '--dist', str(dist), '--version', version],
                                text=True, capture_output=True)
        if policy.returncode != 0:
            raise CouldNotLook(f'scripts/build-selinux-package.sh failed (exit {policy.returncode}): {policy.stderr.strip()[-600:]}')
    nfpm = subprocess.run(['bash', str(ROOT / 'scripts/ensure-nfpm.sh'), '--dest', str(dist / '.nfpm')],
                          text=True, capture_output=True)
    if nfpm.returncode != 0 or not nfpm.stdout.strip():
        raise CouldNotLook(f'scripts/ensure-nfpm.sh gave no verified nFPM (exit {nfpm.returncode}): {nfpm.stderr.strip()[-400:]}')
    inputs = dist / '.inputs'
    inputs.mkdir()
    config = inputs / 'olivares.json'
    config.write_text(json.dumps(product_recipe(inputs, version, mutate), indent=1) + '\n')
    target = dist / f'olivares_{version}_linux_amd64.rpm'
    made = subprocess.run([nfpm.stdout.strip(), 'package', '--config', str(config), '--packager', 'rpm', '--target', str(target)],
                          cwd=ROOT, text=True, capture_output=True)
    if made.returncode != 0 or not target.is_file():
        raise CouldNotLook(f'nFPM did not build the stand-in rpm (exit {made.returncode}): {made.stderr.strip()[-600:]}')
    docs_placeholder = inputs / 'docs-stand-in'
    docs_placeholder.write_text('stand-in olivares-documents rpm\n')
    core, _, rc = version.partition('-rc.')
    docs_config = {
        'name': 'olivares-documents',
        'arch': 'amd64',
        'platform': 'linux',
        'version': core if rc else version,
        'version_schema': 'none',
        'maintainer': 'Olivares AI <enterprise@olivares.ai>',
        'description': 'Stand-in olivares-documents rpm for dependency resolution check.',
        'vendor': 'Olivares AI',
        'homepage': 'https://olivares.ai',
        'license': 'AGPL-3.0-only',
        'contents': [{'src': str(docs_placeholder), 'dst': '/usr/share/doc/olivares-documents/stand-in'}],
        'overrides': {
            'rpm': {
                'depends': ['/bin/sh', '(libstdc++ or libstdc++6)'],
                'scripts': {'postinstall': 'packaging/documents/postinstall.sh'},
            }
        },
    }
    if rc:
        docs_config['prerelease'] = f'rc.{rc}'
    docs_cfg_file = inputs / 'olivares-documents.json'
    docs_cfg_file.write_text(json.dumps(docs_config, indent=1) + '\n')
    docs_target = dist / f'olivares-documents_{version}_linux_amd64.rpm'
    docs_made = subprocess.run([nfpm.stdout.strip(), 'package', '--config', str(docs_cfg_file), '--packager', 'rpm', '--target', str(docs_target)],
                               cwd=ROOT, text=True, capture_output=True)
    if docs_made.returncode != 0 or not docs_target.is_file():
        raise CouldNotLook(f'nFPM did not build the stand-in olivares-documents rpm (exit {docs_made.returncode}): {docs_made.stderr.strip()[-600:]}')


def the_two(assets: Path) -> tuple[str, ...]:
    """The policy package, the product rpm (Community's olivares, or a paid edition's package built from the same
    recipe), and olivares-documents when present beside them."""
    found = []
    for pattern in ('olivares-selinux_*_linux_noarch.rpm', 'olivares*_*_linux_amd64.rpm'):
        files = sorted(p.name for p in assets.glob(pattern) if p.is_file()
                       and (pattern.startswith('olivares-selinux') or (not p.name.startswith('olivares-selinux_') and not p.name.startswith('olivares-documents_')))
                       and re.fullmatch(r'olivares(-selinux|-engineer|-business)?_[^_]+_linux_(amd64|noarch)\.rpm', p.name))
        if len(files) != 1:
            raise CouldNotLook(f'{assets} must hold exactly one {pattern}, not {files}')
        found.append(files[0])
    docs = sorted(p.name for p in assets.glob('olivares-documents_*_linux_amd64.rpm') if p.is_file())
    if len(docs) > 1:
        raise CouldNotLook(f'{assets} holds multiple olivares-documents rpms: {docs}')
    if docs:
        found.append(docs[0])
    return tuple(found)


def command_for(system: dict, files: tuple[str, str]) -> str:
    paths = ' '.join(f'/assets/{name}' for name in files)
    repos = REPOSITORIES.get(system['id'], ())
    if system['route'] == 'rpm':
        # tsflags=test: dnf resolves, downloads and runs rpm's test transaction (file conflicts included);
        # nothing is installed and no scriptlet runs. Weak dependencies are left out: they never refuse.
        # --repo (dnf 4 and dnf 5): only these repositories, beside the command line's own files.
        only = ''.join(f' --repo={name}' for name in repos)
        return f'dnf -y install --setopt=tsflags=test --setopt=install_weak_deps=False{only} {paths}'
    # The install guide's command: the release's rpm files carry no header signature (checksums.txt is signed).
    # --repo: zypper reads only these repositories, beside the command line's own files.
    only = ''.join(f' --repo {name}' for name in repos)
    return f'zypper --non-interactive install --dry-run --no-recommends --allow-unsigned-rpm{only} {paths}'


def unreachable(said: str) -> tuple[str, str] | None:
    """The repository and the error of a transport failure, or None when the output shows none."""
    lines = [ln.strip() for ln in said.splitlines() if UNREACHABLE.search(ln)]
    if not lines:
        return None
    named = next((m.group(1) for ln in said.splitlines() for m in [REPOSITORY_NAMED.search(ln)] if m and UNREACHABLE.search(ln)), None)
    named = named or next((m.group(1) for m in REPOSITORY_NAMED.finditer(said)), None)
    return f'repository {named!r}' if named else 'a repository the output does not name', lines[0][:300]


def ask_once(engine: str, system: dict, assets: Path, files: tuple[str, str], limit: float) -> tuple[str, str, bool]:
    """(verdict, what the package manager said, whether a retry may change it); the pull and the run together get at
    most `limit` seconds."""
    until = time.monotonic() + limit
    try:
        pulled = subprocess.run([engine, 'pull', '--quiet', system['base']], text=True, capture_output=True, timeout=limit)
    except subprocess.TimeoutExpired:
        return 'could not look', f'image {system["base"]}: {engine} pull gave no answer within {limit:.0f} s', True
    if pulled.returncode != 0:
        return 'could not look', f'image {system["base"]}: {engine} pull failed: {pulled.stderr.strip()[-300:]}', True
    # A name of its own, so that a run past its limit is killed with its container, not left to dnf's own timeouts.
    name = f'olivares-rpm-requires-{os.getpid()}-{next(RUNS)}'
    try:
        run = subprocess.run([engine, 'run', '--rm', '--name', name, '--volume', f'{assets}:/assets:ro', system['base'], 'sh', '-c',
                              command_for(system, files)], text=True, capture_output=True, timeout=max(until - time.monotonic(), 1))
    except subprocess.TimeoutExpired:
        try:
            subprocess.run([engine, 'rm', '--force', name], text=True, capture_output=True, timeout=KILL_LIMIT)
        except subprocess.TimeoutExpired:
            pass
        return 'could not look', f'the package manager gave no answer within {limit:.0f} s (its container was killed)', True
    said = run.stdout + run.stderr
    if run.returncode == 0:
        return 'resolves', '', False
    wrong = next((ln.strip() for ln in said.splitlines() if WRONG_REPOSITORY.search(ln)), None)
    if wrong:
        return 'could not look', (f'{wrong} (exit {run.returncode}): the image has no repository of that id; '
                                  f'REPOSITORIES in this check names the ones to ask'), False
    transport = unreachable(said)
    if transport:
        # Even beside a solver's refusal (zypper says «nothing provides» about packages it could not read): the
        # answer is not a verdict on the package until every repository was read.
        where, error = transport
        return 'could not look', f'{where}: {error} (exit {run.returncode})', True
    lines = said.splitlines()
    problems = [ln.strip() for ln in lines if PROBLEM.search(ln)]
    text = '\n'.join(problems[-15:] or [ln.strip() for ln in lines[-15:]])
    # zypper 4 and dnf 1 are the solver's refusal; any other status is not a verdict on the package.
    if (system['route'] == 'rpm' and run.returncode != 1) or (system['route'] == 'zypper' and run.returncode != 4):
        return 'could not look', f'exit {run.returncode}: {text}', False
    named = sorted({f'{m.group(1)} (needed by {m.group(2)})' for m in REQUIREMENT_NAMED.finditer(said)})
    head = 'requires ' + ', '.join(named) if named else 'the solver refused (no «nothing provides» line; its problem lines follow)'
    return 'does not resolve', f'{head}\n{text}', False


def resolve(engine: str, system: dict, assets: Path, files: tuple[str, str], deadline: float) -> tuple[str, str]:
    """('resolves' | 'does not resolve' | 'could not look', what the package manager said), a transport failure asked
    again up to ATTEMPTS times; nothing is asked past `deadline` (time.monotonic())."""
    for attempt in range(1, ATTEMPTS + 1):
        left = deadline - time.monotonic()
        if left < 30:
            return 'could not look', f'not asked: the run reached its deadline ({DEADLINE} s)' + (
                f' after {attempt - 1} attempt(s)' if attempt > 1 else '')
        verdict, said, again = ask_once(engine, system, assets, files, min(ATTEMPT_LIMIT, left))
        if not again or attempt == ATTEMPTS:
            if verdict == 'could not look' and again:
                said = f'{said}; asked {ATTEMPTS} times, {PAUSE} s apart'
            return verdict, said
        if deadline - time.monotonic() < PAUSE + 30:
            return verdict, f'{said}; not asked again: the run reached its deadline ({DEADLINE} s) after {attempt} attempt(s)'
        print(f'    {system["id"]}: could not look ({said}); asking again in {PAUSE} s ({attempt}/{ATTEMPTS})')
        sys.stdout.flush()
        time.sleep(PAUSE)
    raise AssertionError('unreachable')


def check(engine: str, chosen: list[dict], assets: Path | None, mutate: dict[str, str], work: Path,
          policy_from: Path | None = None) -> dict[str, tuple[str, str]]:
    if assets is None:
        assets = work / 'dist'
        assets.mkdir()
        build(assets, release_version(), mutate, policy_from)
    files = the_two(assets)
    verdicts = {}
    for system in chosen:
        verdict, said = resolve(engine, system, assets.resolve(), files, STARTED + DEADLINE)
        verdicts[system['id']] = (verdict, said)
        print(f'{verdict.upper():17} {system["id"]} ({system["system"]}, {system["base"].split("@")[0]})')
        for line in said.splitlines():
            print(f'    {line}')
        sys.stdout.flush()
    return verdicts


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--assets', type=Path)
    parser.add_argument('--system', action='append', default=[])
    parser.add_argument('--extra', action='append', default=[])
    parser.add_argument('--mutate', action='append', default=[])
    parser.add_argument('--selftest', action='store_true')
    args = parser.parse_args()
    engine = shutil.which('docker') or shutil.which('podman')
    try:
        if not engine:
            raise CouldNotLook('needs docker or podman')
        mutate = {}
        for item in args.mutate:
            old, sep, new = item.partition('=')
            if not sep or not old or not new:
                raise CouldNotLook(f'--mutate wants OLD=NEW, not {item!r}')
            mutate[old] = new
        with tempfile.TemporaryDirectory(prefix='rpm-requires-') as tmp:
            if args.selftest:
                if args.assets or mutate:
                    raise CouldNotLook('--selftest builds its own mutants: no --assets or --mutate')
                ok = True
                policy = None
                for n, (old, new, system_id) in enumerate(SELFTEST):
                    print(f'== self-test: the rpm requires {new} instead of {old}; {system_id} must refuse it')
                    work = Path(tmp) / f'mutant{n}'
                    work.mkdir()
                    verdict, said = check(engine, systems([system_id], []), None, {old: new}, work, policy)[system_id]
                    policy = next((work / 'dist').glob('olivares-selinux_*_linux_noarch.rpm'), None)
                    if verdict == 'could not look':
                        raise CouldNotLook(f'self-test: {system_id} could not be asked: {said}')
                    if verdict != 'does not resolve' or new not in said:
                        print(f'SELFTEST FAILED: {system_id} did not refuse a rpm that requires {new} ({verdict})')
                        ok = False
                print('self-test: every mutant was refused on the system that lacks its name' if ok else 'self-test: FAILED')
                return 0 if ok else 1
            verdicts = check(engine, systems(args.system, args.extra), args.assets, mutate, Path(tmp))
    except (CouldNotLook, OSError, subprocess.SubprocessError, KeyError, ValueError) as exc:
        print(f'COULD NOT LOOK — {exc}', file=sys.stderr)
        return 2
    by = {state: [sid for sid, (v, _) in verdicts.items() if v == state] for state in ('resolves', 'does not resolve', 'could not look')}
    for state, ids in by.items():
        if ids:
            print(f'{state}: {", ".join(ids)}')
    if by['does not resolve']:
        print('DOES NOT RESOLVE: a supported rpm system cannot resolve the rpm: each of its dependencies must name a '
              'capability every rpm and zypper system of packaging/supported-systems.json provides (an either-or such as '
              '(shadow-utils or shadow) where the families differ)')
        return 1
    if by['could not look']:
        print('COULD NOT LOOK — a system gave no verdict (its lines above say why); that is not a pass')
        return 2
    print(f'every rpm and zypper system resolves the rpm and its policy package ({len(verdicts)})')
    return 0


if __name__ == '__main__':
    sys.exit(main())
