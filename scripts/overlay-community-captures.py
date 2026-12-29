#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Give the pages of Olivares AI Community the pictures of Olivares AI Community.

    scripts/overlay-community-captures.py <run directory>

scripts/docs-captures-release.sh takes every published picture with one binary, which serves the paid pages too, so a
page about Community would show what Community does not have. After that run, take the views of the Community pages with
the Community binary (scripts/docs-captures.sh, with --grep) from the same commit, and give this script a copy of its
web/playwright-report/docs. It replaces the published console images that the run took and the gallery images that
scripts/docs-captures-publications.txt declares as community, and records the run in the manifest, which names no commit:
the commit of the published run comes from that run's own manifest, in web/playwright-report/docs.
Exit status: 0 done; 1 nothing was changed, and the reason is printed.
"""

import hashlib
import json
import shutil
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CONSOLE = ROOT / "docs-site/public/console"
RECEIPT = ROOT / "web/playwright-report/docs/manifest.json"
RUN_FIELDS = ("taken_at", "commit", "release_image", "binary_sha256", "edition", "tree_dirty")


def main(run: Path) -> None:
    published = json.loads((CONSOLE / "manifest.json").read_text(encoding="utf8"))
    receipt = json.loads(RECEIPT.read_text(encoding="utf8"))
    community = json.loads((run / "manifest.json").read_text(encoding="utf8"))
    if community["edition"] != "community":
        raise ValueError(f"the run is of the {community['edition']} edition")
    if community["tree_dirty"] or community["raw_i18n_keys"] or community["unpaired"]:
        raise ValueError("the run has a dirty tree, raw i18n keys or an unpaired image")
    if any(receipt[field] != published[field] for field in ("taken_at", "binary_sha256")):
        raise ValueError(f"{RECEIPT} is not of the published run")
    if community["commit"] != receipt["commit"]:
        raise ValueError(f"the runs are of two commits: {receipt['commit']} and {community['commit']}")

    gallery = {}
    for line in (ROOT / "scripts/docs-captures-publications.txt").read_text(encoding="utf8").splitlines():
        if line.strip() and not line.startswith("#"):
            capture, edition, stem = line.split()
            gallery[capture] = stem if edition == "community" else None

    takes, copies = [], []
    for take in community["take"]:
        name = f"{take['id']}-{take['theme']}"
        image = run / f"{name}.png"
        if hashlib.sha256(image.read_bytes()).hexdigest() != take["sha256"]:
            raise ValueError(f"{image} is not the image of the manifest")
        if take["id"] in gallery:
            if (stem := gallery[take["id"]]) is None:
                continue
            copies.append((run / "publish" / f"{stem}-{take['theme']}.webp", ROOT / f"{stem}-{take['theme']}.webp"))
        elif (CONSOLE / image.name).exists():
            copies.append((image, CONSOLE / image.name))
        else:
            continue
        takes.append(take)
    missing = [str(source) for source, _ in copies if not source.is_file()]
    if missing or not takes:
        raise ValueError(f"no image to publish: {', '.join(missing) or run}")

    replaced = {(take["id"], take["theme"]) for take in takes}
    published["take"] = [take for take in published["take"] if (take["id"], take["theme"]) not in replaced]
    published["additional_runs"] = [{**{field: community[field] for field in RUN_FIELDS}, "commit": None, "take": takes}]
    for source, target in copies:
        shutil.copyfile(source, target)
    (CONSOLE / "manifest.json").write_text(json.dumps(published, indent=2, ensure_ascii=False) + "\n", encoding="utf8")
    print(f"{len(copies)} images of {len(replaced) // 2} Community views replaced")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    try:
        main(Path(sys.argv[1]))
    except (OSError, KeyError, ValueError) as error:
        sys.exit(f"overlay-community-captures: {error}")
