---
title: "Install Olivares AI on your network"
description: >-
  Install Olivares AI on one machine of your network, open it from a second
  machine at https://<name>:8443 with no browser warning, trust the server's own
  certificate authority, and create the first administrator.
---

This page is for the person in IT who installs the server. It applies to every
edition. At the end, people on your network open the server from their own
computers and the first administrator exists.

You need one machine that stays on (the server), a second machine with a
browser, a name the second machine can use to reach the server, and the right to
install a certificate on the second machine. TCP port 8443 of the server must be
open from the second machine: the packages open nothing in a host firewall (step 2).

## 1. Choose the name people type

A browser accepts the server's certificate only for a name that the certificate
carries. With no declared address, the certificate names `localhost`, the
machine's host name, `<host name>.local` when the host name has no dot, and every
LAN address of the machine. With a declared address, it names `localhost`, the
loopback addresses and that one name or IP address.

If people will type the host name or the IP address, you can set nothing, with
one exception: a company certificate that you upload in **Settings**, **Certificate**
(step 3) needs the server's address to be declared first, and the console refuses the
upload with «The certificate has no server address to name yet» until it is. Declare the
address as below, or save it in **Settings**, **Server address**, before the upload. If they will
type another name, for example `ai.example.lan`, declare it before the first
start with `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443`. For a package, put
the line in `/etc/olivares/olivares.env`. For a container, pass it with `-e`: in
a container no interface carries the published address, so the certificate takes
the name only from this setting. The name must resolve to the server from the
second machine. Passkeys need a name with a dot, not an IP address, or a tunnel
(step 5).

You can still name the server later in **Settings**, then **Server address**.
The console asks «Save and restart?» first: saving drops open sessions and restarts the server. If the server's authority does not cover the new
name, the server makes a new authority and every device must trust it again, so
choose the name now.

## 2. Install on the server

