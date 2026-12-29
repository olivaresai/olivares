---
title: 使用 Docker 部署
description: >-
  从 Docker Hub 拉取并验证镜像，然后用 Docker 在生产环境运行 Olivares AI——
  加固的单节点 SQLite、多租户 Postgres、定时 DR 备份、反向代理 TLS 终止、
  升级与 digest 固定。
---

> 部署包通过 Olivares AI Business 渠道提供；此处未验证其发布状态。使用本地 chart 前，请按渠道说明验证包及其发布者。清单示例使用 Olivares AI Business 提供的 `business-install.yaml`。隔离环境安装需要 Olivares AI Enterprise。


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Air-gapped installation requires Olivares AI Enterprise.


本指南面向用 Docker 将 Olivares AI 投入生产的工程师与 SRE。
整个产品是一个单镜像——引擎内嵌 web UI——因此单台主机即可运行
SQLite 拓扑而无需任何外部依赖，在需要时通过 Postgres override 即可获得多租户拓扑。
容器镜像基于 Olivares AI Server 所用的 AlmaLinux 10（含供智能体工具使用的 Node.js 24），并以非 root 用户运行。
在 amd64 上镜像需要支持 x86-64-v2 的 CPU，约 2009 年以后的所有 64 位 Intel 和 AMD 处理器都支持；
更早的处理器以及虚拟机的 qemu64 和 kvm64 CPU 型号不受支持，因此请为虚拟机指定主机的 CPU 型号或
x86-64-v2。在不支持的 CPU 上启动时，容器会说明原因并停止。
每条路径都保持相同的安全默认值：无默认凭据、一次性 setup token、默认开启 TLS，
以及默认启用的 TLS。主机端口默认发布在所有网络接口上，因为这是一台服务器——请按下文有意识地加以限制。

:::note[已发布的容器镜像]
Olivares AI 容器镜像及其签名和校验证明会随每个版本发布至 Docker Hub 与 GHCR。生产使用前请校验所拉取镜像的摘要（digest）。
:::

要从决策页的角度查看所有部署选项及其默认值，参见
[自托管 Olivares AI](/zh/how-to/self-hosting/)。对于断网站点，参见
[在 air-gapped 环境中安装](/how-to/air-gap-install/)；对于横向扩展，
参见下文的 Kubernetes/Helm 路径。

## 1. 拉取并验证镜像

主要的容器拉取来源是 **Docker Hub**：

```bash
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ docker pull "docker.io/olivaresai/olivares:$tag" || docker pull "ghcr.io/olivaresai/olivares:$tag"; }
```

相同的内容也发布到 `ghcr.io/olivaresai/olivares`——按 digest 完全一致，
用作备份和构建 registry。Docker Hub 对**匿名**拉取施加速率限制；ghcr.io 不对公共镜像的匿名拉取
限速——因此当 CI 节点或大规模集群触及上限时，可以先 `docker login`，或改用 ghcr.io 坐标。
Tag **不带前导 `v`**：
`:<version>` 固定一个版本，`:latest` 在两个公开镜像仓库上均浮动
（`linux/amd64`、`linux/arm64`）。加固版 FIPS 140-3 与 STIG 容器镜像通过
`licenses.olivares.ai` 以已签名 `docker load` 归档（仅 `linux/amd64`）分发，
而非作为公开镜像仓库标签发布。

Olivares AI 运行在你自己的主机上，所以运行前先验证。签名是
**无密钥（keyless，Sigstore）**的，针对项目的 GitHub Actions 身份，
并且对任一 registry 工作方式相同——签名与证明（attestation）通过
`cosign copy` 复制到 Docker Hub，因此 digest 相同：

```bash
# fallback: ghcr.io/olivaresai/olivares (same digest)
IMAGE=docker.io/olivaresai/olivares
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
{ crane digest "$IMAGE:$tag" >/dev/null || IMAGE=ghcr.io/olivaresai/olivares; } &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

完整的信任链——校验和签名、SBOM、OpenVEX、SLSA provenance——在
[验证你下载的内容](/zh/how-to/verify-a-release/)中。验证完成后，
请按你所验证的 **digest** 进行部署，绝不要用可变的 tag
（参见 [§8](#8-生产环境按-digest-固定)）。

## 2. 单节点，SQLite

### 使用 `docker run`（加固）

镜像的默认命令在**容器内部**绑定 `0.0.0.0`，以便你用 ingress 在前面承载它；
主机侧端口映射决定暴露面：下面发布在所有主机接口上——改用 `-p 127.0.0.1:8443:8443` 可把控制台留在本机。以非 root、只读、丢弃所有
capabilities 的方式运行：

```bash
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker volume create olivares-data &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares \
  --hostname olivares \
  --user 65532:65532 \
  --read-only \
  --tmpfs /tmp \
  --cap-drop ALL \
  --security-opt no-new-privileges \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  -p 8443:8443 \
  -p 8444:8444 \
  "$img" \
  serve \
    --listen=0.0.0.0:8443 \
    --grpc-listen=0.0.0.0:8444 \
    --data-dir=/var/lib/olivares \
    --checkpoint-interval=1h
