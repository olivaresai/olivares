---
title: "服务器：面向系统管理员"
description: >-
  Olivares AI 服务器保存什么、保存在哪里，密钥存储如何封存以及如何更换密钥，谁能访问服务器，
  有人离开时会发生什么，网络决定什么，以及如何监视、备份、恢复和更新。
---

本页面向安装并维护服务器的人。它说明服务器保存什么、保存在哪里，以及谁能访问它。每项能力都标明所属版本：
Olivares AI Community、Olivares AI Engineer 或 Olivares AI Business。存储、其封存方式、密钥更换、备份、恢复和更新，所有版本都包含。

## 服务器保存什么，保存在哪里

数据目录保存服务器保存的一切。软件包使用 `/var/lib/olivares`。容器镜像使用挂载在同一路径的卷。不带 `--data-dir` 运行的二进制文件使用
`$OLIVARES_DATA_DIR`。如果未设置该变量，则在 `./olivares-data` 中已有安装时使用它（旧的默认位置），
否则使用 `$XDG_DATA_HOME/olivares`，再否则使用 `~/.local/share/olivares`。对于软件包，服务设置在
`/etc/olivares/olivares.env`。

| 数据目录中的内容 | 说明 |
| --- | --- |
| `olivares.db` | 存储：人员、组织、设置、会话记录、密钥存储和审计记录。使用 `--engine postgres` 时，存储是 PostgreSQL 数据库，下面的文件仍留在这里。 |
| `audit-signing.key` 及其他 `*-signing.key` 文件 | 服务器的签名密钥。 |
| `secret-store.key`、`totp-seed.key`、`sso-secret.key`、`eventing-secret.key` | 封存提供商密钥和机密、验证器种子、单点登录机密和事件机密的密钥。服务器会拒绝其他用户可读的密钥文件。 |
| `tls.crt`、`tls.key`、`tls.crt.ca`、`tls.key.ca` | 服务器的证书及其自己的证书颁发机构。 |
| `setup.token` | 一次性设置令牌的哈希值。第一个管理员创建后会被删除。 |
| `accounts/`、`tool-logins/`、`profile-homes/` | AI 工具的主目录和登录信息，见下文。 |
| `tools/` | 服务器安装的官方工具。 |
| `backups/` 和 `dr-recovery.key` | 计划备份的备份包，以及封存它们的密钥。 |

会话除了自己的账户主目录和自己的文件夹，永远不会访问数据目录。服务器限制每个会话，使其无法读取数据库、`secret-store.key`、服务器的配置，
以及运行服务器的用户的工具登录信息。无法限制会话的主机会拒绝启动会话。

## 哪些内容以 root 运行

服务器以 `olivares` 用户运行。它的 systemd 单元只授予它一项 capability：`CAP_NET_BIND_SERVICE`，使控制台可以监听低于 1024 的端口，例如 443。会话、终端和 Git 命令都得不到它。

使用 `.deb` 和 `.rpm` 软件包时，`olivares.service` 每次启动都会在服务器之前以 root 运行两条简短的命令。第一条检查中断的回滚没有让数据停留在只恢复了一半的状态。第二条在用 `sudo` 运行的命令使 root 成为许可证和激活文件的所有者时，把这些文件归还给 `olivares`。它只处理 `/var/lib/olivares` 中固定列表里的文件，并且只更改所有者和权限模式。

这两种软件包还会安装一个以 root 运行的服务：`olivares-edition-switch.service`。它把 Olivares AI Community 软件包替换为许可版软件包，这样管理员就能在控制台中更换版本。

- **何时运行。** 软件包会启用 `olivares-edition-switch.path`，它监视文件 `/var/lib/olivares/public/license.changed`。有人激活或移除许可证时，以及许可证续期或终止时，服务器都会更改该文件。从未有过许可证的服务器不会启动该服务。
- **信任什么。** 它忽略该文件的内容。它用程序内置的密钥检查许可证和软件包凭据的签名，并且不跟随任何符号链接。
- **更改什么。** 许可证有效时，它写入 Olivares AI 的软件包仓库，并用 `apt-get`、`dnf` 或 `zypper` 安装 `olivares-business`，绝不安装比正在运行的版本更旧的版本。没有有效许可证时，它会停用该仓库，但不移除任何软件包。
- **如何关闭。** 运行 `sudo systemctl disable --now olivares-edition-switch.path`。更新会保留你的选择。以后要更换版本时，运行 `sudo olivares edition-switch`。

