# Optional apps on an Olivares AI Server: Compose files

The Olivares AI Server images carry Docker with its Compose plugin ("The image recipe", the container runtime, in the Olivares AI Server repository's README).
The product does not install, start, stop or watch these apps; an administrator runs them with `docker compose`. Each
file pins its image by digest, the same digests the removed apps helper used, so a host that ran an app through
that helper keeps its data in the same directory under `/var/lib/olivares-apps/`.

| App | File | Directory on the host | Network |
| --- | --- | --- | --- |
| Cloudflare Tunnel | [cloudflared/compose.yaml](cloudflared/compose.yaml) | `/var/lib/olivares-apps/cloudflared` | outbound only, publishes no port |
| Nginx Proxy Manager | [nginx-proxy-manager/compose.yaml](nginx-proxy-manager/compose.yaml) | `/var/lib/olivares-apps/nginx-proxy-manager` | 80 and 443 on every address, admin UI on 127.0.0.1:81 |

Run each as root from its directory (root-owned, mode `0700`):

```sh
sudo install -d -m 0700 /var/lib/olivares-apps/APP
sudo install -m 0600 compose.yaml /var/lib/olivares-apps/APP/compose.yaml
cd /var/lib/olivares-apps/APP && sudo docker compose up -d
sudo docker compose ps          # state of the container
sudo docker compose down        # stops and removes the container; the files in the directory stay
```

To update an app, change the digest in its file to the release you checked and run `sudo docker compose up -d` again.

## Cloudflare Tunnel

The connector makes outbound connections only (host network, no published port), so no firewalld rule is needed. Its
token and the engine's public certificate are read from two files beside `compose.yaml`, mounted read-only:

- `tunnel-token`: the token of a remotely managed named tunnel, a nonempty, regular, root-owned file with mode `0600`.
  Write it from a protected host session or a secret manager; keep it out of commands, environment variables and logs.
- `origin-ca.pem`: the engine's public `tls.crt` (its default self-signed certificate) or the issuing CA bundle, also
  root-owned with mode `0600`. Never copy `tls.key`.

The route settings in Cloudflare (CA pool `/run/certs/origin-ca.pem`, origin server name, TLS verification on) and the
console's public URL are in the how-to "Reach the console outside your LAN"
(`docs-site/src/content/docs/how-to/remote-console.md`).

## Nginx Proxy Manager

The proxy publishes 80 and 443 on every address. Its admin UI is published on 127.0.0.1:81 only: reach it through SSH
forwarding, for example `ssh -L 8181:127.0.0.1:81 ADMIN@SERVER` and then `http://127.0.0.1:8181`. The SELinux policy
gives tcp 81 its own type (`olivares_app_admin_port_t`): Docker and the app bind it and SSH forwarding reaches it, while
an HTTPS client on the host, a person's terminal among them, does not.

Port 443 is taken on the image's firewalld zones: `olivares` and `olivares-management` forward 443/tcp to the product's
8443. Before the proxy can answer on 443, remove that forward from the zone your clients arrive in and open the web
services there, as root:

```sh
firewall-cmd --permanent --zone=olivares --remove-forward-port=port=443:proto=tcp:toport=8443
firewall-cmd --permanent --zone=olivares --add-service=http --add-service=https
firewall-cmd --reload
```

The product stays on `https://HOST:8443/`; point a proxy host at it with scheme `https`. Not measured yet: how Docker's
published ports and firewalld's zones combine on these images, and whether a published port survives
`firewall-cmd --reload`. Check from another machine after each change.