```

代码块用 cosign 验证你刚拉取的 digest，验证失败就停止（需要已安装 cosign）。随后它按该 digest 运行镜像，而不是按 tag。

| 标志 | 原因 |
|---|---|
| `--user 65532:65532` | 以烘焙进镜像的非 root `nonroot` UID 运行 |
| `--read-only` | 根文件系统不可变；只有数据卷和 `/tmp` 可写 |
| `--tmpfs /tmp` | 一个可写的临时 tmpfs，因 rootfs 只读而必需 |
| `--cap-drop ALL` | 引擎不需要任何 Linux capabilities |
| `--security-opt no-new-privileges` | 阻止通过 setuid 二进制提权 |
| `--security-opt seccomp=olivares-sessions.json $apparmor` | 会话 seccomp 配置文件，由第一条命令从镜像读取：Docker 默认配置文件，加上会话用来隔离其工具的用户、网络、挂载、PID 和 IPC 命名空间（在 Docker 使用 AppArmor 的主机上，如 Debian 和 Ubuntu，`$apparmor` 还会选择代码块加载的会话 AppArmor 配置文件） |
| `--security-opt systempaths=unconfined` | 在有两人或更多人的服务器上，会话会挂载它自己的 `/proc`；只要 Docker 覆盖着容器 `/proc` 中的条目，内核就会拒绝该挂载。没有此选项，这样的会话不会启动，拒绝信息会指出该选项。Docker 不再覆盖的路径由会话 AppArmor 配置文件拒绝（[测量结果](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)） |
| `--device /dev/net/tun` | 会话通往你网络的路由所需的 TUN 设备（镜像中的 pasta 为每个会话提供独立网络）；没有它，会话只能通过其代理访问 HTTP 和 HTTPS，经 SSH 的 Git 或你网络中的数据库无法连通 |
| `-v olivares-data:/var/lib/olivares` | 持久化数据目录（参见 [§5](#5-运维须知)） |
| `-e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443"` | `OLIVARES_PUBLIC_URL` 是从其他机器打开的地址。在容器内，服务器只能看到容器自身的名称和地址，因此它的证书、它显示的地址和它的通行密钥都以此设置为准：`hostname -f` 给出本主机的完整名称。如果通过其他名称访问服务器，请填写该名称，以及第一个 `-p` 发布的端口。 |
| `-p 8443:8443` | 向**所有主机接口**发布 HTTPS（REST + web UI） |
| `-p 8444:8444` | 向所有主机接口发布 gRPC（摄取与 gRPC API） |

从日志读取一次性 setup token 并创建第一位管理员：

```bash
docker exec olivares olivares first-boot   # the console address(es) + setup state
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

curl -fsS -k -X POST https://127.0.0.1:8443/v1/setup \
  -H 'Content-Type: application/json' \
  -d '{"token":"<olst_ token>","email":"daniel.brooks@larkspur.example","password":"<strong-password>"}'
```

