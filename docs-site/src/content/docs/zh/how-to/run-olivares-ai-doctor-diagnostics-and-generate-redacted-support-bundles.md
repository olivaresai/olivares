---
title: "运行 olivares doctor 诊断并生成脱敏支持包"
description: >-
  企业级操作手册：在 service、local 与 client 主机上运行 olivares doctor，
  验证健康与就绪探针，并通过 CLI 或控制台 API 生成默认拒绝泄露的脱敏支持包。
---

## 执行摘要

使用 `olivares doctor` 可以在绝不输出任何机密值的前提下，验证主机安装健康度、服务隔离、TLS 探针、存储一致性以及可选的审计链完整性。在故障升级时，运行 `olivares support bundle`（或控制台接口 `POST /v1/console/support-bundle`），基于封闭诊断白名单生成原子写入的 `0600` `.tar.gz` 归档，内含默认拒绝的配置脱敏、全文日志清洗、完整性 `manifest.json`，以及在发现任何未脱敏的目录形态机密或个人敏感信息时拒绝生成的最终安全守卫。

## 架构与前提条件

Olivares AI 将实时主机诊断与可对外共享的诊断归档清晰分离：

| 流程 | 命令或接口 | 机密处理机制 | 输出 |
|---|---|---|---|
| 主机诊断 | `olivares doctor`（自动化场景加 `-o json`） | 绝不将环境文件值或 hook PEP URL 读入输出 | 结构化检查报告（`olivares.ai/doctor/v1`）与退出码 `0`、`1` 或 `2` |
| 实时探针检查 | `GET /healthz`、`GET /livez`、`GET /readyz`、`GET /status`、`olivares status` | 仅返回免认证的存活、就绪与公开状态摘要 | HTTP `200` / `503` 及状态 JSON |
| CLI 支持包 | `olivares support bundle` | 封闭白名单、默认拒绝的 `config/effective.txt`、标准脱敏器、空封装器（nil sealer）机密清单、最终守卫（无 `--no-redact`） | `0600` `.tar.gz`（`olivares.support.bundle.v1`），含 `manifest.json` SHA-256 摘要 |
| 控制台 API 支持包 | `POST /v1/console/support-bundle` | 仅采集进程内数据（不调用 `journalctl` 或环回 HTTP）；要求增强认证（step-up）并写入审计事件 | 流式返回 `0600` `.tar.gz` 与 `X-Olivares-Manifest-SHA256` 响应头 |

**前提条件：**

- 目标主机已安装 `olivares` CLI（打包版系统安装请使用 `sudo`，以便 `doctor` 与 `support bundle` 读取 `/var/lib/olivares` 和 `/etc/olivares/olivares.env`）。
- 针对首次启动自签名证书执行实时 TLS 状态检查时，需准备 CA 文件（`/var/lib/olivares/tls.crt`）或首次启动日志中打印的叶证书 SPKI 指纹（`pin_sha256`）。
- 用于在共享前检查归档内容的 `tar` 和 `jq`。

## 步骤 1：按安装形态运行 `olivares doctor`

`olivares doctor` 会根据文件系统自动识别主机形态（报告中的 `install_shape` 字段）：

- `service`：带有所有权清单和/或 systemd、OpenRC、launchd 单元的打包版或服务托管安装。
- `local`：不含服务单元的 `quickstart` 或 `serve` 数据目录（服务类检查返回 `not_applicable`）。
- `client`：无本地数据目录、仅保存了 `olivares login` 上下文的纯 CLI 工作站（检查 `build-and-anchors`、远程 `/livez`、`/v1/auth/whoami` 及 `/v1/server-info` 版本一致性）。

在打包版 Linux 主机上运行完整诊断：

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

用于自动化巡检或工单附件的机器可读 JSON（`olivares.ai/doctor/v1`）：

```bash
sudo olivares doctor --mode system --data-dir /var/lib/olivares -o json
```

排查合规或升级问题时，附加指定租户的严格本地审计链校验及签名更新通道检查：

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --audit-tenant t_abc123 \
  --check-updates
```

如果 `olivares serve` 通过 `--dsn` 连接 PostgreSQL（而非数据目录中记录的存储），请传入相同的 `--engine` 和 `--dsn`（支持 `file:` 或 `env:` 引用），以便 `secret-store-key` 检查验证存储：

```bash
sudo olivares doctor \
  --mode system \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn env:OLIVARES_DSN
