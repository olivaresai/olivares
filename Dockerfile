# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Olivares AI agent runtime: AlmaLinux 10, libc, shell, git, gh, ssh, Node LTS, Python and uvx.
# The engine remains a reproducible static Go binary. No compilers or agent CLIs
# ship in the runtime; managed tools and account homes live in the data volume.
# Runs as uid/gid 65532. Compose adds a read-only rootfs, dropped capabilities
# and no-new-privileges. Child confinement is enforced by the engine.
#
# Build from the repository root; signed releases use Dockerfile.release with
# GoReleaser's prebuilt binary. See deploy/compose/docker-compose.yml for startup.

# ---- web stage: build the React/Vite UI into the Go embed dir -----------------
# Pinned by digest; Dependabot's docker entry keeps the digest current.
FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS web
WORKDIR /src
# Node.js stopped bundling corepack in version 25, so this stage installs a pinned
# corepack and enables its pnpm shims only; corepack then runs the pnpm that
# web/package.json's packageManager names (lint:dockerfile-node-toolchain holds both rules).
RUN npm install -g corepack@0.34.6 && corepack enable pnpm
# Copy only what the web build needs first, for layer caching.
COPY web/package.json web/pnpm-lock.yaml ./web/
# pnpm applies web/package.json patchedDependencies during install, so their files come in with it.
COPY web/patches/ ./web/patches/
RUN cd web && pnpm install --frozen-lockfile
COPY web/ ./web/
COPY docs/editions.md ./docs/editions.md
# Vite creates core/internal/webui/dist from source, including its parent directories.
RUN cd web && pnpm run build

# ---- go stage: compile the single static binary with the UI embedded ----------
# A toolchain bump moves this tag and its digest together; with both present,
# docker pulls the digest.
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
# The full source comes in BEFORE `go mod download`. The go command reads go.work
# first and fails when a module it lists has no go.mod in this stage, so the stage
# loads the go.work the context really carries (the curated export ships a trimmed
# one) rather than a separate hand-kept list of module manifests.
# Accepted cache consequence: a change anywhere in the context also invalidates the
# module-download layer, not only the layers after it.
COPY . .
RUN go mod download
# Then the freshly built web bundle from the web stage, over the copied placeholder.
COPY --from=web /src/core/internal/webui/dist/ ./core/internal/webui/dist/
ARG VERSION
ARG COMMIT=none
# SOURCE_DATE_EPOCH (seconds since epoch) makes the embedded build date — and thus
# the binary — reproducible for a given commit. Defaults to 0 (1970) when unset.
ARG SOURCE_DATE_EPOCH=0
# First-party connector plugins into the go:embed dir BEFORE the engine build —
# same canonical script as `task build:connectors` and the goreleaser wrapper
# (E1: skipping this shipped images whose serve warned "connector not
# embedded in this build" for every plugin source, the claude source included).
# Host platform == image platform here (no cross-build in this Dockerfile).
RUN bash scripts/build-connectors.sh
RUN VERSION_LDFLAGS="$(sh scripts/build-ldflags.sh "${VERSION}" "${COMMIT}")" && \
    go build -trimpath \
      -ldflags "-s -w -buildid= ${VERSION_LDFLAGS}" \
      -o /out/olivares ./cmd/olivares

