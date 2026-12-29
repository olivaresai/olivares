---
title: "在你的网络上安装 Olivares AI"
description: >-
  在网络中的一台机器上安装 Olivares AI，从第二台机器通过 https://<name>:8443
  打开且不出现浏览器警告，信任服务器自己的证书颁发机构，并创建第一个管理员。
---

本页面向安装服务器的 IT 人员，适用于所有版本。完成后，网络中的人可以从自己的电脑打开服务器，并且已存在第一个管理员。

你需要一台持续开机的机器（服务器）、一台带浏览器的第二台机器、第二台机器用来访问服务器的名称，以及在第二台机器上安装证书的权限。
服务器的 TCP 端口 8443 必须能从第二台机器访问。软件包不会在主机防火墙中开放任何端口（第 2 步）。

## 1. 选择大家输入的名称

浏览器只会针对证书中包含的名称接受服务器的证书。未声明地址时，证书包含 `localhost`、机器的主机名、
主机名不含点时的 `<主机名>.local`，以及机器的每个局域网地址。声明地址后，证书包含 `localhost`、回环地址，
以及这一个名称或 IP 地址。

如果大家输入主机名或 IP 地址，可以不设置任何内容，但有一个例外：你在**设置**的**证书**中上传公司证书（第 3 步）之前，必须先声明服务器地址，否则控制台会以「The certificate has no server address to name yet」拒绝上传。请按下文声明地址，或在上传前于**设置**的**服务器地址**中保存。如果输入的是其他名称，例如 `ai.example.lan`，请在首次启动前用
`OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` 声明它。对于软件包，把这一行写入 `/etc/olivares/olivares.env`。
对于容器，用 `-e` 传入：在容器中没有任何网络接口带有已发布的地址，所以证书只会从这个设置中获取名称。
该名称必须能从第二台机器解析到服务器。通行密钥（passkey）需要带点的名称，不能是 IP 地址。

之后你仍可在**设置**的**服务器地址**中为服务器命名。控制台会先询问「Save and restart?」：保存会断开已打开的会话并重启服务器。如果服务器的证书颁发机构不覆盖新名称，
服务器会创建一个新的机构，每台设备都必须重新信任它，所以请现在就选好名称。

## 2. 在服务器上安装

通过已签名的软件包仓库（`https://packages.olivares.ai`，OpenPGP 指纹
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）安装：

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

请在 POSIX Shell（`bash`、`sh` 或 `zsh`，不支持 `fish`）中运行。

其他系统请遵循 [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md)。在运行中的 systemd 主机上全新安装 `.deb` 或 `.rpm` 时，软件包会自行启动服务，并打印要打开的地址、服务器证书颁发机构的 SHA-256 和下面的命令；其他软件包不会启动任何内容，并打印启动命令。服务监听所有网络接口：端口 8443 用于控制台和 API，端口 8444 用于采集器使用的 gRPC 监听器。浏览器只需要 8443。

在已安装软件包的主机上，确认服务正在运行（`systemctl status olivares`；如果软件包没有启动它，运行 `sudo systemctl enable --now olivares`），并以 root 身份在终端中生成一次性设置令牌（root 以外的账户也能读取的日志从不显示它）：

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

对于 [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) 中的容器，用
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'` 读取同一面板。

面板会显示控制台地址、一次性设置令牌，以及服务器自己的证书颁发机构的 SHA-256 和 SHA-1 指纹。请保留面板，第 3 步要用。
令牌只显示一次，服务器只保存它的哈希值。

如果服务器运行 firewalld 或 ufw，请为其他机器开放端口。在 firewalld 上，`.deb` 和 `.rpm` 提供了名为 `olivares` 的服务：`sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`。在 ufw 上，`.deb` 提供了一个配置文件：`sudo ufw allow 'Olivares AI'`。当防火墙两个端口都不放行时，安装消息会打印相应的命令，`sudo olivares doctor` 也会发出警告（检查项 `host-firewall`）。

## 3. 从第二台机器信任服务器的证书颁发机构

服务器在首次启动时创建自己的证书颁发机构，名为 `Olivares AI local CA`，并用它为自己的证书签名。第二台机器不认识这个机构，
因此浏览器会发出警告。不要点击跳过警告，而是下载该机构的文件。它是公开的，无需登录：

```sh
curl --insecure --output olivares-ca.crt https://<name>:8443/v1/server/ca.crt
```

只有因为下一条命令会校验该文件，`--insecure` 才是可以接受的：

