#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Static DIST-24-05 wiring contract. Behavioural decisions live in the companion
# fixture battery and the hosted workflow; this prevents either cable disappearing.
set -uo pipefail

root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
failures=0
fail() { printf 'FAIL: %s\n' "$*" >&2; failures=$((failures + 1)); }
blind() { printf 'UNVERIFIED: %s\n' "$*" >&2; exit 2; }

for tool in bash grep python3; do
	command -v "$tool" >/dev/null 2>&1 || blind "required tool is unavailable: $tool"
done
# The workflow is read as YAML, not as lines: its set of jobs and every expression that reads an input are facts of
# the parsed document, whatever the spelling, quoting or layout.
python3 -c 'import yaml' >/dev/null 2>&1 || blind "PyYAML is unavailable (pip install --require-hashes -r .github/requirements-pyyaml.txt)"

for path in \
	.github/workflows/installer-matrix.yml \
	scripts/installer-matrix-lib.sh scripts/installer-matrix-ci.sh \
	scripts/check-installer-matrix.sh scripts/test-installer-matrix.sh \
	INSTALL.md docs/RELEASE-INSTALLER.md \
	docs-site/src/content/docs/how-to/install-from-packages.md; do
	[[ -f "$root/$path" ]] || fail "missing $path"
done
for path in scripts/installer-matrix-lib.sh scripts/installer-matrix-ci.sh \
	scripts/check-installer-matrix.sh scripts/test-installer-matrix.sh; do
	bash -n "$root/$path" || fail "$path does not parse as bash"
done

python3 - "$root" "${BASH_SOURCE[0]}" <<'PY' || fail "installer matrix workflow/task/document contract is broken"
import pathlib
import re
import sys
import traceback

import yaml

# A refusal names its line of this script: the program comes from its heredoc, so a traceback would say only
# `<stdin>`, and an assertion without a message would say nothing at all.
def refusal(kind, value, tb):
    frames = [frame for frame in traceback.extract_tb(tb) if frame.filename == "<stdin>"]
    if not issubclass(kind, AssertionError) or not frames:
        return sys.__excepthook__(kind, value, tb)
    script = pathlib.Path(sys.argv[2])
    text = script.read_text(encoding="utf-8").splitlines()
    first = next(number for number, line in enumerate(text, 1) if line.startswith('python3 - "$root"'))
    at = first + frames[-1].lineno
    print(f"FAIL: {script.name}:{at}: {str(value) or text[at - 1].strip()}", file=sys.stderr)
    sys.exit(1)

sys.excepthook = refusal

root = pathlib.Path(sys.argv[1])
workflow = (root / ".github/workflows/installer-matrix.yml").read_text(encoding="utf-8")
release = (root / ".github/workflows/release.yml").read_text(encoding="utf-8")
ci = (root / "scripts/installer-matrix-ci.sh").read_text(encoding="utf-8")
lib = (root / "scripts/installer-matrix-lib.sh").read_text(encoding="utf-8")
test = (root / "scripts/test-installer-matrix.sh").read_text(encoding="utf-8")
taskfile = (root / "Taskfile.yml").read_text(encoding="utf-8")
pages = ["docs/RELEASE-INSTALLER.md", "docs-site/src/content/docs/how-to/install-from-packages.md"]
docs = "\n".join((root / p).read_text(encoding="utf-8") for p in pages)

# THE PARSED WORKFLOW. A mapping with a repeated key is refused (YAML keeps only the last one, so the lines read and
# the document run would differ).
class Loader(yaml.SafeLoader):
    pass

def unique_mapping(loader, node, deep=False):
    seen = set()
    for key_node, _ in node.value:
        key = loader.construct_object(key_node, deep=deep)
        assert key not in seen, f"installer-matrix.yml repeats the key {key!r} (line {key_node.start_mark.line + 1})"
        seen.add(key)
    return loader.construct_mapping(node, deep=deep)

Loader.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, unique_mapping)
document = yaml.load(workflow, Loader=Loader)
assert isinstance(document, dict), "installer-matrix.yml is not a mapping"
LEGS = ("linux-installer", "macos-installer")
# Exactly the two legs, in this order: a third job (its own checkout, or a reusable workflow handed the release or
# its commit) would run outside the proof below, and a missing leg would leave a platform unqualified.
jobs = document.get("jobs")
assert isinstance(jobs, dict) and tuple(jobs) == LEGS, (
    f"the workflow's jobs are {list(jobs) if isinstance(jobs, dict) else jobs!r}, not exactly {list(LEGS)}")