```

### 解读 `olivares doctor` 退出码

| 退出码 | 含义 | 下一步操作 |
|---|---|---|
| `0` | 健康 - 所有必需检查均通过 | 无需主机级修复 |
| `1` | 检测到缺陷 - 至少一项必需检查失败 | 按每个失败项打印的 `remediation` 指引修复 |
| `2` | 无法判定 - 存在无法测量的必需检查（例如非 root 无法读取 `/var/lib/olivares`） | 改用 `sudo olivares doctor` 重试，或补充 `--engine`/`--dsn` 参数 |

### 查看这台服务器是否会自行安装新版本

检查项 `automatic-updates` 以及 JSON 输出中的 `automatic_updates` 会说明这台服务器是否会自行安装 Olivares AI 新版本：

| `answer` | 含义 |
|---|---|
| `yes` | 所有条件均已读取并且满足。`tool` 说明由什么安装新版本，`next_run` 是下一次运行时间。安装新版本时服务会重启 |
| `no` | `reason` 说明新版本为何不会安装，`command` 是在此系统上更改它的命令 |
| `unknown` | `reason` 说明哪一项无法读取 |

为此，`doctor` 只读取本地文件和定时器，不通过网络查询任何内容，也不做任何更改。“否”是有效的选择，因此任何答案都不会改变退出码。
`GET /v1/console/health-summary` 包含同一字段。在 SELinux 限制引擎的主机上，引擎无法查询 rpm，会回答 `unknown`：请在该服务器上运行
`sudo olivares doctor`。启用方法见[自动更新](/zh/how-to/install-from-packages/#自动更新)。

## 步骤 2：验证实时健康、就绪与状态探针

在收集支持包前，先确认引擎进程是否存活、是否具备写入就绪状态并返回状态摘要：

```bash
# 存活探针（进程运行中）
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/livez

# 就绪探针（存储可达、当前节点为活跃写入者且初始化状态正常时返回 200，否则返回 503）
sudo curl --cacert /var/lib/olivares/tls.crt -sS -w '\nHTTP %{http_code}\n' \
  https://127.0.0.1:8443/readyz

# 使用引擎 CA 证书（或 --pin-sha256 <pin_sha256>）执行 CLI 状态检查
olivares status \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt
```

如果 `/livez` 返回 `200` 但 `/readyz` 返回 `503`，说明进程正在运行，但存储不可达、当前节点处于备机（standby）状态，或首次启动状态被阻塞/不可读（`setup_token_unreadable`）。

## 步骤 3：生成脱敏支持包

`olivares support bundle` 仅采集封闭白名单中的条目：`config/effective.txt`、`status/status.json`、`logs/engine.log`、`manifests/schema.json`、`manifests/dr-*.json`、`verify/report-*.json`、`secrets/inventory.txt` 和 `manifest.json`。私钥（`*-signing.key`、`secret-store.key`、TLS 私钥）及数据目录中的任意文件均无路径进入归档。

### 包含 systemd journald 日志的在线支持包

```bash
sudo olivares support bundle \
  --out /var/tmp/olivares-support.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "24 hours ago"
```

指定 `--journal` 时，命令会执行 `journalctl -u olivares -u run-*.scope --since "<since>" --no-pager -o short-iso`（上限 32 MiB），并对整段文本运行标准脱敏器以捕获多行 PEM 密钥块。

### 引擎停止时的离线支持包

使用 `--offline` 跳过 `GET /status`，并按需选择区块（`config`、`status`、`logs`、`manifests`、`verify`、`secrets`）：

```bash
sudo olivares support bundle \
  --offline \
  --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env \
  --journal \
  --since "6 hours ago" \
  --include config,logs,manifests,secrets \
  --out /var/tmp/olivares-support-offline.tar.gz
```

### 附加 DR 清单与审计校验报告

附加非机密的灾备包清单（`--dr-bundle`）与经脱敏的校验 JSON 报告（`--verify-report`）：

```bash
olivares audit verify --tenant t_abc123 --pubkey "<base64-ed25519-pubkey>" -o json \
  > /var/tmp/audit-verify.json

sudo olivares support bundle \
  --out /var/tmp/olivares-support-audit.tar.gz \
  --data-dir /var/lib/olivares \
  --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/tls.crt \
  --journal \
  --since "24 hours ago" \
  --dr-bundle /backups/latest.drbundle \
  --verify-report /var/tmp/audit-verify.json
```

### 通过控制台 HTTP API 生成支持包

完成增强认证（step-up）的管理员可直接调用 `POST /v1/console/support-bundle` 下载脱敏支持包。该接口严格仅从进程内数据组装归档（生效配置、实时状态、内存日志环形缓冲区、架构清单说明与机密元数据，不调用 `journalctl` 或环回 HTTP），同时在审计账本写入记录，并通过 `X-Olivares-Manifest-SHA256` 响应头返回清单摘要。

## 步骤 4：共享前验证脱敏结果与清单完整性

在将支持包附加到外部工单前，务必检查归档目录与 `manifest.json`：

```bash
# 1. 确认文件权限为 0600 且仅包含白名单条目（零 *.key 文件）
ls -l /var/tmp/olivares-support.tar.gz
tar tzf /var/tmp/olivares-support.tar.gz