# ---- final stage: non-root agent runtime ----------------------------------
# Runtime support only; agent CLIs are installed by Olivares into the data volume. From its
# first FROM to the shell profile this is Dockerfile.release's runtime block, AlmaLinux 10 (its
# x86_64_v2 build on amd64: the image needs an x86-64-v2 CPU); scripts/check-runtime-base.sh
# holds the two together.
FROM --platform=linux/amd64/v2 quay.io/almalinuxorg/almalinux:10@sha256:498b0b31dab82c3be22ac50efb8bf865adce85576495da20de8cedc48b29eec6 AS base-amd64
FROM --platform=linux/arm64 quay.io/almalinuxorg/almalinux:10@sha256:498b0b31dab82c3be22ac50efb8bf865adce85576495da20de8cedc48b29eec6 AS base-arm64
# hadolint ignore=DL3006
FROM base-${TARGETARCH} AS base
# The runtime is built on a stage of its own that copies the base whole. AlmaLinux's x86_64_v2
# image says "variant: v2" in its configuration; an image built directly on it carries that into
# the manifest list, and a Docker that asks for plain linux/amd64 then finds no entry (1.0.0's
# first image: "no matching manifest for linux/amd64" on Docker 29.4). Files keep their owners,
# modes and capabilities through the copy; the base's LANG is declared again below.
FROM scratch
COPY --from=base / /
ENV LANG=C.utf8
# Every package comes from AlmaLinux's BaseOS and AppStream, signed and checked by dnf, but
# two, each from its own signed repository whose key is pinned here by content and used for
# that one package: htop, which the RHEL family ships only in EPEL (a person's terminal uses
# it, INSTALL.md), and gh, from GitHub's own repository as the Debian image took it (EPEL's
# gh is older than the floor below). GitHub's key file also holds its expired 2022 key; gh
# is signed by 7F38BBB59D064DBCB3D84D725612B36462313325. EPEL is per architecture: on the x86_64_v2
# build epel-release installs AlmaLinux's own EPEL rebuild for x86_64_v2 (epel-release-almalinux-altarch,
# signed by AlmaLinux's EPEL AltArch key); on aarch64 it is Fedora's EPEL (key 7D8D15CBFC4E62688591FB2633D98517E37ED158).
# Each key file is pinned by its sha256; both repositories are named epel. Node.js 24, the LTS line, is AppStream's nodejs24,
# whose programs are node-24, npm-24 and npx-24: node, npm and npx name them. catatonit is
# AppStream's container init (podman's own).
# hadolint ignore=DL3041
RUN dnf -y upgrade --refresh \
    && dnf -y install --setopt=install_weak_deps=False \
       ca-certificates git python3 vim-enhanced less procps-ng curl jq iproute tar gzip findutils \
       which hostname openssh-clients openssh-server nmap-ncat catatonit nodejs24 nodejs24-npm shadow-utils passt slirp4netns bubblewrap \
    && dnf -y install --setopt=install_weak_deps=False epel-release \
    && case "$(uname -m)" in \
         x86_64) key=/etc/pki/rpm-gpg/RPM-GPG-KEY-AlmaLinux-10-EPEL-AltArch \
                 sum=02edf9ce49dd1a000af1176552ba4a9dcfffbf00219efe17d4c996ee7e0545d0 ;; \
         aarch64) key=/etc/pki/rpm-gpg/RPM-GPG-KEY-EPEL-10 \
                  sum=de390fc168eae5ab2852e9e93d34a0b9ddf05cf9ce90ee28d97de26a4b1f6b93 ;; \
         *) echo "no pinned EPEL key for $(uname -m)" >&2; exit 1 ;; \
       esac \
    && { test "$(sha256sum < "$key")" = "$sum  -" \
         || { echo "the EPEL key $key changed: check its fingerprint, then update its sha256" >&2; exit 1; }; } \
    && dnf -y install --setopt=install_weak_deps=False --setopt=epel.gpgcheck=1 \
       --repo=baseos --repo=appstream --repo=epel htop \
    && dnf -y remove epel-release \
    && curl -fsSL -o /etc/pki/rpm-gpg/githubcli-archive-keyring.asc \
       https://cli.github.com/packages/githubcli-archive-keyring.asc \
    && { test "$(sha256sum < /etc/pki/rpm-gpg/githubcli-archive-keyring.asc)" = \
         "cec6e9ed82d3949ca5f4428cc968b41ef5e7416cb3653cdfc2a421977663bbfd  -" \
         || { echo "the GitHub CLI key changed: check its fingerprints, then update its sha256" >&2; exit 1; }; } \
    && printf '%s\n' '[gh-cli]' 'name=GitHub CLI' 'baseurl=https://cli.github.com/packages/rpm' 'enabled=1' \
       'gpgcheck=1' 'gpgkey=file:///etc/pki/rpm-gpg/githubcli-archive-keyring.asc' > /etc/yum.repos.d/gh-cli.repo \
    && dnf -y install --setopt=install_weak_deps=False --repo=gh-cli gh \
    && for t in node npm npx; do ln -s "/usr/bin/$t-24" "/usr/local/bin/$t" || exit 1; done \
    && dnf clean all \
    && rm -rf /var/cache/dnf /var/log/dnf* /var/log/hawkey.log \
    && groupadd --gid 65532 olivares \
    && useradd --uid 65532 --gid 65532 --home-dir /var/lib/olivares/home --no-create-home --shell /bin/sh olivares \
    && install -d -o 65532 -g 65532 -m 0700 /var/lib/olivares /var/lib/olivares/home