for leg in LEGS:
    assert isinstance(jobs[leg], dict) and "uses" not in jobs[leg], f"{leg} calls a reusable workflow"
    assert isinstance(jobs[leg].get("steps"), list) and jobs[leg]["steps"], f"{leg} has no steps"
    steps = jobs[leg]["steps"]
    assert (len(steps) > 1 and isinstance(steps[0], dict) and str(steps[0].get("uses", "")).startswith("actions/checkout@")
            and isinstance(steps[1], dict) and steps[1].get("name") == "the draft legs run the release's own commit"), (
        f"{leg}: a step runs before the checkout and its proof (they must be its first two steps)")
# A refused proof ends its leg: a step runs only when every step before it succeeded. A status function in a step's
# `if:` takes that away. always(), failure() and cancelled() run the step after the proof refused, with the release
# name it was handed and never proven; so does success(), because GitHub adds its implicit success() only to an
# expression that calls no status function (`!success()` and `success() || true` run after a failure).
STATUS = re.compile(r"\b(?:always|failure|cancelled|success)\s*\(", re.I)
for leg in LEGS:
    for index, step in enumerate(jobs[leg]["steps"]):
        condition = step.get("if") if isinstance(step, dict) else None
        assert not (isinstance(condition, str) and STATUS.search(condition)), (
            f"{leg} step {index} would run after a refused proof (a status function in its if: {condition})")
# No checkout or action anywhere takes a `ref` (flow mappings included, which the line rule above cannot see).
def keys(node, path=()):
    if isinstance(node, dict):
        for key, value in node.items():
            yield path, key
            yield from keys(value, path + (key,))
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from keys(value, path + (index,))

refs = [path for path, key in keys(jobs) if isinstance(key, str) and key.lower() == "ref"]
assert not refs, f"a step takes a handed ref: {refs}"
# Every expression of the document: each ${{ … }} in a key or a value, and each `if:` written without one (an
# implicit expression). GitHub reads context and property names in any case, so the names are compared folded.
def expressions(node, path=()):
    if isinstance(node, dict):
        for key, value in node.items():
            yield from expressions(key, path)
            if key == "if" and isinstance(value, str) and "${{" not in value:
                yield path + (key,), value
            else:
                yield from expressions(value, path + (key,))
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from expressions(value, path + (index,))
    elif isinstance(node, str):
        for found in re.finditer(r"\$\{\{(.*?)\}\}", node, re.S):
            yield path, found.group(1)

INPUTS = re.compile(r"(?<![\w.-])inputs(?![\w-])", re.I)
MEMBER = re.compile(r"\s*\.\s*[A-Za-z_][\w-]*(?![\w-])")
DRAFT_COMMIT = re.compile(r"(?<![\w-])draft_commit(?![\w-])", re.I)
reads = []
for path, expression in expressions(document):
    for found in INPUTS.finditer(expression):
        # The inputs are read one by name: a read of the whole context (toJSON(inputs)) or by index
        # (inputs['draft_commit'], inputs[format(…)]) could hand the commit on under any spelling.
        assert MEMBER.match(expression, found.end()), (
            f"{'.'.join(map(str, path))} reads the inputs context whole or by index: ${{{{{expression}}}}}")
    reads += [path] * len(DRAFT_COMMIT.findall(expression))
# draft_commit, whatever its spelling or quoting, appears three times: its declaration and the two proving steps'
# env, and nowhere else (no other step, job, `with:` or context such as github.event.inputs reads it).
triggers = document.get("on", document.get(True))
assert isinstance(triggers, dict), "installer-matrix.yml has no `on` mapping"
declared = [event for event, spec in triggers.items() if isinstance(spec, dict) and isinstance(spec.get("inputs"), dict)
            for name in spec["inputs"] if isinstance(name, str) and name.lower() == "draft_commit"]
assert declared == ["workflow_call"], f"draft_commit is declared by {declared}, not by workflow_call alone"
proving = [("jobs", leg, "steps", 1, "env", "DRAFT_COMMIT") for leg in LEGS]
assert reads == proving, f"inputs.draft_commit is read outside the proving steps' env: {reads}"
assert len(declared) + len(reads) == 3

for token in ("workflow_dispatch:", "pull_request:", "permissions:\n  contents: read"):
    assert token in workflow