`-k` 接受引擎在首次启动时签发的自签名证书；请通过反向代理
（[§6](#6-反向代理--tls-终止)）或你自己的 TLS 材料将其替换为
真实证书。该 token **只显示一次**，且为一次性使用。

### 使用 Docker Compose

仓库附带一套 Compose stack，它接好数据卷、发布的端口，
以及与上文相同的加固标志：

```bash
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d

# Where the console answers, and whether first setup is still pending:
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares first-boot

# Read the one-time first-boot setup token:
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'

# What is running, and how to stop it. Every command needs the -f: this file lives in
# deploy/compose/, so a bare `docker compose ps` answers "no configuration file provided".
docker compose -f deploy/compose/docker-compose.yml ps
docker compose -f deploy/compose/docker-compose.yml down

# Then open https://localhost:8443 (self-signed TLS by default)
```

`printf` 这一行把从其他机器打开的地址一次性写入 `deploy/compose/.env`：即 `hostname -f` 给出的本主机完整名称。在容器内，服务器只能看到容器自身的名称，因此它的证书、它显示的地址和它的通行密钥都以 `OLIVARES_PUBLIC_URL` 为准。如果通过其他名称访问服务器，请在 `up` 之前修改 `deploy/compose/.env` 中的这一行。

基础文件将镜像默认设为该版本在 `docker.io/olivaresai/olivares`（Docker Hub）上的 tag；
若要进行可验证的生产部署，请在 `deploy/compose/.env` 中将 `OLIVARES_IMAGE`
设为一个 digest 固定的引用（参见 [§8](#8-生产环境按-digest-固定)）。
数据持久化在 `olivares-data` 卷中。

### 自行设定 setup token

服务器会生成一次性 token 并打印在日志中。你也可以自行设定，例如在会生成值并在表单中显示的平台上。
请在以下任一设置中填入至少 32 个随机字符（`openssl rand -hex 32` 打印 64 个）：

| 设置 | 用途 |
|---|---|
| `OLIVARES_SETUP_TOKEN` | token 本身。使用 Compose 时，在 `deploy/compose/.env` 中设置。管理 Docker 的人可以用 `docker inspect` 读取它。 |
| `OLIVARES_SETUP_TOKEN_FILE` | 存放 token 的文件在容器内的路径，例如 Compose 或 Kubernetes secret。UID `65532` 必须能读取它。 |

此时服务器不打印 token，日志会给出设置的名称。token 过短或容易被猜到时，服务器拒绝启动；第一个账户存在后，
服务器不再读取该设置。

### 终端和工具会话无法启动时

缺少会话配置文件的容器可以提供控制台，但会拒绝终端和工具会话。拒绝信息、控制台的入门步骤和**人员**页面都会
指出缺少的选项。

| 缺少什么 | 你会看到什么 |
|---|---|
| 会话 seccomp 配置文件 | 任何会话都无法启动：`operation not permitted`。 |
| 会话 AppArmor 配置文件（在 Docker 使用 AppArmor 的主机上） | 服务器只有一人时会话可以启动；有第二个人后，任何会话都无法启动。在 Debian 13 上使用 29.5 之前的 Docker 时，任何会话都无法启动。 |
| `systempaths=unconfined` | 服务器有第二个人后，任何会话都无法启动。 |

请用上面的代码块重新创建容器；数据卷会保留服务器的数据。用模板创建容器的平台无法加载 AppArmor 配置文件：请用
代码块中的命令在主机上加载一次。

## 3. 多租户 Postgres

对于多租户拓扑，在基础文件之上叠加 Postgres override。
首先设置三个不同的密码。此 Compose 演示只允许使用 `A-Z a-z 0-9 . _ ~ -`，
然后启动栈：

```bash
cp deploy/compose/.env.example deploy/compose/.env   # set three distinct passwords in deploy/compose/.env:
# POSTGRES_SUPERUSER_PASSWORD, OLIVARES_DB_PASSWORD, OLIVARES_ADMIN_PASSWORD
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d
```

该 override 会拉起 `postgres:16-alpine`，在首次初始化时配置**最小权限**的
`olivares_app` 角色和 `olivares` 数据库（通过 `initdb/10-app-role.sh` 运行
规范的 `deploy/postgres/01-app-role.sql`），并用 `--engine=postgres` 将引擎
指向该非超级用户角色。这使得 FORCE-RLS 租户兜底真正生效：
引擎面对超级用户/`BYPASSRLS` 角色时**拒绝启动**。

覆盖文件还会创建 `olivares_admin`，这是一个独立的 `NOSUPERUSER BYPASSRLS`
角色，对引擎表只有只读访问权限。引擎通过 `--admin-dsn` 使用它进行跨租户读取，
包括首次设置。

:::caution[`sslmode=disable` 仅用于网内演示]
override 中的 DSN 使用 `sslmode=disable`，因为两个容器共享同一个 Docker
网络。**生产环境应使用 TLS 并设 `sslmode=verify-full`。** 对于加固部署，
更应选用 Helm chart，配合一个 DSN Secret 和一个托管的（或你自己的）Postgres——参见
[§8](#8-生产环境按-digest-固定)。
:::

## 4. 灾难恢复备份

backup profile 生成定时的、账本连续性安全的 DR 包：存储快照加上签名密钥，
在你的 KEK 下加密，并附带一份各租户链尖（chain tip）的清单。

将口令保存在仓库和镜像之外的私密文件中，并在这台主机之外的安全位置保留一份副本：
没有口令，任何备份包都无法恢复。让备份容器以只读方式访问该文件
（镜像以 UID `65532` 运行）：

```bash
sudo install -d -o 65532 -g 65532 -m 0700 /srv/olivares-dr
sudo install -o 65532 -g 65532 -m 0400 /path/to/private-passphrase /srv/olivares-dr/dr-pass

BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

该作业共享引擎的数据卷，将包写入 `olivares-backups` 卷，并且
把保留策略交给主机：用主机 cron 清理旧包
（`find <backups> -name '*.drbundle' -mtime +14 -delete`）。把该运行包进主机
cron 以实现定时 RPO，并**将 `olivares-backups` 卷异地镜像**——同主机的备份
不构成灾难恢复。用以下命令恢复并验证：

```bash
olivares dr restore --in <bundle> --data-dir <dir> --passphrase-file /path/to/private-passphrase
```

完整的 RPO/RTO、密钥保管和 DR 演练流程随仓库的 DR runbook 一同提供；
更高层的演练在[备份与恢复](/zh/how-to/backup-and-restore/)中。

## 5. 运维须知

**健康检查。** 镜像的健康检查运行 `olivares readyz`，因此引擎就绪后，`docker ps` 和你的平台会显示
`healthy`。引擎还在 HTTPS 端口上响应 `/livez` 和 `/readyz`，供主机或你的编排器探测：

```bash
# liveness — process is up; no dependency checks, so a store outage never restart-loops:
curl -fsS -k https://127.0.0.1:8443/livez

# readiness — store ping (and HA leadership): 200 when serving, 503 when the store is down:
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/readyz` 的可达性就是可用性信号——把它接入你的外部监控
（参见 [用 Prometheus 监控](/zh/how-to/monitor-with-prometheus/)）。

**setup token 只在日志中出现一次**，除非你自行设定了它（[§2](#自行设定-setup-token)）。首次启动会在容器输出中打印一个一次性的
`olst_…` token。请在缓冲区轮转之前用
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`（或 Compose 等效命令）
将其捕获；它在你创建第一位管理员时被消耗。

**备份数据目录。** `/var/lib/olivares`（即 `olivares-data` 卷）保存着
**SQLite 存储、审计签名密钥以及 TLS 材料**。丢失它就会丢失账本的签名身份
并破坏审计连续性，所以请保护并备份该卷——使用 [§4](#4-灾难恢复备份)
中的 DR profile，而非对运行中存储的临时拷贝。

### 在 443 端口上提供控制台

控制台在容器内监听 8443；人们访问的端口由主机的端口映射决定。把 443 发布到它，并声明不带端口的地址，这样启动横幅、证书和
passkey 的 relying party 名称就都使用 443：

- `docker run`：添加 `-p 443:8443`（或用它替换 `-p 8443:8443`）以及 `-e OLIVARES_PUBLIC_URL=https://olivares.example.com`。
- Compose：在 override 文件的 `ports:` 下添加 `- "${OLIVARES_BIND:-0.0.0.0}:443:8443"`，
  并在 `.env` 中设置 `OLIVARES_PUBLIC_URL`（`deploy/compose/README.md`，“Serve the console on port 443”）。

主机端口由 Docker 守护进程打开，因此 `--cap-drop ALL` 保持不变。控制台的端口设置（设置 › 服务器地址，`olivares port set`）在容器中
不适用：它会返回 `port_set_by_deployment` 并提示你修改端口映射，因为在内部移动端口会让映射指向空处。以前保存的端口（从软件包安装
迁移来的数据卷）会保留，但不会被使用。软件包会自行打开 443（[从软件包安装](/zh/how-to/install-from-packages/)）。

## 6. 反向代理 / TLS 终止

开箱即用时引擎提供自己的**自签名**证书，这对评估足够，但不适用于会校验
信任的客户端。在生产环境中，用一个以运营者提供的证书（来自你的 CA 或 ACME）
先把引擎限制到 loopback（`OLIVARES_BIND=127.0.0.1`），再用终止 TLS 的反向代理承载它，并让该代理成为网络上唯一
被暴露的东西。

由于引擎本身讲 TLS，代理通过这个受限端口以 HTTPS 连接它。一个最小的 nginx
server 块：

```nginx
server {
  listen 443 ssl;
  server_name olivares.example.com;

  ssl_certificate     /etc/ssl/olivares/fullchain.pem;   # operator-provided cert
  ssl_certificate_key /etc/ssl/olivares/privkey.pem;

  location / {
    proxy_pass         https://127.0.0.1:8443;   # engine restricted to loopback, own TLS
    proxy_ssl_verify   off;                       # engine cert is self-signed
    proxy_set_header   Host              $host;
    proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header   X-Forwarded-Proto $scheme;
  }
}
```

用 Caddy 的等效配置，它会自动配置一张公开证书：

```caddy
olivares.example.com {
  reverse_proxy https://127.0.0.1:8443 {
    transport http {
      tls_insecure_skip_verify   # the engine's cert is self-signed
    }
  }
}
```

将引擎的主机端口保持绑定在 `127.0.0.1`（上文的默认值），这样只有代理可达。
gRPC 摄取端口（`8444`）用于 collector；只有在你运行分布式拓扑时，才有意地、
用其自己的 TLS 路径暴露它。

### 代理在容器中运行

在独立容器中运行的 Traefik、nginx 或 Caddy，或者 Dokploy、Coolify、Easypanel 等平台的代理，可以在与引擎共享的
Docker 网络上通过未加密的 HTTP 连接引擎。请用 `docker-compose.proxy.yml` 代替 `docker-compose.yml`：

```bash
OLIVARES_PUBLIC_URL=https://olivares.example.com \
  docker compose -f deploy/compose/docker-compose.proxy.yml up --wait --wait-timeout 120
docker network connect olivares_default <proxy container>
```

将域名转发到 `http://olivares:8443`。在平台上，从仓库中选择此文件，通过 HTTP 将你的域名转发到服务 `olivares`
的 8443 端口，并将 `OLIVARES_PUBLIC_URL` 设为该域名的 `https://` 地址。

如果用户从公司网络或 VPN 等私有地址打开控制台，请将 `OLIVARES_LOGIN_TRUSTED_PROXIES` 只设为代理所在的网络。
此文件的默认值信任所有私有网段，因此其中的浏览器可以自行选择其失败的登录计入哪个地址。还要让代理替换
`X-Forwarded-For`；在 nginx 中：`proxy_set_header X-Forwarded-For $remote_addr;`。

使用 `docker run` 时，以 [§2](#使用-docker-run加固) 的代码块为基础，做以下更改：

- 去掉两个 `-p` 选项。
- 添加 `--network <network>`，即代理所在的网络。
- 添加 `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true`。
- 将 `OLIVARES_PUBLIC_URL` 设为代理的 `https://` 地址。没有它，服务器拒绝启动。
- 添加 `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range>`，即该网络的网段：
  `docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'` 会打印它。

:::caution[切勿发布这些端口]
在这种部署中，密码和 token 以未加密的方式经过 8443 和 8444。只有代理网络中的容器可以访问这些端口。
:::

如果登录时提示服务器不信任该反向代理，请把代理的地址加入 `OLIVARES_LOGIN_TRUSTED_PROXIES`，然后重新创建容器。
服务器日志会给出该地址。

## 7. 升级

数据卷在容器替换间保持持久，所以一次升级即为：备份、拉取新的固定 tag、
重新创建容器。

```bash
# docker run: back up first (see §4), then run the whole §2 block again with this line added right
# before its "docker run -d". The old container is removed only once the new image is verified and
# its session profiles are ready, and the olivares-data volume is reused. If a step fails, correct
# what it names and run the whole block again.
if docker container inspect olivares >/dev/null 2>&1; then docker stop olivares && docker rm olivares; fi &&
```

```bash
# Compose: back up first (see §4), pull the new release and re-verify it (see §1):
docker pull docker.io/olivaresai/olivares:<new-version>
# then set OLIVARES_IMAGE to the new digest in .env, and:
docker compose -f deploy/compose/docker-compose.yml up -d
```

重新创建容器不会触及命名卷，因此存储、签名密钥和 TLS 材料会延续过来。
始终**在升级前备份**，并在重新创建之前重新验证新镜像。

已激活 Olivares AI Engineer 或 Olivares AI Business 的容器无需其他步骤：新镜像首次启动时，服务器会在开始提供服务前把新版本的已授权构建下载到数据卷。在该构建不可用期间，它运行已有的已授权构建（[安装许可证](/zh/how-to/install-a-license/#docker-与-compose)）。

## 8. 生产环境按 digest 固定

可变 tag（`:<version>`、`:latest`）用于评估。在生产环境中，请固定你所验证的
**digest**——digest 不可变，且正是你签字确认过的东西：

```bash
docker run ... docker.io/olivaresai/olivares@sha256:<digest> serve ...
```

对于 Compose，在 `deploy/compose/.env` 中设置 digest 引用：

```bash
OLIVARES_IMAGE=docker.io/olivaresai/olivares@sha256:<digest>
```

对于横向扩展和多节点，请使用 `./business-chart` 中的 Helm chart，
并按 digest 固定已发布的镜像。该 chart 的 OCI 发布未经验证（`publication-unverified`：从未从本仓库发布过，registry 一侧无法观测）。
源 chart 命令参见[自托管 Olivares AI](/zh/how-to/self-hosting/)，
完全断网站点参见[在 air-gapped 环境中安装](/how-to/air-gap-install/)。
