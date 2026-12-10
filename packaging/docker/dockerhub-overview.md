# Olivares AI

**Ground truth for enterprise AI.** Integrate, manage and secure AI in your enterprise.
One ground truth: Claude Code at the deepest level, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI, and any ACP agent alongside. A self-hosted engine that gives your AI the context,
resource access and managed sessions to work in a real organization, and gives you the
granular permissions, policies, budgets and tamper-evident audit evidence to run it across
your infrastructure, shipped as **one static binary** with the web console embedded.

- **Source & docs:** https://github.com/olivaresai/olivares
- **Documentation:** https://olivares.ai/docs
- **License & editions:** AGPL-3.0-only (Olivares AI Community) + Apache-2.0 (connector SDK). Commercial licensed editions (Olivares AI Engineer, Olivares AI Business, and Olivares AI Enterprise) add commercial capabilities on top under a commercial exception. See `LICENSING.md` and `docs/editions.md` in the repository.

---

## Supported tags

Images are multi-arch (`linux/amd64`, `linux/arm64`) unless noted. Pull by an immutable
version tag or a digest in production; never rely on `latest` for a reproducible deploy.

| Tag | Contents | Architectures |
|-----|----------|---------------|
| <!-- release -->`1.0.1`<!-- /release -->, `latest` | Base engine + embedded web console | amd64, arm64 |

FIPS and STIG images are available through the Olivares AI Business deployment channel.

**This is the official registry for Olivares AI.** Releases are built and signed on GitHub
Container Registry and published here **by digest** with `cosign copy`, so the layers, cosign
signatures and in-toto attestations (SBOM, OpenVEX, SLSA provenance) are identical. `ghcr.io/olivaresai/olivares` is kept as the **fallback** coordinate: the same
digest, and no rate limit on anonymous pulls, which is what to reach for if Docker Hub's
anonymous-pull limit affects a CI node or a large fleet (or just `docker login` first).

## Run it: secure by default

Production listeners are TLS-on-by-default; the host mapping below publishes them on loopback only. First boot prints a one-time
setup token and there are no default credentials. Mount a persistent data volume:

<!-- release -->
```sh
docker pull olivaresai/olivares:1.0.1 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' olivaresai/olivares:1.0.1) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.1 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 127.0.0.1:8443:8443 -p 127.0.0.1:8444:8444 \
  -v olivares-data:/var/lib/olivares \
  --user 65532:65532 --read-only --tmpfs /tmp --cap-drop ALL \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  "$img" \
  serve --listen 0.0.0.0:8443 --grpc-listen 0.0.0.0:8444 --data-dir /var/lib/olivares
```
<!-- /release -->

(Inside the container the engine must listen on every interface, which is its default,
written out here; the `-p 127.0.0.1:…` host mapping keeps it loopback-only on the host.)

The block checks the signature of the digest you just pulled with cosign (which must be
installed) and stops if the check fails. It then runs the image by that digest, not by the tag.
The first `docker run` reads the session seccomp profile from the image: Docker's default profile
plus the user, network and mount namespaces a session confines its agent tool in. On hosts whose
AppArmor restricts user namespaces (Debian 13, Ubuntu 24.04 and later), the next lines load the
session AppArmor profile the image ships, with `sudo`, and select it.

Open `https://127.0.0.1:8443` and read the one-time first-boot setup token from the logs
(`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`, or mint a fresh
token with `docker exec olivares olivares first-boot --data-dir /var/lib/olivares --new-token`).
To install the container's local certificate authority in a browser or client, open the `/trust`
page (`https://127.0.0.1:8443/trust`, or `https://<host>:8443/trust` when published on a hostname).
The data directory holds the SQLite store, the append-only audit signing key and the TLS material. Back it up and protect it.

## Explore the demo (evaluation)

A synthetic estate on loopback, plaintext: the console, API and audit ledger are the real
product; only the data is seeded. Never for real data:

```sh
docker run --rm -p 127.0.0.1:8443:8443 --tmpfs /data:uid=65532,gid=65532 \
  olivaresai/olivares:latest \
  serve --seed-demo --insecure --listen 0.0.0.0:8443 --data-dir /data
```

Open `http://127.0.0.1:8443` and log in with the demo credentials printed in the boot banner.

For Docker Compose (single-node SQLite, multi-tenant Postgres, and a DR backup profile)
and Kubernetes/Helm, see the deployment guides in the repository under `deploy/` and the
documentation site.

## Verify the image

Every image is signed keylessly (Sigstore/cosign) and carries SBOM and SLSA Build L3
provenance attestations, all preserved on this registry by digest:

<!-- release -->
```sh
cosign verify olivaresai/olivares:1.0.1 \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```
<!-- /release -->

Full verification (SBOM, OpenVEX, SLSA) is documented at
https://github.com/olivaresai/olivares/blob/main/docs/RELEASE-VERIFICATION.md

## Security

Report vulnerabilities privately to `security@olivares.ai`, never a public issue.
See `SECURITY.md` in the repository.