assert "release:\n    types: [published]" in workflow
# The family container is the host of a confined session: without the session profile Docker's default seccomp
# refuses its namespaces, and every family's session journey answered 502 (the main battery, 2026-11-20).
family_end = ci.index('"$image" /bin/sh -eu -c "$bootstrap"')
family_run = ci[ci.rindex("docker run --rm", 0, family_end):family_end]
assert '--security-opt seccomp="$root/deploy/seccomp/olivares-sessions.json"' in family_run
assert "--security-opt systempaths=unconfined" in family_run
# systempaths=unconfined lifts Docker's read-only /proc/sys: the container always runs under the session AppArmor
# profile, which refuses those writes, and its first step proves a write to core_pattern is refused.
assert 'apparmor=(--security-opt apparmor=olivares-sessions)' in ci
assert 'AppArmor profile olivares-sessions is not loaded on this host' in ci
assert 'unable to apply apparmor profile' in ci
assert 'install -m 0755 "$candidate" "$installed"' not in ci
assert 'grep -Fq "$release_version"' not in ci
assert 'bash "$lib" version "$work/release-version.log" "$release_version"' in ci
assert '[[ "$out" == *"$version"* ]]' not in lib
assert 'exact_version_ok' in lib
assert "if (printf '%s\\n' \"$core_pattern\" >/proc/sys/kernel/core_pattern) 2>/dev/null; then" in ci
# Docker refuses a profile the host has not loaded, and a GitHub-hosted runner has not loaded this one (every
# Linux leg of the public repository failed there): one step loads it on such a runner, right before the leg,
# and nowhere else. Our runners carry it; the installer under test never gets sudo.
load_step = (
    "      - name: load the session AppArmor profile on a GitHub-hosted runner\n"
    "        if: runner.environment == 'github-hosted'\n"
    "        timeout-minutes: 2\n"
    "        run: |\n"
    "          sudo apparmor_parser --replace deploy/apparmor/olivares-sessions.conf\n"
    "      - name: qualify installer payload — ${{ matrix.family }}\n"
)
assert workflow.count(load_step) == 1
assert workflow.count("sudo apparmor_parser") == 1
assert ci.index("/proc/sys/kernel/core_pattern") > ci.index('if [[ "$inside" -eq 1 ]]; then')
# Checkout: pull requests test refs/pull/<N>/merge and a dispatch or a release tests the workflow's own commit.
# No checkout takes a handed ref: the release train's draft qualification is called from the default branch with
# the release (MAJOR.MINOR.PATCH) and its commit (40 hex). Both legs check out the workflow's own commit, with the
# tags only for a draft qualification, and the very next step proves the commit is this repository's tag of that
# release before it moves there (a detached checkout of exactly that commit) and asserts HEAD is it. Nothing of the
# release runs before the proof, and no other step moves the checkout. Never a tag name, never a pull request's
# head, and no non-PR Go cache write.
assert "format('refs/tags/{0}', inputs.draft_release)" not in workflow
assert "github.event.pull_request.head.sha" not in workflow
assert not re.search(r"^\s+ref:", workflow, re.M), "a checkout takes a handed ref"
assert workflow.count("fetch-tags:") == 2
draft_checkout = (
    "      - uses: actions/checkout@[0-9a-f]{40} # v[0-9][^\\s]*\n"
    "        timeout-minutes: 10\n"
    "        with:\n"
    "(?:          #.*\n)+"
    + re.escape(
        "          fetch-tags: ${{ inputs.draft_release != '' }}\n"
        "          persist-credentials: false\n"
        "      - name: the draft legs run the release's own commit\n"
        "        if: inputs.draft_release != ''\n"
        "        timeout-minutes: 1\n"
        "        shell: bash\n"
        "        env:\n"
        "          DRAFT_COMMIT: ${{ inputs.draft_commit }}\n"
        "          DRAFT_RELEASE: ${{ inputs.draft_release }}\n"
        "        run: |\n"
        "          set -euo pipefail\n"
        "          if [[ ! \"$DRAFT_COMMIT\" =~ ^[0-9a-f]{40}$ ]]; then\n"
        "            echo \"::error::a draft qualification needs the release's commit as 40 hex characters; got '${DRAFT_COMMIT}'\"\n"
        "            exit 1\n"
        "          fi\n"
        "          if [[ ! \"$DRAFT_RELEASE\" =~ ^[0-9]+\\.[0-9]+\\.[0-9]+$ ]]; then\n"
        "            echo \"::error::a draft qualification needs the release as MAJOR.MINOR.PATCH; got '${DRAFT_RELEASE}'\"\n"
        "            exit 1\n"
        "          fi\n"
        "          tagged=\"$(git rev-parse -q --verify \"refs/tags/${DRAFT_RELEASE}^{commit}\" || true)\"\n"
        "          if [[ \"$tagged\" != \"$DRAFT_COMMIT\" ]]; then\n"
        "            echo \"::error::${DRAFT_COMMIT} is not the commit of this repository's tag ${DRAFT_RELEASE} (${tagged:-no such tag})\"\n"
        "            exit 1\n"
        "          fi\n"
        "          git checkout --quiet --detach \"$DRAFT_COMMIT\"\n"
        "          head=\"$(git rev-parse HEAD)\"\n"
        "          if [[ \"$head\" != \"$DRAFT_COMMIT\" ]]; then\n"
        "            echo \"::error::the checkout is ${head}, not the release's commit ${DRAFT_COMMIT}\"\n"
        "            exit 1\n"
        "          fi\n"
        "      - "
    )
)
assert len(re.findall(draft_checkout, workflow)) == 2, "the draft legs' checkout and proof are not the pinned steps"
# Each leg's first checkout is that pinned pair, and nothing else in the workflow moves the checkout.
for job in (workflow.split("linux-installer:\n", 1)[1].split("macos-installer:\n", 1)[0],
            workflow.split("macos-installer:\n", 1)[1]):
    steps = job.split("    steps:\n", 1)[1]
    assert re.match(draft_checkout, steps), "a step runs before the checkout and its proof"
    assert steps.count("actions/checkout@") == 1