```sh
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

结果必须与面板中的 SHA-256 行相同。Windows 打开文件时只显示 SHA-1 指纹，请与 SHA-1 行比较。如果数值不同，请停止。
然后把该文件安装为受信任的证书颁发机构：

| 系统 | 命令 |
| --- | --- |
| Windows，管理员终端 | `certutil -addstore -f Root olivares-ca.crt` |
| macOS | `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain olivares-ca.crt` |
| Debian、Ubuntu | `sudo cp olivares-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates` |
| Fedora、AlmaLinux | `sudo cp olivares-ca.crt /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust` |
| Linux 上的 Chrome、Chromium（以每个用户身份；软件包 libnss3-tools 或 nss-tools） | `certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt` |

Firefox 有自己的证书颁发机构列表：在**设置**的“隐私与安全”中，于“连接与软件安全”下打开“高级设置”，依次选择“管理证书”、
“证书颁发机构”、“导入”并选择该文件。导入对话框不显示指纹：点击“查看”即可看到证书的 SHA-256 指纹并进行比对，然后关闭该页面并勾选
“信任由此证书颁发机构标识的网站”。控制台的 `/trust` 页面列出了每种系统的步骤，包括 Android 和 iPhone。
企业可以通过组策略或设备管理配置文件把同一个文件安装到每台电脑上。关闭浏览器后再重新打开。

如果你的设备已经信任你所提供证书的颁发机构（`--tls-cert` 和 `--tls-key`，或在**设置**的**证书**中上传），
服务器就没有自己的证书颁发机构，`/trust` 会说明无需安装任何内容。请跳过此步骤。上传需要先保存服务器地址（第 1 步），并开启对管理操作的额外检查；证书链必须能到达一个证书颁发机构，因此请补充中间证书，以及公司的根证书（如果它不是公共的）。

## 4. 创建第一个管理员

在第二台机器上打开 `https://<name>:8443`。不会出现浏览器警告。输入设置令牌、邮箱地址和至少 8 个字符的密码。
第一个管理员成为第一个组织的所有者。控制台会让该管理员登录。随后名为“让地址安全”的步骤会再次提供证书下载，
对于单一名称或 IP 地址，还会提供一个为服务器命名的链接。选择“继续”即可打开**会话**。

如果令牌丢失且还没有管理员，请删除数据目录中的 `setup.token`（软件包的数据目录为 `/var/lib/olivares`）并重启服务器。
服务器会打印新的令牌。令牌只能用于首次设置。

## 5. 通过名称或隧道使用通行密钥

通行密钥需要名称和有效且受信任的证书，不能使用 IP 地址。
用步骤 1 的名称打开控制台，并按步骤 3 信任服务器的证书颁发机构。
管理员提升权限时可能需要通行密钥；此时，或你的账户有通行密钥时，Business 管理 shell
也会要求使用它。其他情况下，可用密码和身份验证器应用中的代码打开管理 shell，
通过 IP 地址访问时也可以。两种情况下都可以改用 PIV 卡。

SSH 隧道仅在未声明控制台地址、且未设置 `OLIVARES_WEBAUTHN_RPID` 和
`OLIVARES_WEBAUTHN_ORIGINS` 时可用。在自己的计算机上持续运行以下命令。
将最后一个端口替换为服务器端口；对于容器，使用主机上发布的端口：

```sh
ssh -L 8443:127.0.0.1:8443 <you>@<server>
```

打开 `https://localhost:8443`。服务器证书始终包含 `localhost`。
通过隧道下载证书颁发机构文件：
`curl --insecure --output olivares-ca.crt https://localhost:8443/v1/server/ca.crt`。
按步骤 3 验证并安装，然后在没有证书警告的情况下打开控制台。
在登录设置中注册通行密钥。在 `localhost` 注册的仅在该地址有效，
在服务器名称下注册的仅在该名称下有效。

显式 WebAuthn 设置优先：使用 `OLIVARES_WEBAUTHN_ORIGINS` 中的来源，
并确保证书有效且受信任。如需使用隧道，清除这两个设置并重启服务器。
没有这些设置时，声明的地址（`OLIVARES_PUBLIC_URL`、`--public-url` 或设置中的
服务器地址）会将通行密钥固定到该地址：应使用该名称，而非隧道。
声明 IP 后，通行密钥在任何地址都不可用：声明名称，或清除地址后使用隧道。

不要使用 `sslip.io` 或 `nip.io`：这些公共 DNS 服务会将服务器地址发送到
公共解析器。使用自己网络的名称或隧道。

## 6. 让服务器通过 ACME 获取公共证书

如果服务器的名称位于公共 DNS 区域中，服务器可以从 ACME 证书颁发机构（未指定其他机构时为
Let's Encrypt）获取证书，并在到期前 30 天续期。它通过 DNS 服务商发布的 TXT 记录证明名称，
因此服务器不需要公共端口。在 **设置**、**服务器地址**、**证书** 中选择 DNS 服务商并填写它要求的
字段。在终端中，`olivares certificate acme show` 列出服务商及其字段，`olivares
certificate acme set` 保存这些字段。凭据存放在密封存储中，之后不再显示。修改凭据需要管理员的
额外验证。

每个节点保存自己的服务商凭据，因此共用同一数据库的两台服务器不会读取或删除对方的凭据。为整个
部署保存的单个 Cloudflare 令牌会保留：没有自身凭据的节点仍会读取它，删除某个节点的设置也不会
删除它。`olivares certificate acme show` 会显示该令牌的名称、保存时间以及已知读取它的节点。
请用 `olivares certificate acme set` 为每个节点设置自己的凭据；保存了自身凭据的节点不会再读取
共享令牌。然后 `olivares certificate acme retire-legacy-token` 会列出仍在读取它的节点，同一
命令加上 `--yes` 会为所有节点删除它。此次停用会记入审计日志。离线过的节点可能不在列表中，因此请
先迁移所有节点。

## 下一步

- [你的第一个小时](/zh/how-to/first-hour/)：登录一个工具，在文件夹中开始会话，批准一个操作，停止并恢复。
- [服务器：面向系统管理员](/zh/explanation/the-server-for-the-sysadmin/)：服务器保存什么、谁能访问它、备份与更新。
- [备份与恢复](/zh/how-to/backup-and-restore/)。