# 2. 检查脱敏计数、各区块 SHA-256 摘要及安全声明
tar xzf /var/tmp/olivares-support.tar.gz -O manifest.json \
  | jq '{tool_version, olivares_version, created_at, redaction_summary, notice, sections}'

# 3. 抽查 config/effective.txt，确认仅显示公开键与原样引用
tar xzf /var/tmp/olivares-support.tar.gz -O config/effective.txt
```

确认 `manifest.json` 中的 `"tool_version"` 为 `"olivares.support.bundle.v1"`，并包含说明 `file:`、`env:`、`store:` 引用未被解析且签名/封装密钥已排除的 `notice` 字段。

## 故障排查

| 症状 | 诊断 | 修复 |
|---|---|---|
| `olivares doctor` 以退出码 `2` 结束并报告 `root-checks: unknown` | 以非特权用户针对打包版系统安装运行 | 改用 `sudo olivares doctor --mode system --data-dir /var/lib/olivares` 重试 |
| `olivares doctor` 在 `secret-store-key` 失败 | `OLIVARES_SECRET_STORE_KEY` 或 `secret-store.key` 与存储不匹配，或中断的轮换遗留了 `secret-store-next.key` | 恢复匹配密钥或完成 `olivares keys rotate-store`；对于使用 `--dsn` 的 PostgreSQL 实例，向 `doctor` 传入 `--engine postgres --dsn ...` |
| `olivares support bundle` 报错 `refusing to emit <path>: unredacted secret/PII detected` | 默认拒绝的最终守卫在某通道中捕获到残留的目录形态机密或个人敏感信息 | 切勿尝试绕过脱敏；检查报错指出的源通道，清除或修复泄露行后重新生成支持包 |
| 在线 `support bundle` 或 `status` 报 TLS 校验错误 | 首次启动自签名证书不在系统信任库中 | 传入 `--ca-cert /var/lib/olivares/tls.crt` 或 `--pin-sha256 <pin_sha256>`（生产环境避免使用 `--insecure`） |
| 归档中缺少 `logs/engine.log` | 运行 `olivares support bundle` 时未传 `--logs` 或 `--journal` | 加上 `--journal --since "24 hours ago"`（systemd）或 `--logs /path/to/engine.log` 重新运行 |

## 安全与治理说明

- **默认拒绝的配置脱敏：** `config/effective.txt` 会保留键名，但仅当键位于已评审的公开配置白名单中（且不含目录机密或 URL 用户凭据）或值为精确的 `file:`、`env:`、`store:` 引用时才原样输出值；未知键、DSN、凭据及 `OLIVARES_EXTRA_ARGS` 均会被结构性替换为 `[REDACTED]`。
- **机密值不可达：** `secrets/inventory.txt` 使用空封装器（nil sealer）打开机密存储，仅列出元数据（名称、提示、描述、更新时间），`Resolve`/`Get` 路径完全不可达。
- **自由文本通道人工复核：** 日志、状态和校验报告中的自由文本脱敏基于目录形态匹配（API 密钥、JWT、Bearer 令牌、PEM 块、银行卡号、邮箱、IP 及 `key=value` 形态机密）。写入日志行或机密描述中的无结构高熵字符串或目录外个人信息可能无法被规则命中，请勿在描述或日志中粘贴明文机密，并在对外共享前人工审阅归档。

## 常见问题（FAQ）

### 是否提供面向内部研发的 `--no-redact` 参数？

不提供。脱敏处理与默认拒绝的最终安全守卫在 `olivares support bundle` 和 `POST /v1/console/support-bundle` 中均无条件启用。

### 为什么 `config/effective.txt` 中仍显示 `file:/etc/olivares/db.pass` 或 `store:smtp-pass`？

标准机密引用（`file:`、`env:`、`store:`）会原样记录而从不解析，既能让支持工程师确认配置了哪个定位符，又确保底层机密值不会被读取。

### 什么时候该用 `olivares doctor`，什么时候该用 `olivares support bundle`？

需要即时只读主机排查和自动化健康门禁（退出码 `0`、`1`、`2`）时，优先运行 `olivares doctor`。需要生成可携带、带完整性哈希且完成脱敏的 `.tar.gz` 快照交付给应急响应或技术支持团队时，运行 `olivares support bundle`。