# A git command that moves, fetches or clones is one of the two pinned moves: with or without git's own options before
# it (git -c k=v, a quoted value with a space, git -C dir, git --git-dir=d, git --work-tree d), its name quoted
# ("git"), or the command split over a line continuation.
joined = re.sub(r"\\\n\s*", " ", workflow)
git_options = (r"(?:\s+(?:-[cC]\s+(?:'[^']*'|\"[^\"]*\"|\S+)|--(?:git-dir|work-tree|namespace|exec-path|config-env)"
               r"(?:=\S+|\s+\S+)|-[\w-]+))*")
git_moves = re.findall(r"\bgit\b[\"']?" + git_options + r"\s+(?:checkout|switch|reset|restore|worktree|fetch|pull|clone)\b",
                       joined)
assert len(git_moves) == 2, f"the workflow moves its checkout outside the proof: {git_moves}"
assert workflow.count('git checkout --quiet --detach "$DRAFT_COMMIT"') == 2
draft_commit_input = (
    "      draft_commit:\n"
    "        description: \"The draft release's own commit (40 hex), as the train resolved it: the draft legs check out and run exactly this commit\"\n"
    "        required: true\n"
    "        type: string\n"
)
assert workflow.count(draft_commit_input) == 1
train = (root / ".github/workflows/release-train.yml").read_text(encoding="utf-8")
qualify_job = train.split("\n  qualify:\n", 1)[1].split("\n  publication:\n", 1)[0]
assert "    uses: ./.github/workflows/installer-matrix.yml\n" in qualify_job
assert "      draft_release: ${{ needs.train.outputs.version }}\n" in qualify_job
assert "      draft_commit: ${{ needs.train.outputs.commit }}\n" in qualify_job
assert "cache: ${{ github.event_name == 'pull_request' && runner.environment == 'github-hosted' }}" in workflow
assert workflow.count("- name: package this PR head's installer archive") == 2
assert workflow.count('tar -czf "$RUNNER_TEMP/installer-candidate.tar.gz"') == 2
assert workflow.count('--candidate-archive "$MATRIX_CANDIDATE_ARCHIVE"') == 2
# The Linux leg also takes the archive on a private dispatch with candidate: true (evaluated below); macOS never does.
archive_selection = "MATRIX_CANDIDATE_ARCHIVE: ${{ github.event_name == 'pull_request' && format('{0}/installer-candidate.tar.gz', runner.temp) || '' }}"
assert workflow.count(archive_selection) == 1
assert workflow.count("MATRIX_CANDIDATE_ARCHIVE: ${{") == 2
assert workflow.count("github.event.release.tag_name || inputs.release_version") == 4
assert "run-name: installer-matrix (${{ github.event.release.tag_name || inputs.release_version || inputs.draft_release }}${{ github.event.repository.private && inputs.candidate && ' candidate' || '' }})\n" in workflow
assert "  cancel-in-progress: ${{ github.event_name == 'pull_request' }}\n" in workflow
assert workflow.count('if [[ "$GITHUB_REF_TYPE" == tag && -z "$MATRIX_CANDIDATE_ARCHIVE" && "$MATRIX_RELEASE_VERSION" != "$GITHUB_REF_NAME" ]]; then') == 2
assert 'if [[ -n "$candidate_archive" ]]; then' in ci
assert 'bash "$lib" payload "$candidate" "$candidate_archive"' in ci
assert 'service_root="$work/archive"' in ci
assert 'qualify-published-installer:\n    needs: [publish-ota-manifest]' in release
publication_job = release.split('  qualify-published-installer:\n', 1)[1]
assert 'ref: refs/tags/${{ inputs.release_tag }}' not in publication_job
assert '[ "${GITHUB_REF}" = "refs/tags/${MATRIX_RELEASE_TAG}" ]' in publication_job
assert '[ "${GITHUB_SHA}" = "${RELEASE_COMMIT}" ]' in publication_job
assert '      actions: write' in publication_job
assert '    timeout-minutes: 105' in publication_job
assert 'scripts/release-train.py published-installer-plan' in publication_job
assert 'if [ "$action" = dispatch ]; then' in publication_job
assert 'gh workflow run installer-matrix.yml --repo "$GITHUB_REPOSITORY"' in publication_job
assert '--ref "refs/tags/$MATRIX_RELEASE_TAG" -f "release_version=$MATRIX_RELEASE_TAG"' in publication_job
assert 'scripts/release-train.py published-installer' in publication_job
assert '--after-run-id "$after_id"' in publication_job
assert '--wait --timeout 5700' in publication_job
# The Linux leg: the repository guard, never a pull request in the private repository,
# and a dispatch there without the preprod variable; public contributor PRs need no label.
guard = ("if: (!github.event.repository.private || github.event_name != 'pull_request')"
         " && (github.repository == 'olivaresai/olivares' || vars.OLIVARES_RELEASE_PROFILE == 'preprod'"
         " || (github.event.repository.private && github.event_name == 'workflow_dispatch'))")
