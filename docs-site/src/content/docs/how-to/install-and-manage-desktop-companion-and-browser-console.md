---
title: "Install and manage the browser console and desktop/mobile PWA access"
description: >-
  Use the Olivares AI browser console and installable PWA across workstations,
  phones, and tablets: trust the server's HTTPS authority from /trust, connect
  over LAN, VPN, or an SSH tunnel, keep sessions running across devices, and
  review approvals on mobile.
---

Olivares AI runs on your server and is operated from a browser - no separate desktop binary or local agent runtime needs to be installed on employee workstations. Every edition includes the browser console, `/trust` onboarding, session management, and personal approvals.

:::note[Edition boundaries]
- **Every edition (Community, Engineer, Business):** browser console, installable Progressive Web App (PWA), `/trust` certificate onboarding, sessions, terminals, file/Git views, and your own approvals.
- **Olivares AI Engineer & Business:** **Session cockpit** (multiple sessions side by side, live terminal panes, and approving the next step from the grid).
- **Olivares AI Business:** live session sharing with named guests and fleet-wide managed workstation settings.
:::

## 1. Establish HTTPS trust on every device (`/trust`)

By default, the server listens on **port 8443** and presents a certificate signed by its own `Olivares AI local CA` (unless you uploaded a company certificate or passed `--tls-cert` and `--tls-key`). Never click through browser TLS warnings - browsers block passkeys and service-worker/PWA installation on untrusted origins.

1. Open `https://<server-name>:8443/trust` from the workstation, phone, or tablet. The page detects the client platform (Windows, macOS, Linux, Firefox, Android, or iOS) and displays step-by-step instructions.
2. Compare the **SHA-256** (and **SHA-1** on Windows) fingerprint shown on `/trust` against the fingerprint printed on the server's startup panel (`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` or `docker logs olivares`).
3. Download the public CA certificate (`GET /v1/server/ca.crt`) and install it into the OS or browser trust store. If you verify from a terminal first:

```sh
curl --insecure --output olivares-ca.crt https://<server-name>:8443/v1/server/ca.crt
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

If the fingerprints differ, stop and do not install the certificate. Once installed, restart the browser and open `https://<server-name>:8443` with a clean TLS lock.

If your server uses a company certificate signed by an enterprise or public CA (`olivares certificate upload --cert chain.pem --key server-key.pem` or **Settings › Server address › Certificate › Upload**), `/trust` reports that there is no local CA to install.

## 2. Install the console as a desktop or mobile PWA

The console ships a web app manifest (`/site.webmanifest`, `display: standalone`) and service worker (`/sw.js`). Installing it gives you a dedicated application window without browser tab clutter:

- **Desktop (Chrome / Edge):** open `https://<server-name>:8443`, select the **Install** icon in the address bar (or browser menu › **Cast, save, and share › Install page as app**), and confirm.
- **Desktop (Safari on macOS):** open **File › Add to Dock…** and confirm.
- **iPhone / iPad (Safari):** after trusting the local CA in **Settings › General › VPN & Device Management** and enabling full trust under **Settings › General › About › Certificate Trust Settings**, open `https://<server-name>:8443`, tap **Share › Add to Home Screen**.
- **Android (Chrome):** after installing the CA under **Settings › Security › Encryption & credentials › Install a certificate › CA certificate**, open `https://<server-name>:8443` and tap **Install app** (or **Add to Home screen**).

## 3. Connect over LAN, VPN, or an SSH tunnel

- **LAN and VPN:** ensure TCP port `8443` (or `443` if remapped with `olivares port set 443` or fronted by a reverse proxy) is reachable from client subnets and VPN pools. Port `8444` is only for gRPC telemetry collectors - browsers do not need it.
- **Passkeys and DNS names:** browsers only run WebAuthn passkey ceremonies on a DNS name with a dot (for example `ai.example.lan`), never on a bare IP address. Declare your DNS name with `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` or in **Settings › Server address**.
- **SSH tunnel fallback:** when reaching a server by IP address without a declared DNS name, forward port `8443` to loopback:

```sh
ssh -L 8443:127.0.0.1:8443 <user>@<server>
```

Open `https://localhost:8443`. The server's local CA always covers `localhost`, allowing both clean TLS and passkeys over the tunnel.

## 4. Maintain session continuity across workstations

Sessions execute inside OS-confined processes on the engine host, not in browser memory:

- Closing the browser or PWA window, locking your laptop, or switching from office desktop to home laptop leaves active agent turns running on the server.
- Reopen **Sessions** in the browser (or run `olivares session follow <session-name>` in a terminal) to reattach to live output and conversation history.
- Enable **browser notifications** on the **Home** or **Sessions** view so the desktop PWA alerts you when a turn completes or an agent pauses for approval.

## 5. Review and decide approvals from mobile or tablet

When a session runs in **Supervised** mode (under **What the agent may do**) or hits a policy approval gate, the tool call pauses on the server until a human decides:

1. Open the PWA on your phone or tablet and go to **Rules** (or open the waiting session directly).
2. Inspect the pending request: the exact command or file path, target reach, and the rule that triggered the pause.
3. Choose **Approve once** or **Deny** (optionally adding a reason note). On narrow screens, complex force-directed graphs (such as the capabilities wiring graph in Olivares AI Engineer) automatically degrade to a compact summary while keeping approval actions and **Interrupt** / **Stop** controls accessible.
4. From a terminal, the same queue can be answered with:

```sh
olivares session approve <session> <request-id>
olivares session deny <session> <request-id> --note "Restrict to staging workspace"
```

Unanswered requests fail closed when their server-side deadline expires.