Arch Linux 软件包包含相同的文件，但不会启用它们。Olivares AI Server 有自己的服务来完成此事，不使用这个服务。

## 密钥存储如何封存

服务器保存的每个机密都是存储中的一行，用 AES-256-GCM 在同一个密钥（密钥存储密钥）下封存。该行与其作用域绑定，因此已封存的值不能被移到另一个作用域。
这些行包括提供商密钥、会话使用的机密、MCP 和连接凭据、Git 主机凭据以及保险库条目。如果没有可用的密钥，服务器会拒绝保存或打开机密。它从不以明文保存任何机密。

密钥是数据目录中的 `secret-store.key` 文件，在首次启动时创建。当多台服务器共用一个存储时，请改为在每台服务器上把 `OLIVARES_SECRET_STORE_KEY`
（32 字节，base64）设为同一个值。

服务器只用存储所封存时的那把密钥启动。存储记录了其密钥的校验值：对一个固定标签计算的带密钥 MAC，绝不是密钥本身。
同一存储的每台服务器读取同一个值。启动时，`olivares serve` 在打开任何监听端口之前，把收到的密钥与该值比较。
如果不同，服务器不会启动，并以非零退出码退出。它会打印下面的内容，其中 `<source>` 是密钥文件路径或
`OLIVARES_SECRET_STORE_KEY`：

```text
Error: secret store key does not match the key in effect for this store: this node reads it from <source>. Give this node the key the store's other nodes use: set OLIVARES_SECRET_STORE_KEY to their value (after `olivares keys rotate-store`, the key in its --next-key-file), or put back the secret-store.key this store was sealed under (a backup taken with it holds it). No stored secret was opened or written.
```