assert workflow.count(guard) == 1
assert workflow.split("linux-installer:")[1].split("runs-on:")[0].count(guard) == 1
# THE GUARDS ARE EVALUATED, NOT ONLY PINNED: the job conditions are read from the workflow and
# run over every event the workflow starts on, so a rewrite that reads the same cannot behave
# differently. In the private repository a pull request never runs a job (the five-userland matrix
# takes 75 minutes a leg), a dispatch runs the Linux legs without the preprod variable, and
# `release: published` keeps needing it; public pull requests run without a label gate,
# and the macOS leg is never private.
def guard_of(job, next_key):
    body = workflow.split(job + ":\n", 1)[1].split(next_key, 1)[0]
    found = re.findall(r"^    if: (.*)$", body, re.M)
    assert len(found) == 1, job
    return found[0]

def runs(expression, repo, private, profile, event, label="", draft=False, macos=None, head_repo="", head_ref=""):
    py = expression.replace("inputs.draft_release != ''", "DRAFT").replace("inputs.macos", "MACOS")
    py = py.replace("github.event.pull_request.head.repo.full_name", "HEAD_REPO").replace("github.head_ref", "HEAD_REF")
    for name, value in (("github.event.repository.private", "PRIVATE"), ("github.repository", "REPO"),
                        ("vars.OLIVARES_RELEASE_PROFILE", "PROFILE"), ("github.event.label.name", "LABEL"),
                        ("github.event_name", "EVENT")):
        py = py.replace(name, value)
    py = re.sub(r"!(?!=)", " not ", py.replace("&&", " and ").replace("||", " or "))
    return bool(eval(py, {"__builtins__": {}}, {"REPO": repo, "PRIVATE": private, "PROFILE": profile, "EVENT": event,
                                                "LABEL": label, "DRAFT": draft, "MACOS": macos, "HEAD_REPO": head_repo,
                                                "HEAD_REF": head_ref, "startsWith": lambda text, start: text.startswith(start)}))

linux_if = guard_of("linux-installer", "runs-on:")
macos_if = guard_of("macos-installer", "runs-on:")
PUB, DEV, FORK = "olivaresai/olivares", "example/private-repository", "someone/olivares-fork"
for repo, private, profile, event, label, want in (
    (PUB, False, "", "pull_request", "", True),
    (PUB, False, "", "pull_request", "bug", True),
    (PUB, False, "", "workflow_dispatch", "", True),
    (PUB, False, "", "release", "", True),
    (FORK, False, "", "workflow_dispatch", "", False),
    (FORK, False, "", "pull_request", "", False),
    (FORK, False, "preprod", "pull_request", "", True),
    (FORK, False, "preprod", "workflow_dispatch", "", True),
    (DEV, True, "", "pull_request", "", False),
    (DEV, True, "preprod", "pull_request", "", False),
    (DEV, True, "", "workflow_dispatch", "", True),
    (DEV, True, "preprod", "workflow_dispatch", "", True),
    (DEV, True, "", "release", "", False),
    (DEV, True, "preprod", "release", "", True),
    # The release train calls this workflow: its jobs see the train's event.
    (PUB, False, "", "workflow_run", "", True),
    (DEV, True, "preprod", "workflow_run", "", True),
):
    got = runs(linux_if, repo, private, profile, event, label)
    assert got == want, f"linux-installer on {event} {label!r} in {repo} (private={private}, profile={profile!r}): runs={got}, want {want}"