Install from the signed package repository (`https://packages.olivares.ai`, OpenPGP fingerprint
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`).

For other systems, see [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). A new
`.deb` or `.rpm` install on a running systemd host starts the service itself and prints the
address to open, the SHA-256 of the server's certificate authority and the command below;
the other packages start nothing and print the start command. The service listens on every
interface: port 8443 for the console and the API, and port 8444 for the gRPC
listener that collectors use. Browsers need only 8443.

On a host with the package, make sure the service runs (`systemctl status olivares`; if the package
did not start it, `sudo systemctl enable --now olivares`), then mint the one-time setup token on your
terminal, as root (the journal, which other accounts than root can read, never shows it):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

For the container from [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker), read the same panel with
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`.

The panel shows the console address, the one-time setup token, and the SHA-256
and SHA-1 fingerprints of the server's own certificate authority. Keep the panel
for step 3. The token is shown once and the server stores only a hash of it.

If the server runs firewalld or ufw, open the ports for the other machines. On firewalld the
`.deb` and `.rpm` ship a service named `olivares`: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`.
On ufw the `.deb` ships a profile: `sudo ufw allow 'Olivares AI'`. The install message prints the
matching command when the firewall admits neither port, and `sudo olivares doctor` warns about it
(check `host-firewall`).

## 3. Trust the server's authority from the second machine

At first start the server makes its own certificate authority, named
`Olivares AI local CA`, and signs its certificate with it. The second machine
does not know that authority, so its browser warns. Do not click through the
warning. Download the authority file instead. It is public and needs no sign-in:

```sh
curl --insecure --output olivares-ca.crt https://<name>:8443/v1/server/ca.crt
```

`--insecure` is acceptable only because the next command checks the file:

```sh
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

The result must equal the SHA-256 line of the panel. Windows shows only the
SHA-1 fingerprint when it opens the file; compare that with the SHA-1 line. If
the values differ, stop. Then install the file as a trusted authority:

| System | Command |
| --- | --- |
| Windows, administrator terminal | `certutil -addstore -f Root olivares-ca.crt` |
| macOS | `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain olivares-ca.crt` |
| Debian, Ubuntu | `sudo cp olivares-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates` |
| Fedora, AlmaLinux | `sudo cp olivares-ca.crt /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust` |
| Chrome, Chromium on Linux (as each person; package libnss3-tools or nss-tools) | `certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt` |

Firefox keeps its own list of authorities: in **Settings**, **Privacy and
security**, under **Connection and software security**, open **Advanced
settings** and choose **Manage certificates**, then **Authorities**, **Import**
and the file. The import dialog does not show the fingerprint: press **View** to
see the certificate's SHA-256 fingerprint and compare it, then close that page
and select **Trust this CA to identify websites**. The console page at `/trust` lists the
steps for each system, including Android and iPhone. A company can install the
same file on every computer with a group policy or a device management profile.
Close the browser and open it again.

If your devices already trust the certificate authority of a certificate you
supply (`--tls-cert` and `--tls-key`, or an upload in **Settings**,
**Certificate**), the server has no authority of its own and `/trust` says there
is nothing to install. Skip this step. An upload needs the server address saved first
(step 1) and the extra check for administrative actions turned on; the chain must reach an
authority, so add the intermediate certificates and the company's root certificate if it is
not a public one.

## 4. Create the first administrator

From the second machine, open `https://<name>:8443`. There is no browser
warning. Enter the setup token, an email address and a password of at least 8
characters. The first administrator becomes the owner of the first organization.
The console signs the administrator in. A step named **Make the address safe**
then offers the certificate download again and, for a bare name or an IP
address, a link to name the server. Select **Continue** to open **Sessions**.

If the token is lost and no administrator exists yet, delete `setup.token` in the
data directory (`/var/lib/olivares` for a package) and restart the server. It
prints a new token. The token only opens first setup.

## 5. Use a passkey, by name or through a tunnel

Some acts ask for a passkey: the administrative step-up, when an administrator
chooses **Passkey** for it, and in Olivares AI Business the admin shell, in that
case and for a person whose account has a passkey. Otherwise the admin shell opens
with your password and a code from an authenticator app, at an IP address too; a
PIV card works in place of either. A browser runs a passkey ceremony only at a
name, never at an IP address, and only on a page with no certificate warning. Two
ways work:

- **A name.** Open the console at a name its certificate carries (step 1), from
  a computer that trusts the server's authority (step 3).
- **An SSH tunnel to the server's own loopback**, when people reach the server
  by its IP address, no console address is declared and neither
  `OLIVARES_WEBAUTHN_RPID` nor `OLIVARES_WEBAUTHN_ORIGINS` is set. On your own computer, keep this
  command running:

  ```sh
  ssh -L 8443:127.0.0.1:8443 <you>@<server>
  ```

  Then open `https://localhost:8443`. The server's certificate always names
  `localhost`, so once this computer trusts the server's authority there is no
  warning. Through the tunnel, the authority file comes from the server itself:
  `curl --insecure --output olivares-ca.crt https://localhost:8443/v1/server/ca.crt`,
  then install it as in step 3. The first-start panel prints this command with
  the server's port.

A passkey belongs to the address it was registered at. Register it under
**Settings**, **Sign-in**, at the address you will use: a passkey
registered at `localhost` works only through the tunnel, and one registered at
the name works only at the name.

Explicit `OLIVARES_WEBAUTHN_RPID` and `OLIVARES_WEBAUTHN_ORIGINS` overrides
take precedence: use one of the configured origins with a valid, trusted
certificate. An empty console address alone does not enable the tunnel.
Clear both overrides and restart before using the per-request tunnel path.

Without those overrides, when an address is declared (`OLIVARES_PUBLIC_URL`, `--public-url` or
**Server address**), passkeys work at that address only, and not through the
tunnel. When the declared address is an IP address, no passkey works anywhere:
declare a name, or clear the declaration and use the tunnel.

Do not use a public DNS service that turns an IP address into a name, such as
`sslip.io` or `nip.io`. Every lookup of that name sends your server's address to
a public resolver. Use a name of your own network, or the tunnel.

## 6. Let the server obtain a public certificate by ACME

When the server's name is in a public DNS zone, the server can obtain a
certificate from an ACME authority (Let's Encrypt unless you name another) and
renew it 30 days before it expires. It proves the name with a TXT record that
your DNS provider publishes, so the server needs no public port. In **Settings**,
**Server address**, **Certificate**, choose the DNS provider and fill in the
fields it asks for. From a terminal, `olivares certificate acme show` lists the
providers and their fields, and `olivares certificate acme set` saves them. The
credentials go to the sealed store and are never shown again. Changing them
needs the administrative step-up.

Each node keeps its own provider credentials, so two servers that share one
database never read or erase each other's. A single Cloudflare token stored for
the whole deployment stays in place: a node without credentials of its own still
reads it, and removing one node's settings does not erase it. `olivares
certificate acme show` names that token, when it was stored and the nodes known
to read it. Give each node its own credentials with `olivares certificate acme
set`; a node that has saved its own never reads the shared token again. Then
`olivares certificate acme retire-legacy-token` lists the nodes that still read
it, and the same command with `--yes` erases it for every node. The retirement
is audited. A node that stayed offline may be missing from the list, so move
every node first.

## Next

- [Your first hour](/how-to/first-hour/): sign in a tool, start a session in a
  folder, approve an action, stop and resume.
- [The server, for the sysadmin](/explanation/the-server-for-the-sysadmin/):
  what the server holds, who reaches it, backup and update.
- [Back up and restore](/how-to/backup-and-restore/).
