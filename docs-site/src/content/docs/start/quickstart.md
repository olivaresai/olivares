---
title: Quickstart
description: >-
  Install Olivares AI on a Linux server with two commands, open it from your own computer, and start the first session with Claude Code or another AI tool.
---

You need a Linux server where you can use `sudo`, and a computer with a browser.

## 1. Install it on the server

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

The first command installs the signed package and starts the service. The second prints a one-time setup token.

For Docker, Windows, macOS or a ready-made server image, see [other ways to install](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). To install for a whole company, see [install on your network](/how-to/install-on-your-network/).

**To try it without root**, run these commands instead, and leave the terminal open:

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` prints the address and the token. On Ubuntu 24.04 and later, the installer offers the signed package instead and asks before it runs `sudo`.

## 2. Open it from your computer

1. Open `https://<server>:8443`. The browser warns you, because the server signs its own certificate. The page `https://<server>:8443/trust` shows how to trust it once.
2. Paste the token, and type your email and a password. You are now the administrator.
<!-- olv-act: first-admin -->

## 3. Sign in to a tool

Open **AI tools**, install the tool you want and sign in with your own account. To use an API key or a local model, choose **Providers**: see [add a provider](/how-to/add-a-provider/).

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="The dialog that signs in to Claude Code: a button opens the sign-in page, and a field takes the code from that page.">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="The dialog that signs in to Claude Code: a button opens the sign-in page, and a field takes the code from that page.">

## 4. Start a session

1. Open **Sessions** and choose **New session**.
2. Choose the tool and a folder on the server.
3. Press **Start** and write what you want done.

The agent works on the server, so you can close the browser and come back. In the session, **Open terminal** gives you a terminal in the same folder, and **Changes** shows the diff.

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="A session: the conversation, each command and change, and the files that changed.">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="A session: the conversation, each command and change, and the files that changed.">

## If something stops you

- **The page does not open:** open TCP port 8443 in the firewall of the server.
- **`this server cannot confine sessions`:** the server is a Mac, or its Linux does not allow the confinement. On a Mac or Windows, run it in [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
- **Anything else:** run `olivares doctor` on the server, and tell us in [Discussions](https://github.com/olivaresai/olivares/discussions) where it stopped.

## Next

- [Install it for a team](/how-to/install-on-your-network/): the name, the certificate and the first people.
- [Check the signed record](/tutorials/zero-to-graph/) of what ran.
- [Back up and restore](/how-to/backup-and-restore/).
- [What each tool can do](/reference/supported-tools/), and [the limits](/start/honesty-and-limits/).