for repo, private, profile, event, draft, macos, want in (
    (PUB, False, "", "workflow_dispatch", False, None, True), (PUB, False, "", "release", False, None, False),
    (PUB, False, "", "pull_request", False, None, False), (DEV, True, "preprod", "workflow_dispatch", False, None, False),
    (DEV, True, "", "workflow_dispatch", False, None, False),
    # The release train's qualification of a draft: in the public repository on its own event; in a private
    # repository with the preprod profile only when the train's dispatch asks for it (macos=true).
    (PUB, False, "", "workflow_run", True, False, True), (PUB, False, "", "workflow_dispatch", True, False, True),
    (FORK, False, "", "workflow_run", True, False, False), (DEV, True, "preprod", "workflow_run", True, False, False),
    (DEV, True, "preprod", "workflow_dispatch", True, True, True), (DEV, True, "", "workflow_dispatch", True, True, False),
):
    got = runs(macos_if, repo, private, profile, event, draft=draft, macos=macos)
    assert got == want, f"macos-installer on {event} in {repo} (private={private}, draft={draft}, macos={macos}): runs={got}, want {want}"
# The release pull request: macOS builds and installs the candidate before the tag exists. Only a pull request in the
# public repository whose branch is that repository's own release/*: never a fork's, whatever it names its branch.
for repo, private, event, head_repo, head_ref, want in (
    (PUB, False, "pull_request", PUB, "release/1.0.5", True),
    (PUB, False, "pull_request", FORK, "release/1.0.5", False),
    (PUB, False, "pull_request", PUB, "sync/20261219T1200Z", False),
    (PUB, False, "pull_request", PUB, "fix/release/1.0.5", False),
    (PUB, True, "pull_request", PUB, "release/1.0.5", False),
    (FORK, False, "pull_request", FORK, "release/1.0.5", False),
    (DEV, True, "pull_request", DEV, "release/1.0.5", False),
    (PUB, False, "release", PUB, "release/1.0.5", False),
):
    got = runs(macos_if, repo, private, "preprod", event, head_repo=head_repo, head_ref=head_ref)
    assert got == want, f"macos-installer on {event} of {head_repo}:{head_ref} in {repo} (private={private}): runs={got}, want {want}"
# THE CANDIDATE ARCHIVE IS EVALUATED TOO. A pull request packages this head's own installer archive and
# installs from it. A dispatch in the PRIVATE repository does the same when its `candidate` input is true, so
# a release candidate that is not published yet can qualify its own installers (a dispatch without it downloads
# the published release named by release_version, which an unpublished commit does not have). The public
# repository's dispatch, `release: published` and the macOS leg do not change: no archive.
def expression_value(expression, event, private, candidate):
    py = expression.strip()
    py = re.sub(r"^\$\{\{\s*|\s*\}\}$", "", py)
    py = py.replace("format('{0}/installer-candidate.tar.gz', runner.temp)", "'ARCHIVE'")
    for name, value in (("github.event.repository.private", "PRIVATE"), ("inputs.candidate", "CANDIDATE"),
                        ("github.event_name", "EVENT")):
        py = py.replace(name, value)
    py = re.sub(r"!(?!=)", " not ", py.replace("&&", " and ").replace("||", " or "))
    return eval(py, {"__builtins__": {}}, {"EVENT": event, "PRIVATE": private, "CANDIDATE": candidate})

linux_body = workflow.split("linux-installer:\n", 1)[1].split("macos-installer:\n", 1)[0]
macos_body = workflow.split("macos-installer:\n", 1)[1]
package_if = r"- name: package this PR head's installer archive\n\s+if: (.*)\n"
archive_env = r"MATRIX_CANDIDATE_ARCHIVE: (\$\{\{.*\}\})\n"
linux_package_if = re.findall(package_if, linux_body)
linux_archive = re.findall(archive_env, linux_body)
assert len(linux_package_if) == 1 and len(linux_archive) == 1
for event, private, candidate, want in (
    ("pull_request", True, None, True), ("pull_request", False, None, True),
    ("workflow_dispatch", True, True, True),
    ("workflow_dispatch", True, False, False), ("workflow_dispatch", True, None, False),
    ("workflow_dispatch", False, True, False), ("workflow_dispatch", False, None, False),
    ("release", True, None, False), ("release", False, None, False),
):
    packaged = bool(expression_value(linux_package_if[0], event, private, candidate))
    selected = bool(expression_value(linux_archive[0], event, private, candidate))
    assert packaged == want and selected == want, (
        f"linux-installer on {event} (private={private}, candidate={candidate}): packages the archive={packaged}, "
        f"hands it to the leg={selected}, want {want}")
# macOS never runs in the private repository and keeps the pull-request-only archive.
macos_package_if = re.findall(package_if, macos_body)
macos_archive = re.findall(archive_env, macos_body)
assert len(macos_package_if) == 1 and len(macos_archive) == 1
for event, want in (("pull_request", True), ("workflow_dispatch", False), ("release", False)):
    assert bool(expression_value(macos_package_if[0], event, False, True)) == want, f"macos package on {event}"
    assert bool(expression_value(macos_archive[0], event, False, True)) == want, f"macos archive on {event}"