这次拒绝不会打开任何机密，也不会写入任何机密。在校验值出现之前创建的存储没有校验值：此时服务器只有在其密钥能打开某个已存储的机密时才会启动，
并在这次启动时记录该值。没有机密的存储在首次启动时记录它。一把打不开任何机密的密钥会被拒绝，并且不记录任何内容。
不是活动写入方的 PostgreSQL 服务器不记录任何内容，也不会因此被拒绝。给 `serve` 以外的命令一把不是该存储的密钥时，
它会在机密存储关闭的状态下运行，因此既不打开也不保存任何机密。封存机密的写入也会在自己的事务中，用存储的校验值核对密钥，API 把拒绝报告为
`503 secret_store_key_mismatch`。`olivares doctor` 用其检查项 `secret-store-key` 给出同一句话，并且不改变任何内容。
它的状态见[故障排除](/zh/how-to/troubleshooting/#secret-store-key-检查)（英文）。

要更换密钥，先停止服务器，做一次备份，然后轮换：

```sh
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store --data-dir /var/lib/olivares --backup /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase --actor ops-oncall --reason scheduled-rotation
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/after-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
```

当有服务器在该数据目录上应答时，该命令拒绝运行。它会检查备份，用当前密钥打开每个机密，并在一次数据库事务中用新密钥重新封存，然后替换密钥文件。
它适用于 SQLite 和 PostgreSQL。如果中途停止，请再次运行以完成；如果没有任何机密被新密钥封存，也可以加上 `--abandon` 保留旧密钥。
在二者之一完成之前，服务器不会启动。当密钥来自变量时，命令会把新密钥写入 `--next-key-file` 指定的文件，并且只有加上
`--confirm-every-node-gets-the-next-key` 才会重新封存机密：在启动任何一台服务器之前，请先用该文件在每台服务器上设置变量。
更换之前的备份包含旧密钥。更换之后的备份是第一个包含新密钥的备份。该命令还会在同一事务中把存储的校验值移到新密钥上，
因此轮换之后，服务器用新密钥启动，并拒绝旧密钥。

## 机密的种类，以及谁能做什么

服务器保存两种机密。智能体使用的机密由服务器为会话、连接器或提供商打开，没有人能读回，管理员也不能。人读取的机密是保险库条目：它的所有者，
或在共享保险库上拥有授权的人，可以读回，任何会话都不会获得它。

| 机密 | 谁录入 | 谁能读取其值 | 谁使用 | 版本 |
| --- | --- | --- | --- | --- |
| 整个部署的机密，在配置中写作 `store:<name>` | 超级管理员，在控制台或用 `olivares secrets` | 无人 | 服务器，用于连接器和其他配置 | Olivares AI Community |
| 提供商密钥 | 在“提供商”中添加它的人或管理员 | 无人 | 服务器，用于使用该密钥的会话（见下一节） | Olivares AI Community；在服务器上与所有人共享的提供商为 Olivares AI Engineer |
| 会话用的机密，登记其变量和一个 HTTPS 地址，然后授权 | 组织管理员保存、登记并授权 | 无人 | 被授权的每个人的会话（使用表格下方列出的工具） | 授权给个人为 Olivares AI Engineer；授权给组或部门为 Olivares AI Business |
| 个人保险库条目 | 本人 | 本人 | 无：没有会话会获得它 | Olivares AI Community |
| 共享保险库条目 | 拥有编辑者授权的人 | 拥有查看者授权的人 | 无：没有会话会获得它 | 创建并共享保险库为 Olivares AI Business |


被授权的机密从不进入会话。会话持有一个替代值，服务器会把真实值添加到发往该机密所声明的那一个 HTTPS 地址的请求中。服务器在每次请求时都会重新询问：
授权是否仍覆盖该人，以及存储中现在保存的是哪个值。因此被撤销或已过期的授权会让下一次使用停止，被替换的值会立即生效。撤销授权会停止不再被它覆盖的会话。
会话首次使用某个机密，会在审计记录中产生一条条目，包含人员、会话、机密和地址，从不包含值。

在 Olivares AI Engineer 和 Business 中，服务器还会在交出值之前，把每次使用已存储机密的情况写入已签名的审计记录。
`secret.use` 条目记录使用类型、人员、会话、机密所经由的授权，在 Olivares AI Business 中还记录该人员的部门。条目从不包含值。
这涵盖会话的机密（授予的或附加的）、MCP 服务器和 Git 发布的凭据、连接的凭据（Olivares AI Business），以及配置中的 `store:` 引用。
每个机密和会话对应一条条目；在会话之外，服务器每次启动时每个机密和使用方对应一条。
无法写入条目的使用会被拒绝，被拒绝的使用是一条带原因的 `secret.use.refused` 条目。
机密的最后一次使用（含人员和会话）与机密一起保存，重启后仍在，并出现在 `GET /v1/console/secrets` 的响应中。
Olivares AI Community 不写使用条目，最后一次使用只保留到服务器停止。
在所有版本中，人员每次打开自己保管库中的条目，都是审计记录中的一条条目。

授予的机密可用于本服务器上的每个原生会话（每个原生会话都在每会话代理之后运行）以及声明了策略的容器会话。
OpenCode 自身登录的会话只在使用 OpenCode Zen、OpenCode Go 或 ChatGPT 登录的模型时启动；
使用其他任何模型，或启动和 OpenCode 配置中都没有模型时，启动会被拒绝并给出原因。
未绑定的容器会话以及在另一节点上运行的会话启动时不带授予的机密，会话会用一句话说明。

在 SQLite 上，请对已停止的服务器运行 `olivares secrets`。服务器运行时，控制台和 API 可正常使用。

## 组织的提供商密钥，以及工具收到什么

密钥留在服务器内。使用“提供商”中某个密钥的会话，会在其工具读取密钥的变量中收到一个自己的令牌，为这次启动生成。服务器的会话代理持有该密钥，并且只在提供商自己的地址上，
用密钥替换令牌。从会话中复制出去的令牌得不到提供商的应答。另一个会话的代理会拒绝它，会话结束后没有任何代理再持有它。这适用于使用 Anthropic 密钥的 Claude Code、
使用 OpenAI 或兼容 OpenAI 密钥的 Codex、使用 Gemini 密钥的 Antigravity、使用 Anthropic、OpenAI、xAI 或兼容 OpenAI 密钥的 OpenCode、使用 OpenAI 或兼容 OpenAI 密钥的 Qwen Code、使用兼容 OpenAI 密钥的 Mistral Vibe，以及使用 Anthropic 或兼容 OpenAI 密钥的 Kimi Code 或 GLM Agent。
对于任何其他工具或密钥种类，会话会被拒绝并给出原因。它从不回退到环境中的密钥。在服务器上与所有人共享的提供商属于 Olivares AI Engineer。
把提供商和工具分配给个人、组或部门属于 Olivares AI Business。

## 留在存储之外的内容

有两样东西不在存储中，各有原因。

供应商自己的登录，即订阅的登录信息，属于其所有者。工具把它写入自己的文件，位于 `accounts/`、`tool-logins/` 或 `profile-homes/` 下的主目录中。
`accounts/` 下的主目录权限为 0700，因此只有运行服务器的用户能读取。以某个人自己的登录创建的账户只由该人使用。其他人无法访问，管理员只能看到它的元数据。
服务器不会把该登录复制到存储中。

服务器自己的密钥是数据目录中的文件：签名密钥、四个封存密钥和 TLS 密钥。密钥不能放在它所封存的存储里。

## 网络的实际情况

本服务器及其会话能访问哪些地址，由你所在组织的路由器、防火墙、DNS 和 Linux 决定；Olivares AI 只让会话远离一个地方：服务器本身。会话的工具和终端能访问你所在组织的网络和互联网，但绝不能访问服务器自身的回环地址或其自身地址、它所运行的容器网络（Compose 或网桥网络），以及云元数据服务和任何其他链路本地地址。拒绝时会说明是其中哪一种。组织的提供商密钥绝不会进入会话：会话持有自己的令牌，只有服务器会在提供商自己的地址上把它换成密钥。各工具会调用哪些地址，可在 [Network destinations per tool](/zh/reference/network-destinations/)（英文）中查到，供配置防火墙使用。

会话保有自己的网络，由 pasta（软件包 `passt`）路由到服务器的网络；未安装 pasta 或 pasta 无法加入会话时（Debian 12 中较旧的 pasta）由 slirp4netns 完成，软件包要求两者之一。当引擎可见 `/dev/net/tun` 时（保留 `PrivateDevices=true` 并只挂入这一设备的软件包 systemd 单元、前台二进制、Alpine OpenRC 或带有 `--device /dev/net/tun` 的容器），任何协议都能出去：经 SSH 的 Git、你网络中的数据库、任意 TCP 或 UDP。服务器自身的回环地址（它的 API、本地数据库）不在会话可达范围内，服务器上的任何内容也不会转发进会话。没有 `/dev/net/tun` 时（没有该设备的主机，或未带 `--device /dev/net/tun` 运行的容器），原生会话和文件夹终端仅通过会话代理访问 HTTP 和 HTTPS。

## 谁能访问服务器

服务器默认监听所有网络接口：端口 8443 用于控制台和 API，端口 8444 用于采集器使用的 gRPC 监听器。浏览器只需要 8443。要把服务器限制在它自己的机器上，
请在 `OLIVARES_EXTRA_ARGS` 中设置 `--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444`。在反向代理之后，请把代理列入 `--login-trusted-proxies`。
如需将控制台移到其他端口或使用贵公司的证书，请参阅[更改端口和证书](/zh/how-to/change-port-and-certificate/)。

没有默认账户。第一个管理员来自一次性设置令牌，见[在你的网络上安装 Olivares AI](/zh/how-to/install-on-your-network/)。人们用邮箱地址和密码登录。
管理员可以要求验证器代码或通行密钥（passkey），作为管理操作的额外检查。用组织自己的身份提供商登录属于 Olivares AI Business。

## 一个人能触及什么

在 Olivares AI Engineer 中，控制台为管理员回答一个问题：这个人能触及什么，通过哪项授权？在 人员 中，选择该人所在行的 **<名称> 可触及的内容**。该视图列出此人能触及的文件夹、提供商、代理使用的密钥和 MCP 服务器，并写明每一项来自哪项授权：“经由 Engineering”“经由成员角色”“授予 <名称>”“每个会话”。

服务器按决定会话的同一规则计算该视图，因此它不会列出会话得不到的东西。它只显示名称和标签，绝不显示密钥的值、凭据或地址，也不显示属于本人的东西：个人文件夹、自己的保险库、自己对工具的登录。一个人可以读取自己的触及范围。他人的由人员管理员读取，每份列表只有在具备管理该类对象的页面权限时才可读。已停用或已删除的人什么也触及不到，视图会如实显示。

群组和部门的触及范围，以及一个人的连接和共享保险库，属于 Olivares AI Business；在 Olivares AI Engineer 中，视图会这样标明。Olivares AI Community 没有该视图。

## 有人离开时

管理员在控制台（人员，移除）中，或用 `DELETE /v1/members/{id}`，把一个人从组织中移除。没有 `olivares members` 命令能移除人。
移除一个人，所有版本都有。一个人通过会话用机密触及的内容属于 Olivares AI Engineer，通过组或部门到达他的内容属于
Olivares AI Business。下面各段说明哪一部分需要哪个版本。服务器拒绝移除管理员自己的账户、角色高于该管理员的人，
以及组织最后一位活跃的所有者。

移除是一次操作。在一个事务中，服务器删除此人的成员资格和他在组织各组中的行，把他从点名他的组织 MCP 服务器（MCP 服务器属于 Olivares AI Engineer）的目标中去掉，
并撤销限定于该组织的令牌和登录会话。从此他的令牌会被拒绝。账户本身和此人的其他组织不变。在 Olivares AI Business 中，
目录取消此人的供应或停用此人，会在没有管理员的情况下执行同一操作。

移除所唤醒的退役流程随后完成其余工作。它删除授予此人的授权，用原因 `Access ended for <person>` 停止此人正在运行的会话，
结束他的终端，退役此人自己的 AI 工具账户，并从本节点删除他们的登录主目录。此人的工作会保留：会话记录、文件夹和文件
以停止状态留下，供管理员交接。工具进程可能仍在运行的会话，会让退役保持开启，直到该进程结束。

离开组或部门（Olivares AI Business）的人保留自己的授权，但失去通过该组到达他的内容。授予某个组的会话用机密，由其成员每个正在运行的会话持有，
而把一名成员移出该组不会改变任何授权。所以服务器改为主动询问：每五秒或更短的间隔，它询问每个持有已授权机密的正在运行的会话，
其对应的人是否仍被授权。人已不再被授权的会话，会以下面的原因停止：

```text
stopped because <secret> is no longer granted to the person who started this session; resume it to continue without that secret
```

无论以哪种方式离开组都是如此：管理员、SCIM 或 LDAP。此人之后启动的会话不持有该组的任何内容，而留在组中的人保留自己的那一份。

能读取密码的人，离开之后仍然知道它。因此移除会按名称保留组织应当更换的内容。此人离开之后，管理员用
`GET /v1/members/{id}/to-replace`（权限 `user:write`）读取它。响应包含 `session_secrets`，即交给此人会话的机密，以及
`vault_items`，即此人能读取的共享保险库的条目。第二个列表在 Olivares AI Business 之外始终为空，因为只有 Olivares AI Business 有共享保险库。
响应还包含 `removed_at`，以及在移除之前无法读取列表时的 `unread`。其中只有名称，绝不含值。
对从未被移除的人，该路由返回 404。每次读取都是审计记录中的一条条目。目前没有控制台界面和命令显示这个列表，请通过 API 读取。
如果服务器在移除与保存列表之间停止，这个列表会丢失。

## 备份，以及在另一台机器上恢复

服务器从首次启动起就会自动备份：每天的备份被保存为计划，写入 `backups/`，并用 `dr-recovery.key` 封存，除非你指定自己的口令文件。这些文件与数据在同一个磁盘上，
因此请把备份包复制到别处，并把密钥放在服务器之外。命令见[备份与恢复](/zh/how-to/backup-and-restore/)。

要在另一台机器上恢复：

1. 在新机器上安装 Olivares AI。软件包会立即启动服务：用 `sudo systemctl stop olivares` 停止它。
   只要有引擎在为该数据目录应答，恢复就会拒绝执行。
2. 把备份包及其口令或密钥文件复制过去。
3. 运行 `sudo olivares dr restore --in <备份包> --passphrase-file <文件> --data-dir /var/lib/olivares --force --operator "<your name>" --reason "<why>"`。`--force` 和由谁恢复、为何恢复的声明会替换软件包启动的那个新的空服务器。
   恢复写入的内容归服务的账户所有，和引擎自己的文件一样。加上 `--files-root <目录>`，可把已登记的文件夹放到新机器的某个目录下。
4. 阅读最后一行。`key custody intact` 表示每个已封存的值都能打开。如果显示 `sealer keys NOT restored`，它会列出每个密钥。旧服务器上来自
   `OLIVARES_*_KEY` 变量的密钥不在备份包中：请在新机器上为恢复和服务设置同样的值。如果旧服务器设置了 `OLIVARES_EXECUTION_ENVIRONMENT_ID`，也同样处理。
5. 停止旧服务器。恢复后的服务器就是被搬过来的同一台服务器，身份相同，所以两者不能同时运行。
6. 启动新服务器（`sudo systemctl start olivares`）。备份包包含服务器的 TLS 文件，所以新服务器会使用旧服务器的证书，并在其证书颁发机构创建时所用的名称上提供服务。
   请将这些名称指向新机器：信任过旧服务器的设备无需任何操作。
   信任过新机器最初的证书颁发机构的设备，必须信任恢复后的证书颁发机构，见
   [在你的网络上安装 Olivares AI](/zh/how-to/install-on-your-network/)。
   新机器自己的文件会以 `*.pre-restore-<time>` 的名称保留在旁边。

## 在控制台中监视服务器

控制台为运行服务器的人提供三个界面，所有版本都有。备份和更新面向服务器管理员：超级管理员账户，权限 `system:admin`。
运维对拥有 `health:status:read` 的人开放，并且只向服务器管理员显示主机。没有该权限却能打开它的人，会看到一条说明谁可以查看的提示。

**运维**（`/operations`）。“主机”部分以一句话开头。只要存放会话文件夹的磁盘和内存的使用率都低于 90%，它就是“主机的磁盘和内存充足。”。
否则它会指出各自的情况，例如“存放您数据的磁盘已使用 95%。内存已使用 94%。”下面是最近 24 小时的负载、CPU 和内存，每个文件系统，
以及每个会话文件夹占用的磁盘。不是 Linux 的主机会说明它无法报告这些数字。拥有 `sessions:live:read` 的人还能看到按工具和按人列出的正在运行的会话。
服务器管理员在顶部的数字中还能看到上次备份。它显示距今多久，或“尚无”，或在超过计划的恢复点目标时显示“早于您的备份目标”。点击它会打开备份。

**备份**（`/backups`）。列表显示每个备份包的日期、大小、耗时、引擎，以及是否已验证。你可以创建备份（你给出的口令会封存备份包）、
下载备份、查看其清单（即恢复会带回什么，以及哪些内容不在其中），或删除备份。“计划”标签页设置 cron 表达式、保留天数和双人控制。
要恢复，请上传 `.drbundle` 文件，给出其口令，并输入 `RESTORE`。恢复以重启服务器的指示结束。开启双人控制后，从控制台发起的恢复
要等另一个不同的管理员账户批准，删除备份也一样。关闭双人控制会在一小时后生效。它不覆盖主机上的 `olivares dr restore`。
PostgreSQL 存储只能恢复到单独的空目标，并且必须由第二位管理员批准。命令见[备份与恢复](/zh/how-to/backup-and-restore/)。

**更新**（`/updates`）。它显示正在运行的版本、服务器通道中最新的已签名版本、其签名是否已验证，以及其说明的前五行。
**重新检查**会通过网络询问通道。页面提示先做备份。其安装按钮会验证已签名版本、替换二进制文件，并重启服务器一次。
重启会停止正在运行的会话，之后每个会话都可以恢复。控制台无法安装时，页面会提示在服务器上运行 `olivares upgrade`。
要回退，请在之前的版本上恢复你最先做的备份。在 Olivares AI appliance 上，`sudo olivares upgrade rollback` 可以完成这一步。

## 更新

先做备份。软件包用包管理器更新，二进制文件用 `olivares upgrade` 更新。`.deb` 或 `.rpm` 升级会在服务器迁移存储之前为存储做一次快照。在 PostgreSQL 上，除非服务在 `OLIVARES_EXTRA_ARGS` 中有 `--admin-dsn`（或 `--allow-privileged-db-role`），
或者对服务器自己管理的 PostgreSQL 而言，数据目录中有已保存的 `postgres/admin.dsn`，
并且已安装 `pg_dump`，否则软件包会在解包之前拒绝升级，拒绝信息会指出缺少什么。
步骤和回退方法见[升级与回滚](/zh/how-to/upgrade-and-rollback/)。
