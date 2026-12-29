---
title: 自托管 Olivares AI
description: >-
  自行运行 Olivares AI（单个二进制文件、Docker Compose 或 Kubernetes），默认配置安全：
  没有默认凭据、一次性安装令牌、TLS 默认启用、没有强制遥测。
---

> 部署包通过 Olivares AI Business 渠道提供；此处未验证其发布状态。使用本地 chart 前，请按渠道说明验证包及其发布者。清单示例使用 Olivares AI Business 提供的 `business-install.yaml`。隔离环境安装需要 Olivares AI Enterprise。


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.

Olivares AI <!-- release -->`1.0.7`<!-- /release --> 的发布产物已通过 cosign / Sigstore 签名，并附带 SBOM 与 SLSA 来源证明。运行前请先校验下载的每个产物。

Olivares AI **以自托管为先**。整个产品是一个内嵌 Web 界面的静态二进制文件，因此最简单的部署就是一个文件；
多节点和生产环境可以使用 Compose 与 Kubernetes。所有方式的默认配置都同样安全：没有默认凭据、
安装令牌只能使用一次、TLS 默认启用。

没有强制遥测。Olivares AI Community 从不连接 Olivares AI。在线购买的 Olivares AI Engineer 和 Olivares AI Business 会连接 `licenses.olivares.ai`，用于激活许可证并续订其 72 小时租约。Olivares AI Enterprise 合同可以包含由服务器自行验证的许可证，无需该连接。除此之外，离开你网络的只有你自己配置或运行的内容：对你的模型 API 的调用、SIEM 和 webhook 输出、外部嵌入提供商、`olivares upgrade`。

本指南是部署的 **决策页面** — 一览各个选项及其安全默认配置。各场景的逐步安装说明，请参阅从头到尾走完每条路径的入门教程：
[单节点（systemd）](/zh/tutorials/getting-started/single-node/) ·
[Docker Compose](/zh/tutorials/getting-started/docker-compose/) ·
[Kubernetes/Helm](/zh/tutorials/getting-started/kubernetes/) ·
[气隙环境（air-gapped）](/zh/tutorials/getting-started/air-gapped/)。若想先对产物做加密验证，请参阅
[验证你下载的内容](/zh/how-to/verify-a-release/)；对于离线站点，请参阅
[在气隙环境中安装](/how-to/air-gap-install/)。

**NATS 事件传递：** Core NATS 桥接和 NATS JetStream 需要 Olivares AI Business Identity & Scale。Olivares AI Community 在进程内传递事件。

## 安全默认配置（所有路径）

| 默认配置 | 行为 |
|---|---|
| **凭据** | 无。首次启动会打印一个 **一次性、单次使用的安装令牌**（`olst_…`）；你用它创建第一个管理员。 |
| **TLS** | 默认启用。`--insecure`（明文）仅用于本地开发。 |
| **绑定** | 默认绑定**所有网络接口**（`:8443`、`:8444`）——这是一台服务器。传入 `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444` 可将其限制在本机。 |
| **许可证** | 在开放（AGPL）二进制文件中，许可证采用 **离线**校验（Ed25519），且仅用于证明，它绝不对开放产品设门槛或使其降级，这一点不会改变。Olivares AI Business 在一个订阅中包含 Regulated Operations、AI Runtime Security、Compliance Packs 和 Identity & Scale。客户可以启用或禁用每个产品系列。Olivares AI Engineer 和 Olivares AI Business 使用同一份授权二进制文件。其余商业代码不公开。 |
| **遥测回传（Telemetry-home）** | 关闭。使用在线购买的 Olivares AI Engineer 或 Olivares AI Business 时，服务器会在每次启动后约一分钟内通过 `licenses.olivares.ai` 续订许可证。 |

## 软件包仓库（推荐）

在 Linux 服务器上，请通过已签名的软件包仓库（`https://packages.olivares.ai`，OpenPGP 指纹
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）安装 Olivares AI。Alpine、直接下载软件包及
防火墙规则见[从软件包安装](/zh/how-to/install-from-packages/)。

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

请在 POSIX Shell（`bash`、`sh` 或 `zsh`，不支持 `fish`）中运行。

## 选项 1 — 单一二进制文件

构建这个唯一的静态产物（纯 Go 的 SQLite 存储，因此无需 C 工具链）并运行它：

```bash
task build                      # compiles ./bin/olivares with the web embedded
./bin/olivares serve \
  --listen 127.0.0.1:8443 \
  --grpc-listen 127.0.0.1:8444 \
  --data-dir /var/lib/olivares
```

首次启动时，引擎会打印安装横幅：