# D2, EVALUATED: only a private repository's draft is key-signed (release.yml signs a preprod release with its test
# key), and only such a leg skips install.sh for the binary route and the native package. olivaresai/olivares, a
# public fork, and every event that is not the train's qualification of a draft keep install.sh and its keyless check.
key_env = r"MATRIX_RELEASE_KEY_SIGNED: (\$\{\{.*\}\})\n"
key_flag = '          if [[ -n "$MATRIX_RELEASE_KEY_SIGNED" ]]; then args+=(--release-key-signed); fi\n'
def key_signed(expression, repo, private, draft):
    py = re.sub(r"^\$\{\{\s*|\s*\}\}$", "", expression.strip())
    for name, value in (("github.event.repository.private", "PRIVATE"), ("inputs.draft_release", "DRAFT"),
                        ("github.repository", "REPO")):
        py = py.replace(name, value)
    py = re.sub(r"!(?!=)", " not ", py.replace("&&", " and ").replace("||", " or "))
    return eval(py, {"__builtins__": {}}, {"REPO": repo, "PRIVATE": private, "DRAFT": draft})
for body in (linux_body, macos_body):
    found = re.findall(key_env, body)
    assert len(found) == 1 and body.count(key_flag) == 1
    for repo, private, draft, want in (
        (DEV, True, "1.0.1", "true"), (DEV, True, "", ""), (DEV, True, None, ""),
        (PUB, False, "1.0.1", ""), (PUB, True, "1.0.1", ""), (FORK, False, "1.0.1", ""), (PUB, False, None, ""),
    ):
        got = key_signed(found[0], repo, private, draft)
        assert (got or "") == want, f"MATRIX_RELEASE_KEY_SIGNED in {repo} (private={private}, draft={draft!r}): {got!r}, want {want!r}"
# A key-signed leg installs through the binary route (the draft's checksummed archive) and, in the Linux container,
# the family's native package, as root, outside the fake init; every other leg goes through install.sh.
assert '--release-key-signed) release_key_signed=1; shift ;;' in ci
assert ci.count('${MATRIX_RELEASE_KEY_SIGNED:+--release-key-signed}') == 1
assert 'bash "$root/scripts/installer-matrix-draft-candidate.sh" "$draft_dir" "$release_version" "$os_name" "$arch_name" "$HOME/.local/bin"' in ci
assert 'bash "$lib" package-route "$family" "$draft_dir" "$candidate" "$release_version"' in ci
assert ci.index('bash "$lib" package-route') > ci.index('scripts/session-journey-smoke.sh" --binary "$installed"')
for token in ('apt-get install -y "$dir/$pkg"', 'dnf install -y "$dir/$pkg"',
              'zypper --non-interactive install --allow-unsigned-rpm "$dir/$pkg"', 'apk add --allow-untrusted "$dir/$pkg"',
              'cmp -s /usr/bin/olivares "$candidate"', 'checksums.txt does not list $pkg exactly once'):
    assert token in lib, token
# The input exists, is a boolean and defaults to the published-release path.
dispatch_inputs = workflow.split("workflow_dispatch:", 1)[1].split("\n  release:", 1)[0]
assert re.search(r"candidate:\n(?:        .*\n)*?        type: boolean\n        default: false", dispatch_inputs), "candidate input"
# The macOS leg: same repository guard, maintainer dispatch, the release train's qualification of a draft or the
# public release pull request, and in a private repository only when the train's dispatch asks for it.
macos_guard = ("if: ((github.event_name == 'workflow_dispatch' || inputs.draft_release != '') && (!github.event.repository.private || inputs.macos)"
               " && (github.repository == 'olivaresai/olivares' || vars.OLIVARES_RELEASE_PROFILE == 'preprod'))"
               " || (github.event_name == 'pull_request' && !github.event.repository.private && github.repository == 'olivaresai/olivares'"
               " && github.event.pull_request.head.repo.full_name == github.repository && startsWith(github.head_ref, 'release/'))\n")
assert workflow.split("macos-installer:")[1].split("runs-on:")[0].count(macos_guard) == 1
for family, image in (
    ("debian", "debian:stable-slim"), ("ubuntu", "ubuntu:24.04"),
    ("fedora", "fedora:latest"), ("opensuse-leap", "opensuse/leap:latest"),
    ("alpine", "alpine:latest"),
):
    # The tag stays beside its digest, and every image is pinned by the multi-arch index digest.
    assert f"family: {family}" in workflow
    assert re.search(rf"image: {re.escape(image)}@sha256:[0-9a-f]{{64}}\n", workflow), f"{image} is not pinned by digest"
