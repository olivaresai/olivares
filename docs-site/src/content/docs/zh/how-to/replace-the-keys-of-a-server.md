---
title: "更换服务器的密钥"
description: >-
  更换数据目录中可能被他人读取或改动过的密钥：每个密钥的作用、更换方法，以及对人员、设备和备份的影响。
---

如果你认为有人读取或改动过服务器数据目录中的密钥，请使用本页。通过软件包安装时，该目录是 `/var/lib/olivares`。在表中找到对应文件，然后按照相应小节操作。

新密钥无法撤销别人已经读到的内容。如果此人能读取整个数据目录，请更换表中所有在本页有步骤的密钥，然后到签发方服务中更换服务器保存的提供商密钥和其他机密。

## 开始之前

1. 关闭入口：被读取的账户、磁盘副本或备份。
2. [进行一次备份](/zh/how-to/backup-and-restore/)，并保存在服务器之外。
3. 停止服务器：`sudo systemctl stop olivares`。只有 `olivares certificate replace-authority` 需要服务器处于运行状态。
4. 如果多台服务器使用同一个数据库，请全部停止。

`olivares keys` 命令会询问操作人（`--actor`）和原因（`--reason`）。审计记录会保留这两项。

## 密钥一览

| 文件 | 作用 | 更换方法 | 会改变什么 |
|---|---|---|---|
| `totp-seed.key` | 保护身份验证器应用的注册信息 | [`olivares keys rotate-totp`](#身份验证器应用totp-seedkey) | 无需重新注册 |
| `secret-store.key` | 保护提供商密钥和其他已保存的机密 | [`olivares keys rotate-store`](#已保存的机密secret-storekey) | 无需重新输入 |
| `erasure-tombstone.key` | 保护已删除人员的记录；恢复备份后会再次应用该记录 | [`olivares keys rotate-erasure`](#删除记录erasure-tombstonekey) | 无变化：记录会保留 |
| `sso-secret.key` | 保护单点登录的机密 | [`olivares keys reset-sealer --key sso`](#单点登录与事件) | Community：无变化。Business：重新输入每个客户端密钥 |
| `eventing-secret.key` | 保护事件订阅的机密 | [`olivares keys reset-sealer --key eventing`](#单点登录与事件) | Community：无变化。Engineer 和 Business：为每个订阅设置新的机密 |
| `tls.key` 和 `tls.key.ca` | 服务器的密钥及其自有证书颁发机构的密钥 | [`olivares certificate replace-authority`](#服务器证书tlskey-和-tlskeyca) | 每台设备都必须重新信任服务器 |
| `audit-signing.key` | 为审计记录签名 | [暂无步骤](#审计记录audit-signingkey) | 未知 |
| `dr-recovery.key` | 保护定时备份 | [手动](#定时备份dr-recoverykey) | 较早的定时备份只能用旧密钥打开 |
| `sftp-host-key` | 向 SFTP 客户端证明服务器身份 | [手动](#其他密钥) | SFTP 客户端会提示主机密钥已更改 |
| `policy-signing.key` | 为其他计算机拉取的策略文件签名 | [手动](#其他密钥) | 在每台计算机上固定新密钥之前，它们会拒绝新的策略文件 |
| `catalog-signing.key`、`memory-portability.key` | 为目录条目和导出的记忆签名 | [手动](#其他密钥) | Community：无变化。Engineer 和 Business：未知 |
| `communication-content-keyring.json` 和 `communication-cursor-keyring.json` | 保护消息（Engineer 和 Business） | [此处没有步骤](#其他密钥) | 没有旧密钥，服务器无法打开以前的消息 |
| `acme-account.key` | 服务器在证书服务（ACME）上的账户 | 未知 | 未知 |

### 身份验证器应用（`totp-seed.key`）

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-totp --data-dir /var/lib/olivares --actor <你> --reason "密钥可能已被读取"
sudo systemctl start olivares
```

每个人都可以继续使用现有的身份验证器应用和恢复代码登录。之后请进行一次新的备份。较早的备份会带回旧密钥：恢复此类备份后，请再次运行该命令。

如果密钥来自 `OLIVARES_TOTP_SEED_KEY`，请加上 `--next-key-file <路径>` 运行该命令，并按照输出的说明操作。

### 已保存的机密（`secret-store.key`）

此命令需要一份在服务器停止后、运行命令之前刚完成的备份：

```sh
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/before-rotation.drbundle --passphrase-file <口令文件>
sudo olivares keys rotate-store --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle --passphrase-file <口令文件> \
  --actor <你> --reason "密钥可能已被读取"
sudo systemctl start olivares
```

示例适用于 SQLite。之后请进行一次新的备份：它是第一份包含新密钥的备份。

### 删除记录（`erasure-tombstone.key`）

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-erasure --data-dir /var/lib/olivares --actor <你> --reason "密钥可能已被读取"
sudo systemctl start olivares
```

从未删除过人员的服务器没有这个文件，命令会说明这一点。任何备份都不包含该记录及其密钥。如果你保存了 `erasure-tombstones.jsonl` 和 `erasure-tombstone.key` 的副本，以便在另一台主机上恢复，请重新复制这两个文件。

### 单点登录与事件

没有命令可以用旧密钥打开这些机密并重新加密。Olivares AI Community 不保存这些机密，因此只会得到一个新密钥。在 Olivares AI Engineer 和 Business 上，服务器会将其移除，由你重新输入。

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/sso-secret.key /root/
sudo olivares keys reset-sealer --key sso --confirm-lost-key --data-dir /var/lib/olivares --actor <你> --reason "密钥可能已被读取"
sudo systemctl start olivares
```

然后重新输入每个单点登录配置的客户端密钥。对于事件，请移走 `eventing-secret.key` 并使用 `--key eventing`。随后为每个订阅设置新的签名密钥及其投递凭据，并在接收事件的程序中填入新的签名密钥。我们尚未在 Engineer 或 Business 上执行过这些步骤，也不清楚这对浏览器通知的影响。

### 服务器证书（`tls.key` 和 `tls.key.ca`）

在服务器运行时，以管理员身份登录后运行：

```sh
olivares certificate replace-authority --reason "密钥可能已被读取" --yes
```

服务器会使用新的证书颁发机构和新的密钥重新启动。在每台设备上打开 `/trust` 并信任新的颁发机构之前，该设备会拒绝连接服务器。请从每台设备上移除旧的颁发机构，因为它的密钥仍能为服务器的名称签发证书。

如果服务器使用公司的证书，请向公司的证书颁发机构申请一份使用新密钥的新证书，并吊销旧证书。然后运行 `olivares certificate upload`。参见[更改端口和证书](/zh/how-to/change-port-and-certificate/)。

### 审计记录（`audit-signing.key`）

请勿手动移动或替换此文件。较早的审计记录将无法用新密钥校验，服务器也可能拒绝创建备份。如果你认为有人读取过此密钥，请保持服务器现状。

如果密钥保存在密封文件或 KMS 中（Olivares AI Business），请改为按照[密钥轮换操作手册](https://github.com/olivaresai/olivares/blob/main/deploy/runbooks/key-rotation.md)（英文）操作。

### 定时备份（`dr-recovery.key`）

服务器不会重新生成此密钥，因此请放入一个新的密钥：

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/dr-recovery.key /root/dr-recovery-old.key
openssl rand -base64 32 | sudo install -m 0600 -o olivares -g olivares /dev/stdin /var/lib/olivares/dr-recovery.key
sudo systemctl start olivares
```

请在服务器之外保存一份新密钥。旧密钥请与较早的备份一起保存：这些备份只能用它打开。读取过旧密钥的人也能打开这些备份，因此请将备份放在此人无法接触的地方。

### 其他密钥

对于 `sftp-host-key`、`catalog-signing.key`、`policy-signing.key` 和 `memory-portability.key`，请停止服务器，将文件移出服务器，然后重新启动。服务器会生成新文件。在每个 SFTP 客户端上接受新的主机密钥之前，客户端会一直提示密钥已更改。

更换 `policy-signing.key` 后，每台从此服务器拉取策略的计算机（`olivares claude-policy pull`）都会拒绝新文件。请在每台计算机上用 `--pin-key-fingerprint` 指定新密钥的指纹。`olivares claude-policy publish` 会输出该指纹。

Olivares AI Engineer 和 Business 还保存两个用于消息的密钥环：`communication-content-keyring.json` 和 `communication-cursor-keyring.json`。本页没有针对它们的步骤。请不要移动这两个文件，也不要从中删除密钥：没有封存某条消息的密钥，服务器就无法打开该消息。[配置参考](/zh/reference/configuration/)介绍了这两个文件。
