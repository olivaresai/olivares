---
title: "Change the port and the certificate"
description: >-
  Move the console from port 8443 to 443 or any other port, serve your company's
  certificate (one name, a wildcard or a Let's Encrypt chain) or go back to the
  server's own, put nginx in front, and get back from the host if the console
  becomes unreachable.
---

By default the server listens on **port 8443** and serves a certificate from
**its own authority**, which each device trusts once from the server's `/trust`
page. You can change either one alone: a new port keeps the certificate, and a
new certificate keeps the port.

Both changes need system administration and require **Settings › Sign-in › Extra
check for administrative actions** to be set to an authenticator code or a
passkey first; without it the server refuses the change. Sign in with
`olivares login` before running the CLI commands below. Every change is recorded
in the audit log.

## Change the port

**In the console:** Settings › Server address › Port. Type the port, for
example `443`, choose **Save and restart** and confirm. The server first checks
that it can listen there. Then it saves the port and restarts. The console
waits until the server answers on the new address and opens the same page
there.

**From the CLI:**

```sh
olivares port show
olivares port set 443
olivares port set 0     # back to the deployment's port, 8443 by default
```

The port is stored with the server's settings. It survives a restart and an
upgrade, and you edit no unit file or environment file. If you saved a server
address on the old port, for example `https://ai.example.lan:8443`, it moves to
the new port. So do the certificate's name, the passkeys' origin and
invitation links. Passkeys made before the change keep working, because a
passkey belongs to the server's name, not to its port. `olivares port set`
also moves the CLI's own saved sign-in. On the server, `olivares readyz` and
`olivares doctor` read the new port from the server's own record.

The server refuses a port it cannot listen on and keeps the one it has:

| You typed | The server says |
|---|---|
| `70000`, `abc` | The console accepts ports from 1 to 65535. |
| `0` | The console cannot save zero. The CLI command `olivares port set 0` or `PUT /v1/server/port` with `{"port": 0}` restores the deployment’s port. |
| a port another program uses, or 8444 (its own gRPC port) | in use |
| a port below 1024 on an install that does not allow it | not permitted (see below) |

If a later start cannot use the saved port, for example because another
program took it while the server was stopped, the server listens on 8443
instead. Settings › Server address then says why.

`--listen` keeps naming the interface. If your deployment passes a `--listen`
with another port than 8443, for example `OLIVARES_EXTRA_ARGS="--listen=:9443"`,
that port wins: the console and the CLI say so and change nothing. Remove it
from `/etc/olivares/olivares.env` to manage the port from the console.

## Ports below 1024, per install

Ports below 1024, 443 among them, need a permission the engine has or lacks
depending on how it was installed:

- **deb and rpm:** the service unit gives the engine alone the permission to
  bind them (`CAP_NET_BIND_SERVICE`); nothing the engine starts inherits it.
  `olivares port set 443` works.
- **OpenRC (Alpine):** the service has no such permission, so the server
  refuses a port below 1024. Use a port from 1024 up, or a reverse proxy.
- **Container:** the server keeps listening on 8443 inside; people reach the
  port the container publishes. Change the mapping, for example
  `docker run -p 443:8443` or `"443:8443"` under `ports:` in Compose, and set
  `OLIVARES_PUBLIC_URL=https://<name>`. The console and `olivares port set`
  say so and change nothing. See [Deploy with Docker](/how-to/docker-deployment/).
- **The Olivares AI Server image:** the console stays on 8443, and port 443 already reaches
  it through the firewall's redirect. The port cannot be changed there yet.

## Change the certificate

**In the console:** Settings › Server address › Certificate › Upload. Give the
certificate chain and its private key, both PEM. **From the CLI:**

```sh
olivares certificate show
olivares certificate upload --cert chain.pem --key server-key.pem
olivares certificate revert --yes
```

The server checks that the key matches and is strong enough, that the
certificate is valid now and names the server address, and that the chain
reaches an authority. Then it serves it with no restart. A failed check
changes nothing.

- **One name:** a certificate for `ai.example.lan` when the server address is
  `https://ai.example.lan`.
- **A wildcard:** a certificate for `*.example.lan` covers
  `https://ai.example.lan`.
- **Let's Encrypt or another public authority:** upload `fullchain.pem` (the
  server's certificate first, then the intermediates) and `privkey.pem`. When
  you renew it, upload the new pair the same way.

**Revert** sets the uploaded pair aside and serves the server's own authority
again, with no restart. Devices that trust only your company's authority warn
until they trust the server's own from `/trust`.

## Let the server renew its certificate

If your DNS provider is one the server supports, the server can obtain a
certificate for its own address from Let's Encrypt (or another ACME authority)
and renew it 30 days before it expires. It proves the name with a TXT record
that your DNS provider publishes, so it needs no public port. Cloudflare is the
provider supported today, with an API token that can edit the DNS records of
your zone.

Before you start, save the server address people type, as an `https` name, in
Settings › Server address. The certificate must name that address. A deployment
that sets its own pair with `--tls-cert` and `--tls-key` keeps it: change it
there.

**In the console:** Settings › Server address › A certificate the server renews
by itself. Give the contact address, the DNS provider and its token, then
choose **Save and obtain a certificate**. The token is a password field and is
never shown again. **From the CLI:**

```sh
olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
olivares certificate acme show
olivares certificate acme remove --yes
```

`--token-file -` reads the token from standard input. It is never an argument
of the command. `--directory` names the `https` address of another ACME
authority; without it the server uses Let's Encrypt. Without `--token-file`
the token stored before is kept.

- Saving needs system administration and the extra check for administrative
  actions (Settings › Sign-in). The token goes to the sealed
  secret store and is never answered, logged or audited.
- Saving obtains a certificate at once. The server serves the new one only
  after the authority has issued it and the server has checked it. `olivares certificate acme show` says how the last attempt went.
- Every day the server asks whether the certificate it serves is due, and
  renews it 30 days before it expires. Each issue is on the system ledger.
- **Stop renewing** (or `acme remove --yes`) forgets the settings and the token.
  The certificate served now stays until it expires. `olivares certificate
  revert --yes` serves the server's own authority again.

## Behind a reverse proxy

The TLS listeners enable HTTP/2. The oldest package tested is nginx 1.22.1 on Debian 12. The same file passes `nginx -t` with nginx 1.24.0 on Ubuntu 24.04.

[`deploy/reverse-proxy/nginx.conf`](https://github.com/olivaresai/olivares/blob/main/deploy/reverse-proxy/nginx.conf)
is a complete example: nginx terminates TLS on 443 with your certificate and
passes every request to the server on `127.0.0.1:8443`. The server's tests
send exactly the headers this file sets. On the server:

1. Keep it to its own machine: `OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"`.
2. Save the server address people type, **with no port**:
   `https://olivares.example.com`, in Settings › Server address or as
   `OLIVARES_PUBLIC_URL`. Passkeys are made and used at that exact address.
3. Set `OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32`. The server accepts
   `X-Forwarded-Host`, `X-Forwarded-Proto` and `X-Forwarded-For` from
   connections with that source address. Other local processes with access
   to the same loopback listener share that trust. On a shared host, enable
   this setting only when network isolation or access controls restrict
   connections to the listener to nginx.

If sign-in says that this server does not trust the reverse proxy, the server's log names the
address the proxy connects from. Add it to `OLIVARES_LOGIN_TRUSTED_PROXIES` and restart the
server.

A proxy in a container can also connect to the server over plain HTTP: see
[The proxy runs in a container](/how-to/docker-deployment/#the-proxy-runs-in-a-container).

Do not change the server's port when a proxy is in front: change the proxy.

## If the console becomes unreachable

On the server, stop the engine, run the repair and start the engine again:

```sh
sudo systemctl stop olivares
sudo -u olivares olivares admin address --data-dir /var/lib/olivares --actor "$USER" --reason "read the address"
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --port 0 --actor "$USER" --reason "console unreachable" --yes
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --revert-certificate --actor "$USER" --reason "wrong certificate" --yes
sudo systemctl start olivares
```

With no flag it shows the address the last start served and the saved port
and address. `--port 0` goes back to the deployment's port, and
`--revert-certificate` serves the server's own authority again. Each repair is
audited with the `--actor` and `--reason` you give.