# RUNNER PLACEMENT, pinned by exact source (R112). A private repository runs the Linux leg on
# our runners (no hosted minutes), named only by its CI_RUNNER variable: unset, the job has no
# runner and does not start, and no pool name is written here. In the public repository it honors a configured
# pool only on the maintainer dispatch: the `pull_request` trigger can carry fork code,
# which pr-ci.yml's header forbids from reaching the self-hosted runners, and an
# unconfigured repository keeps the hosted default on every event. Pinning the whole
# expression is what makes those properties testable from source without a
# dispatch; a looser substring would pass on a selector that dropped the event scope.
linux_runner = ("runs-on: ${{ (github.repository == 'olivaresai/olivares'"
                " || (!github.event.repository.private && github.event_name != 'workflow_dispatch'))"
                " && 'ubuntu-latest' || vars.CI_RUNNER }}")
assert linux_runner in workflow
# macOS stays NATIVE: a Linux runner cannot qualify a macOS installer, so the public repository
# keeps the hosted label and a private repository skips the job (its `if`, asserted above) and
# says so in the Linux leg's job summary, unless the release train asks for the leg: then the label
# is the repository's CI_RUNNER_MACOS. The hosted label is only the public branch of the private
# split, and the only pool the job can read is CI_RUNNER_MACOS: unset, the job does not start,
# and it never falls back to CI_RUNNER, a Linux pool that cannot qualify a macOS installer.
macos_runner = "runs-on: ${{ !github.event.repository.private && 'macos-15' || vars.CI_RUNNER_MACOS }}"
assert workflow.count("macos-installer:") == 1
assert "    name: linux-installer (${{ matrix.family }})\n" in workflow
assert "    name: macos-installer\n" in workflow
assert macos_runner in workflow.split("macos-installer:")[1]
assert workflow.count("macOS leg skipped while the repository is private") == 1
macos_job = workflow.split("macos-installer:")[1]
assert not re.search(r"vars\.CI_RUNNER(?![A-Z0-9_])", macos_job), "the macOS job reads a Linux pool"
# Exactly two jobs, so a third runner (or a leg silently duplicated onto Linux) is caught.
assert workflow.count("runs-on:") == 2
assert workflow.count("bash scripts/installer-matrix-ci.sh") == 2
# Both candidates carry the release version stamp, so both need the public release anchors.
assert workflow.count("core/license.releasePublicKeyB64=$OLIVARES_LICENSE_PUBKEY -X github.com/olivaresai/olivares/core/release.artifactVerifyKeyB64=$OLIVARES_OTA_PUBKEY") == 2
assert "cosign-release: 'v2.6.4'" in workflow

for token in (
    # The version is passed as its exact bare release tag.
    'release_tag()',
    '"$(release_tag "$release_version")" "$os_name"',
    '"$installed" version', ' doctor ', ' -o json', '--start',
    'bash "$lib" binary', 'bash "$lib" doctor', 'bash "$lib" redacted',
    'bash "$lib" no-sudo', 'COULD NOT LOOK',
    'scripts/session-journey-smoke.sh" --binary "$installed"',
):
    assert token in ci
# No era-dependent tag normalization is allowed.
assert 'printf \'%s\' "${1:?}"' in ci and 'release_tag "$release_version"' in ci
assert 'scripts/install.sh"' in lib and '--version "$release_version"' in lib
for mutant in range(1, 7):
    roman = ("i", "ii", "iii", "iv", "v", "vi")[mutant - 1]
    assert f"mutant {roman}:" in test
assert "CI-ONLY:" in test

for target in ("lint:installer-matrix", "lint:installer-matrix:selftest"):
    assert f"  {target}:" in taskfile
assert docs.count("Installer qualification") == len(pages)
assert "does not certify native package-manager installation" in docs
PY

# The installer under test never gets sudo. The one root command is the runner's own setup on a
# GitHub-hosted runner: loading the session AppArmor profile the family container runs under, in its
# own step, before the leg (the Python contract above pins that step); no other line may run sudo.
apparmor_load='          sudo apparmor_parser --replace deploy/apparmor/olivares-sessions.conf'
if grep -nE '(^|[;&|]|run:)[[:space:]]*sudo[[:space:]]+' "$root/scripts/installer-matrix-ci.sh" >/dev/null ||
	grep -vxF -- "$apparmor_load" "$root/.github/workflows/installer-matrix.yml" |
	grep -nE '(^|[;&|]|run:)[[:space:]]*sudo[[:space:]]+' >/dev/null; then
	fail "matrix contains an executable implicit-sudo path"
fi

if [[ "$failures" -ne 0 ]]; then
	printf 'installer matrix contract: %d failure(s)\n' "$failures" >&2
	exit 1
fi
printf 'installer matrix contract: OK\n'