```text
=== FIRST-BOOT SETUP ===
No accounts exist yet. Open the console and create the first administrator
with this one-time token — setup also creates your first organization and
makes that administrator its owner:

  Console:  https://127.0.0.1:8443
  Token:    olst_…

The console serves HTTPS with this server's own certificate on first boot. Trust
it once from /trust in your browser instead of clicking through the warning.

Passkeys will not work at that address:
a browser will not run a passkey ceremony at an IP address. Reach the
console by a host name.
On this machine the same console also answers at
  https://localhost:8443
and at that address the relying party is derived from the name, which the
verifier accepts.

The token is shown ONCE and is
single-use. Prefer the API? POST /v1/setup {"token":"…","email":"…",
"password":"…"} — add "organization":"…" to name it (default: "Default
Organization"). The reply carries the new organization's tenant_id.
========================
```

创建第一个管理员，然后登录：

```bash
curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'

curl --cacert /var/lib/olivares/tls.crt -fsS -X POST https://localhost:8443/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

数据目录保存着 SQLite 数据库、审计签名密钥和 TLS 材料 — 请备份并妥善保护它。

### 使用公司的证书

当有人从 `https://<名称>:8443/trust` 安装服务器自有的证书颁发机构后，浏览器就会信任服务器；如果服务器提供公司的证书，浏览器会立即信任它。要让服务器提供公司的证书：

1. 在 **设置 › 服务器地址** 中保存服务器地址。证书必须包含该地址。
2. 在 **证书** 中，粘贴或选择证书链（先是服务器的证书，然后是中间证书，PEM），并选择其私钥文件（PEM，不带密码短语）。页面从不显示密钥：只显示文件名、大小和密钥算法，例如“RSA 密钥，2048 位”。同时包含证书链和密钥的文件放在证书链字段中，页面会从中取出密钥。
3. 选择 **上传并使用**。正在运行的服务器立即提供该证书，不会重启。

在终端中，`olivares certificate upload --cert chain.pem --key server-key.pem` 完成同样的操作，`olivares certificate show` 显示正在使用的证书。

更改需要管理操作的额外验证（totp 或通行密钥），审计记录会记下每次更改。服务器会拒绝与证书不匹配的密钥、弱于 RSA 2048 或 ECDSA P-256 的密钥、已过期或未包含服务器地址的证书，以及未到达证书颁发机构的证书链。被拒绝的上传不会更改任何内容。请先将 `.pfx` 或 `.p12` 文件转换为 PEM：`openssl pkcs12 -in company.pfx -nokeys -out chain.pem` 和 `openssl pkcs12 -in company.pfx -nocerts -nodes -out server-key.pem`。

服务器将密钥写入它保存自身 TLS 密钥的位置：数据目录中的 `tls.key`，只有服务器的账户可以读取。没有任何路由会返回它。使用公司证书期间，服务器将自身的密钥对保存为 `tls.crt.local` 和 `tls.key.local`。**使用服务器自有的证书颁发机构**（或 `olivares certificate revert --yes`）会恢复该密钥对。每个被上传替换或被恢复操作移除的证书都保存为 `tls.crt.operator-<UTC>` 和 `tls.key.operator-<UTC>`。服务器保留最新的三对，并删除更早的。不再需要时，请手动删除它们。

### 自定义数据目录（`layout: custom`）

默认原生布局是 `/var/lib/olivares`。签名的服务适配器（`install.sh --data-dir`、
`scripts/install-service.sh`）按 **形状** 接受 **自定义** 数据目录，而不是按
允许列表。所有权清单记录 `"layout": "custom"`（`INSTALL.md`）。

SDD 04 §6：每个可配置字段声明 owner、schema、accepted sources 和 validator。
此处适配器拥有专用目录；操作者拥有父目录。以下是适配器自己的拒绝字符串
（`scripts/install-service.sh`）：

| Condition | What the adapter prints and exits 1 |
|---|---|
| Path is not `/*/*` (a top-level directory) | `custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir` |
| The data directory would contain the binary, config or unit | `custom data directory $data_dir must not contain the installed path $path` |
| Any path component is a symbolic link | `path component is a symbolic link ($prefix -> …); pass the resolved path instead of provisioning through a link: $1` |
| Parent of a new custom directory does not exist | `parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")` |
| Existing system directory mode is not 0700 or 0750 | `existing system data directory mode is $data_mode; require 0700 or 0750` |
| Path is under `/dev`, `/proc` or `/sys` | `data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory` |