# The dnf layer above must carry AlmaLinux's updates of its build day. A cached layer from
# before the last ca-certificates update (2026.2.92_v9.0.319-100.3.el10_2) fails here instead
# of shipping; raise the floor with the next ca-certificates advisory.
RUN floor() { [ "$(rpm --eval "%{lua: print(rpm.vercmp('$2', '$3'))}")" -ge 0 ] || \
      { echo "$1 $2 is older than $3: rebuild without a cached dnf layer" >&2; exit 1; }; }; \
    floor ca-certificates "$(rpm -q --qf '%{version}-%{release}' ca-certificates)" 2026.2.92_v9.0.319-100.3.el10_2; \
    floor sqlite-libs "$(rpm -q --qf '%{version}-%{release}' sqlite-libs)" 3.46.1-8.el10_3; \
    floor npm "$(NODE_DISABLE_COMPILE_CACHE=1 npm --version)" 11.21.3; \
    floor gh "$(rpm -q --qf '%{version}' gh)" 2.103.3; \
    test "$(node --version | cut -d. -f1)" = v24
COPY --from=ghcr.io/astral-sh/uv:0.13.5@sha256:32a7bb39b496babbd997b0a39a4d66c126bdaf5661b302bf6f06abda8deca6ff /uv /uvx /usr/local/bin/
COPY packaging/container/uv-LICENSE-MIT.txt /usr/share/doc/uv/LICENSE-MIT
COPY modules/documents/requirements.txt /usr/share/olivares/documents/requirements.txt
COPY modules/documents/MarkItDown-LICENSE.txt /usr/share/doc/markitdown/LICENSE
# UV_NO_CACHE for this step only: uv venv would otherwise leave its cache in /root/.cache, which is
# a build leftover, not part of the image.
RUN export UV_NO_CACHE=1 && uv venv --python /usr/bin/python3 /usr/lib/olivares/markitdown \
    && uv pip install --no-cache --only-binary=:all: --python /usr/lib/olivares/markitdown/bin/python3 --require-hashes \
       -r /usr/share/olivares/documents/requirements.txt \
    && /usr/lib/olivares/markitdown/bin/python3 -c "$(printf '%s\n' \
       'import csv, email, pathlib, re, shutil, sys' \
       'from packaging.licenses import _spdx' \
       'SPDX_LICENSES = frozenset(_spdx.LICENSES)' \
       'SPDX_EXCEPTIONS = frozenset(_spdx.EXCEPTIONS)' \
       'NAME_RE = re.compile(r"^(license|copying|notice|third[_-]?party[_-]?notices|authors)", re.I)' \
       'TEXT_EXT = {"", ".txt", ".md", ".rst", ".apache", ".bsd", ".mit"}' \
       'COPYLEFT_RE = re.compile(r"(?<![a-z0-9])(?:(?:a|l)?gpl(?:v?\d|\b)|sspl(?:v?\d|\b)|gnu\s+(?:affero\s+|(?:library\s+or\s+)?lesser\s+|library\s+)?general\s+public\s+license|server\s+side\s+public\s+license)", re.I)' \
       'TOK_RE = re.compile(r"\(|\)|[^\s()]+")' \
       'LIC_REF_RE = re.compile(r"^(?:DocumentRef-[A-Za-z0-9.-]+:)?LicenseRef-[A-Za-z0-9.-]+$", re.I)' \
       'ADD_REF_RE = re.compile(r"^(?:DocumentRef-[A-Za-z0-9.-]+:)?AdditionRef-[A-Za-z0-9.-]+$", re.I)' \
       'PLACEHOLDER_LIC = {"UNKNOWN", "NONE", "NOASSERTION"}' \
       'def atom_allowed(atom):' \
       '    return not COPYLEFT_RE.search(atom)' \
       'def is_spdx_license(tok):' \
       '    if LIC_REF_RE.match(tok): return True' \
       '    low = tok.lower()' \
       '    if low.endswith("+"): low = low[:-1]' \
       '    return low in SPDX_LICENSES' \
       'def is_spdx_exception(tok):' \
       '    return bool(ADD_REF_RE.match(tok)) or tok.lower() in SPDX_EXCEPTIONS' \
       'def spdx_parse(expr):' \
       '    toks = TOK_RE.findall(expr.strip())' \
       '    if not toks: return None' \
       '    pos = [0]' \
       '    def peek(): return toks[pos[0]] if pos[0] < len(toks) else None' \
       '    def parse_or():' \
       '        val = parse_and()' \
       '        while peek() and peek().upper() == "OR":' \
       '            pos[0] += 1' \
       '            rhs = parse_and()' \
       '            val = val or rhs' \
       '        return val' \
       '    def parse_and():' \
       '        val = parse_atom()' \
       '        while peek() and peek().upper() == "AND":' \
       '            pos[0] += 1' \
       '            rhs = parse_atom()' \
       '            val = val and rhs' \
       '        return val' \
       '    def parse_atom():' \
       '        t = peek()' \
       '        if t is None or t == ")" or t.upper() in ("AND", "OR", "WITH"): raise ValueError("bad spdx")' \
       '        if t == "(":' \
       '            pos[0] += 1' \
       '            val = parse_or()' \
       '            if peek() != ")": raise ValueError("unclosed paren")' \
       '            pos[0] += 1' \
       '            return val' \
       '        if not is_spdx_license(t): raise ValueError("unknown spdx license")' \
       '        pos[0] += 1' \
       '        val = atom_allowed(t)' \
       '        if peek() and peek().upper() == "WITH":' \
       '            pos[0] += 1' \
       '            exc = peek()' \
       '            if exc is None or not is_spdx_exception(exc): raise ValueError("bad with exception")' \
       '            pos[0] += 1' \
       '            val = val and atom_allowed(exc)' \
       '        return val' \
       '    try:' \
       '        res = parse_or()' \
       '        return res if pos[0] == len(toks) else None' \
       '    except ValueError:' \
       '        return None' \
       'def metadata_allowed(exprs, raw_lics, clss):' \
       '    if exprs:' \
       '        return all(spdx_parse(e) is True for e in exprs)' \
       '    eff_lics = [v for v in raw_lics if v.strip() and v.strip().upper() not in PLACEHOLDER_LIC]' \
       '    if not eff_lics and not clss:' \
       '        return False' \
       '    has_valid_or = False' \
       '    for lic in eff_lics:' \
       '        parsed = spdx_parse(lic)' \
       '        if parsed is None:' \
       '            if not atom_allowed(lic): return False' \
       '        else:' \
       '            if not parsed: return False' \
       '            if any(t.upper() == "OR" for t in TOK_RE.findall(lic)): has_valid_or = True' \
       '    if has_valid_or: return True' \
       '    return all(atom_allowed(c) for c in clss)' \
       'def collect_wheel_licenses(site, out, markitdown_lic):' \
       '    out.mkdir(parents=True, exist_ok=True)' \
       '    rows, copied = [], 0' \
       '    for dist in sorted(site.glob("*.dist-info")):' \
       '        msg = email.message_from_string((dist / "METADATA").read_text(encoding="utf-8", errors="replace"))' \
       '        pkg = (msg.get("Name") or dist.name).strip()' \
       '        ver = (msg.get("Version") or "unknown").strip()' \
       '        expr = [v.strip() for v in (msg.get_all("License-Expression") or []) if v.strip()]' \
       '        raw_lic = [v.strip() for v in (msg.get_all("License") or []) if v.strip()]' \
       '        lic = [" ".join(v.split()) for v in raw_lic if "\n" not in v and len(v) <= 120 and v.upper() not in PLACEHOLDER_LIC]' \
       '        cls = [v.strip() for v in (msg.get_all("Classifier") or []) if v.startswith("License ::")]' \
       '        declared = " ; ".join(expr or lic or cls) or "UNKNOWN"' \
       '        if not metadata_allowed(expr, raw_lic, cls):' \
       '            sys.exit(f"disallowed wheel license for {pkg}=={ver}: {declared}")' \
       '        dest, files = out / f"{pkg}-{ver}", []' \
       '        rec = dist / "RECORD"' \
       '        if rec.is_file():' \
       '            with rec.open(encoding="utf-8", errors="replace", newline="") as fh:' \
       '                for row in csv.reader(fh):' \
       '                    if not row or not row[0]: continue' \
       '                    rel = pathlib.PurePosixPath(row[0])' \
       '                    if rel.is_absolute() or ".." in rel.parts: continue' \
       '                    in_dist = rel.parts[0] == dist.name and len(rel.parts) > 1 and (rel.parts[1].lower() == "licenses" or NAME_RE.match(rel.name))' \
       '                    in_pkg = rel.parts[0] != dist.name and rel.suffix.lower() in TEXT_EXT and (NAME_RE.match(rel.name) or any(p.lower() in ("licenses", "build_licenses") for p in rel.parts[:-1]))' \
       '                    if not (in_dist or in_pkg): continue' \
       '                    src = site / rel' \
       '                    if not src.is_file() or src.is_symlink(): continue' \
       '                    sub = pathlib.PurePosixPath(*rel.parts[1:]) if rel.parts[0] == dist.name else rel' \
       '                    dst = dest / sub' \
       '                    dst.parent.mkdir(parents=True, exist_ok=True)' \
       '                    shutil.copy2(src, dst)' \
       '                    files.append(str(sub)); copied += 1' \
       '        if pkg.lower() == "markitdown" and not files:' \
       '            dest.mkdir(parents=True, exist_ok=True)' \
       '            shutil.copy2(markitdown_lic, dest / "LICENSE")' \
       '            files.append("LICENSE"); copied += 1' \
       '        rows.append((pkg, ver, declared, ",".join(sorted(files)) or "(METADATA only)"))' \
       '    if not rows or copied == 0:' \
       '        sys.exit(f"python wheel license collection failed: wheels={len(rows)} copied={copied}")' \
       '    (out / "MANIFEST.tsv").write_text("package\tversion\tdeclared_license\tlicense_files\n" + "\n".join("\t".join(r) for r in rows) + "\n", encoding="utf-8")' \
       'if __name__ == "__main__":' \
       '    site = next(pathlib.Path("/usr/lib/olivares/markitdown/lib").glob("python*/site-packages"))' \
       '    collect_wheel_licenses(site, pathlib.Path("/usr/share/doc/olivares/third-party/python-wheels"), pathlib.Path("/usr/share/doc/markitdown/LICENSE"))' \
       )"

