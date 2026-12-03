---
title: Reach the console outside your LAN
description: Check the console's local exposure facts and use a private tailnet or named tunnel for remote access.
---

Open **Settings → Sign-in and security → Console access** as a system administrator.
The card reports the HTTP/HTTPS and gRPC listeners, local addresses, transport,
public URL and administrative step-up policy. `olivares doctor` adds a
`console-exposure` check from the saved startup record. With a saved CLI login
for this local engine, it also reads the current policy; otherwise it reports
the policy as `not read`. The authenticated API is `GET /v1/console/exposure`.

**External reachability is not verified.** A listener or declared URL does not
prove that a phone outside your network can reach the service. Compare the
reported listener addresses with the host's current sockets:

```sh
ss -ltn
```

Before saving a managed public URL, enable an authenticator code or passkey
under **Administrative step-up**. A policy of
`none` is refused. Step-up cannot be lowered to `none` while managed public
exposure remains recorded. Existing initial startup and its protected setup
journey keep working.

Choose the final HTTPS hostname before enrolling passkeys: passkeys are bound
to the relying-party hostname and may not work after that hostname changes.
Use an authenticator code for administrative step-up while configuring a new
address, then enroll a passkey from the final address.

## Private access through a tailnet

1. Install and sign in to a Tailscale client on the server and phone using your
   own tailnet account.
2. Configure [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve)
   to proxy the engine's local listener. Use a trusted HTTPS origin and validate
   its certificate; Serve's HTTPS hostname is the address the
   phone opens. Serve is private to your tailnet; Funnel makes a service public.
3. Check the route with `tailscale serve status`. Save the HTTPS address in
   **Console access → Public URL** if you want Olivares AI to advertise that address.
   Saving it records the address; restart the engine to apply it. Saving does
   not configure Tailscale. An explicit `--public-url` or `OLIVARES_PUBLIC_URL`
   takes precedence over the stored address.
4. On the phone, turn Wi-Fi off, keep Tailscale connected, and open that address.
   Sign in and start a session to check that live activity continues streaming.

The browser must trust the HTTPS certificate. On a supported mobile browser,
use **Install app** or **Add to Home Screen** to install the console PWA.

## Public access through a named Cloudflare Tunnel

Create a remotely managed named tunnel in your Cloudflare account, with a stable
HTTPS hostname routed to the engine's actual local listener. Configure origin
certificate trust in Cloudflare for that listener. Use a named tunnel: Cloudflare's
[Quick Tunnels do not support Server-Sent Events](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/),
which the console uses for live activity.

On an Olivares AI Server, run the connector with Docker Compose. The server images
carry Docker and its Compose plugin; Olivares AI does not install, start or
watch the container. The Compose file below is `docs/compose/cloudflared/compose.yaml`
in the Olivares AI source.

1. In a protected host session, create the root-owned directory
   `/var/lib/olivares-apps/cloudflared` with mode `0700`, and save the Compose
   file below in it as `compose.yaml`.
2. Provision the tunnel token through that session or a secret manager into
   `/var/lib/olivares-apps/cloudflared/tunnel-token`: a nonempty, regular,
   root-owned file with mode `0600`. Keep the token out of commands, environment
   variables, screenshots and logs.
3. Provision `/var/lib/olivares-apps/cloudflared/origin-ca.pem` in the same
   protected host session. Use the engine's public `tls.crt` for its default
   self-signed certificate, or the issuing CA bundle for a CA-signed certificate.
   This must also be a nonempty, regular, root-owned file with mode `0600`,
   not a symlink. Never copy or expose `tls.key`.
   The container mounts this public trust bundle read-only at
   `/run/certs/origin-ca.pem`. In the tunnel route's **Additional application
   settings → TLS**, set **CA Pool** to that mounted path and **Origin Server
   Name** to a DNS name or IP address in the engine certificate. Keep **Disable
   TLS certificate verification** off (`noTLSVerify=false`). See Cloudflare's
   [origin TLS parameters](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/).
4. Enable administrative step-up, then start the connector with
   `cd /var/lib/olivares-apps/cloudflared && sudo docker compose up -d`. The
   container reads the token from the read-only file at
   `/run/secrets/tunnel-token`; the token is not passed in arguments.
5. Save the tunnel's HTTPS hostname in **Console access → Public URL**. Restart
   the engine when the save response requires it.
6. Open the hostname from the phone on mobile data, sign in, and confirm live
   session activity before installing the PWA.

```yaml
name: olivares-cloudflared
services:
  app:
    image: docker.io/cloudflare/cloudflared@sha256:404528c1cd63c3eb882c257ae524919e4376115e6fe57befca8d603656a91a4c
    container_name: olivares-cloudflared
    restart: unless-stopped
    user: "0:0"
    network_mode: host
    command: ["tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:20241", "run", "--token-file", "/run/secrets/tunnel-token"]
    volumes:
      - type: bind
        source: ./tunnel-token
        target: /run/secrets/tunnel-token
        read_only: true
        bind:
          selinux: z
      - type: bind
        source: ./origin-ca.pem
        target: /run/certs/origin-ca.pem
        read_only: true
        bind:
          selinux: z
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

Cloudflare Tunnel [establishes outbound connections](https://developers.cloudflare.com/tunnel/concepts/).
The connector uses the host network and publishes no port. firewalld is the host
firewall; check its zones before and after starting it:

```sh
sudo firewall-cmd --list-all
```

No inbound rule is needed for the tunnel. `sudo docker compose down` stops and
removes the container and keeps the token and the public trust bundle; delete
them yourself when you retire the tunnel. Neither container state nor a saved
URL proves that the external route is working.

To remove the managed public URL, clear its field, save and restart. An explicit
startup public URL remains in effect until you change that startup option.
Removing the stored address does not stop an independently configured tailnet,
tunnel or reverse proxy; disable that route
through its own lifecycle as well.

Once a public URL has been saved, administrative step-up stays required, also
after the address is cleared or replaced. Running nodes may still use the earlier
address until restart, and clearing a field does not attest that an external
route stopped.