`install-agentops.sh` 对 `OLIVARES_DATA_DIR` 使用同一条两级规则：
`OLIVARES_DATA_DIR must name a dedicated directory at least two levels deep
(for example /srv/olivares), not a top-level directory`。它尊重 `OLIVARES_DATA_DIR` 和显式选择的
`OLIVARES_WORKSPACE_DIR`。

该单元把目录渲染为 `ReadWritePaths=<data-dir>`。它设置 `ProtectHome=false` 和
`PrivateTmp=false`，因此 `/home`、`/root`、`/run/user`、`/tmp` 或 `/var/tmp` 下的目录
无需额外挂载。安装程序会提示 `/tmp` 和 `/var/tmp` 可能在启动时或按定时器被清空。

仅当其索引路径上的 unit 用该目录执行引擎，或 preserve 已在服务配置旁留下卸载
证人时，`olivares uninstall` 才接受该自定义目录。用 `olivares doctor` 诊断记录的
AgentOps 布局 — 见
[故障排查](/zh/how-to/troubleshooting/#agentops-layout-check)。

软件包安装的默认仍是 `/var/lib/olivares`。见
[从软件包安装](/zh/how-to/install-from-packages/)。macOS 见
[使用 Homebrew 安装](/zh/how-to/install-from-homebrew/)。

## 选项 2 — Docker Compose（单节点，SQLite）

仓库提供了一套 Compose 栈：

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Read the one-time first-boot setup token from the logs:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# Then open https://localhost:8443 (self-signed TLS by default)
```

`printf` 这一行把从其他机器打开的地址一次性写入 `deploy/compose/.env`：即 `hostname -f` 给出的本主机完整名称。在容器内，服务器只能看到容器自身的名称，因此它的证书、它显示的地址和它的通行密钥都以 `OLIVARES_PUBLIC_URL` 为准。如果通过其他名称访问服务器，请在 `up` 之前修改 `deploy/compose/.env` 中的这一行。

若要使用多租户的 Postgres 后端，请设置好密码并叠加 Postgres override：

```bash
cp deploy/compose/.env.example deploy/compose/.env     # set the two passwords
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

:::note[端口在哪些主机接口上监听]
容器的默认命令在 *容器内部* 绑定 `0.0.0.0`；谁能访问它由主机侧的端口映射决定。Compose 栈默认在主机的所有接口上发布端口 8443 和 8444：在 `deploy/compose/.env` 中设置 `OLIVARES_BIND=127.0.0.1` 可将它们限制在主机本身。若不使用 Compose 运行单个容器，请按照[使用 Docker 部署](/zh/how-to/docker-deployment/)中加固的 `docker run` 步骤操作。如果由容器中的反向代理终止 TLS，请使用不发布任何端口的 `docker-compose.proxy.yml`：[代理在容器中运行](/zh/how-to/docker-deployment/#代理在容器中运行)。
:::

## 选项 3 — Kubernetes（Helm）

部署包通过 Olivares AI Business 渠道提供；此处未验证其发布状态。使用本地 chart 前，请按渠道说明验证包及其发布者。清单示例使用 Olivares AI Business 提供的 `business-install.yaml`。隔离环境安装需要 Olivares AI Enterprise。

```bash
# Set these inputs from the authenticated Business channel after verification.
helm upgrade --install olivares "$BUSINESS_CHART_PACKAGE" \
  --set image.repository="$BUSINESS_IMAGE_REPOSITORY" \
  --set image.digest="$BUSINESS_IMAGE_DIGEST"
```

## 选择拓扑

| 拓扑 | 适用场景 | 存储 | 事件总线 |
|---|---|---|---|
| **单一二进制文件** | 单节点、实验室、小型 estate、气隙 | SQLite（内嵌） | 进程内 |
| **分布式** | 多主机、扩容、多租户 | Postgres + RLS | 进程内 + **NATS 桥接**（`OLIVARES_BUS_CONFIG`；跨节点投递诚实地为至多一次） |
| **气隙** | 不允许出站流量 | SQLite 或 Postgres | 进程内（边界内可选 NATS 桥接） |

**数据平面（采集器）始终运行在你自己的基础设施上** — 服务器是唯一由你选择托管位置的部分。
[架构概述](/zh/explanation/architecture/overview/)阐述了其中的权衡取舍。

## 连接真实数据源

全新安装的 estate 是空的。接入真实数据源（Postgres pgAudit、CloudTrail、来自 agent 的 OpenTelemetry、eBPF），使访问图（access map）填充起来 — 参阅
[连接数据源](/zh/how-to/connect-a-source/)和
[连接 Claude Code](/zh/how-to/connect-claude-code/)。关于配置面，请参阅 [配置参考](/zh/reference/configuration/)。