# ssh reads only its main file here. A confined session reaches an SSH host only through the
# session proxy's CONNECT tunnel (HTTPS_PROXY names the proxy); without it (an unconfined
# session) ssh connects directly. In the session's user namespace root's files belong to
# nobody, and ssh refuses every included file it does not own, so AlmaLinux's drop-ins
# (50-redhat.conf, which includes the crypto policy's file) go, and this file holds the settings
# Debian's had (SendEnv, HashKnownHosts, GSSAPIAuthentication).
RUN rm -f /etc/ssh/ssh_config.d/*.conf \
    && printf '%s\n' \
      'Host *' \
      '    SendEnv LANG LC_*' \
      '    HashKnownHosts yes' \
      '    GSSAPIAuthentication yes' \
      'Match exec "printenv HTTPS_PROXY | grep -q ."' \
      '  ProxyCommand ncat --proxy "$(echo "$HTTPS_PROXY" | cut -d/ -f3)" --proxy-type http %h %p' \
      > /etc/ssh/ssh_config
COPY packaging/container/bashrc.sh /etc/olivares-bashrc
# Last in AlmaLinux's /etc/bashrc, after the profile.d scripts it reads (colorls.sh aliases ll
# its own way), as the appliance installs the same file as /etc/profile.d/olivares-shell.sh.
RUN printf '%s\n' '. /etc/olivares-bashrc' >> /etc/bashrc
# The profiles a container needs to start sessions, which `docker run` reads from the
# verified image (INSTALL.md, Docker); Compose reads the same files from deploy/.
COPY deploy/seccomp/olivares-sessions.json deploy/apparmor/olivares-sessions.conf /usr/share/olivares/
# A writable home is required for npm/npx and uvx on Compose's read-only rootfs.
# Per-account homes are set by the product when launching subscription tools.
ENV HOME=/var/lib/olivares/home
# The directory the CMD serves, so a bare `olivares first-boot` (or any data-dir default) finds it.
ENV OLIVARES_DATA_DIR=/var/lib/olivares
WORKDIR /var/lib/olivares
# OCI labels for provenance (cosign/SBOM tooling and registries read these).
LABEL org.opencontainers.image.title="olivares" \
      org.opencontainers.image.description="Olivares AI Community: one AI server for several people. Run Claude Code, Antigravity, OpenCode, Codex and local models on a Linux machine you own, and work with them from the browser." \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      ai.olivares.image.cpu-floor.amd64="x86-64-v2" \
      org.opencontainers.image.source="https://github.com/olivaresai/olivares" \
      org.opencontainers.image.vendor="Olivares AI" \
      io.artifacthub.package.license="AGPL-3.0-only" \
      io.artifacthub.package.category="ai-machine-learning" \
      io.artifacthub.package.keywords="claude-code,codex,opencode,coding-agents,self-hosted"
COPY --from=build /out/olivares /usr/local/bin/olivares
# Seed the named-volume mountpoint with the runtime uid and a private mode. On a
# fresh Docker volume the engine otherwise receives a root-owned directory and
# the non-root process cannot create its SQLite/TLS/audit state.
COPY --chown=65532:65532 --chmod=0700 packaging/container/data-dir/ /var/lib/olivares/
# The shipped backup service (deploy/compose/docker-compose.backup.yml) runs as this
# image's user and writes bundles to the `olivares-backups` named volume at /backups.
# Seed that mountpoint the same way, or a fresh volume is root-owned and unwritable.
COPY --chown=65532:65532 --chmod=0700 packaging/container/data-dir/ /backups/
# The licence travels INSIDE the image. Until 2026-08-04 it did not: the OCI images
# carried an org.opencontainers.image.licenses LABEL and no licence TEXT, so the main
# distribution path handed an operator an AGPL binary with neither the grant that lets
# them run it nor the warranty disclaimer that protects everyone who wrote it. A label
# is metadata; AGPL sections 4 and 5 ask for the document.
COPY LICENSE NOTICE LICENSING.md DISCLAIMER.md /usr/share/doc/olivares/
COPY LICENSES /usr/share/doc/olivares/LICENSES
# The seeded volume and engine use the same non-root uid/gid.
USER 65532:65532
# EXPOSE documents the ports; serve owns the dual-stack listener defaults.
EXPOSE 8443 8444
# The engine is no init: catatonit as PID 1 reaps the orphans a session leaves (a process
# the kernel gives to init after its parent ends), which would otherwise stay zombies for the
# life of the container. In the image, so docker run, Compose and Kubernetes get it without a
# flag; it also reaps as a subreaper when a runtime's own init is PID 1. The engine, built for
# the x86-64 baseline, starts first: on a processor below x86-64-v2 it says so and the container
# stops (catatonit, like every program of this userland, would stop in glibc's own check);
# otherwise it replaces itself with catatonit, which keeps PID 1.
ENTRYPOINT ["/usr/local/bin/olivares", "__cpu-floor", "x86-64-v2", "/usr/libexec/catatonit/catatonit", "--", "/usr/local/bin/olivares"]
CMD ["serve", "--data-dir", "/var/lib/olivares"]
