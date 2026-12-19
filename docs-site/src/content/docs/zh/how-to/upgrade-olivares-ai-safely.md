---
title: "安全升级 Olivares AI"
description: >-
  跨 DEB、RPM、Docker Compose 与 Olivares AI Server 的受控升级、
  升级前快照与 DR 备份、健康验证、安全回滚，以及 Community、Engineer 与 Business 之间的版本迁移。
---

Olivares AI 升级会替换引擎二进制文件，同时保留数据目录、审计签名密钥与 TLS 材料。引擎在启动时会自动应用前向模式迁移。由于旧版二进制文件会拒绝比其支持版本更新的核心模式，升级前务必先完成已验证的备份。

有关发布频道与离线包的完整说明，请参阅[升级与回滚](/zh/how-to/upgrade-and-rollback/)。

## 1. 升级前快照与备份最佳实践

在任何升级（包括常规补丁发布）之前，请使用**当前已安装**的版本执行灾难恢复备份：

引擎运行期间，`olivares dr backup` 会通过引擎将此次备份记录到审计账本中。请先用运行备份的同一账号登录一次 CLI（`sudo` 以 `root` 身份运行，因此只用你自己的非 root 账号登录不够），或传入 `--token-file <file>`（或设置 `OLIVARES_TOKEN`）：

```bash
sudo olivares login
```

请使用 superadmin 账户登录，或使用 superadmin 账户的令牌（`olivares tokens issue --superadmin`）：备份的 ledger 条目属于整个服务器，因此任何角色的组织令牌都会在备份开始前被拒绝。

```sh
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

对于 PostgreSQL 部署，请使用 `--engine postgres` 并传入 `--dsn`、`--owner-dsn` 和 `--admin-dsn`（`pg_dump` 处理 `FORCE ROW LEVEL SECURITY` 表时必须提供）。在变更二进制文件前验证备份包：

```sh
sudo olivares dr verify \
  --in /var/backups/olivares/pre-upgrade-<timestamp>.drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

请将口令文件或 KMS 密钥（`--kek-key-file`）保存在主机外部。在使用 systemd 的 DEB 和 RPM 主机上，软件包升级还会在 `/var/lib/olivares/backups/pre-upgrade/` 下保存本地迁移前快照（保留最近 3 份）；PostgreSQL 主机需要在 `/etc/olivares/olivares.env` 中配置 `--admin-dsn` 并具备 `pg_dump`。

## 2. 按安装方式升级

### Debian 与 Ubuntu（DEB）

Community：

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares
```

Engineer 或 Business（从 `olivares activate` 配置的已授权频道更新）：

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

### RHEL、AlmaLinux、Rocky Linux 与 Fedora（RPM）

Community 或付费版本（在启用 SELinux targeted 的主机上会同时升级 `olivares` 或 `olivares-business` 与 `olivares-selinux`）：

```sh
sudo dnf upgrade 'olivares*'
```

软件包升级会在获取迁移前快照后以新版本重启正在运行的 `olivares` 服务，并保持已停止的服务处于停止状态。

### Docker 与 Docker Compose

拉取目标镜像标签，并使用相同的持久化数据卷重建容器：

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d
```

已激活 Engineer 或 Business 的容器会在提供服务前自动将匹配的已授权构建下载到数据卷内的 `ota/` 目录。切勿对软件包管理的 `/usr/bin/olivares` 运行 `olivares upgrade`（按设计会以退出码 `2` 拒绝）。

### Olivares AI Server（一体机）与独立二进制安装

在 Olivares AI Server 上触发一体机更新单元：

```sh
# Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
sudo systemctl start olivares-appliance-update.service

# Community builds (unlicensed):
sudo dnf upgrade
```

在独立二进制安装（`install.sh`）上，先预览计划，再执行升级：

```sh
olivares upgrade --check
sudo olivares upgrade
```

对于已授权的独立二进制文件，请指定当前激活的版本（`--edition engineer` 或 `--edition business`），避免拉取仅含 Community 的公共频道。

## 3. 升级后验证健康状态

确认运行版本、频道状态与主机检查：

```sh
olivares version
olivares upgrade --check
sudo olivares doctor
```

在引擎的 HTTPS 监听器上验证存活性与就绪性端点：

```sh
curl -fsS -k https://127.0.0.1:8443/healthz
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/healthz` 确认 HTTP 服务器正在响应（`200 {"status":"ok"}`）；`/readyz` 确认存储连通性（以及适用时的 HA 主节点状态）正常后，再将流量切回节点。

## 4. 安全回滚

`olivares upgrade --force-rollback` 允许安装旧版可执行文件并写入审计记录，**但旧版二进制文件会拒绝比其支持范围更新的核心模式**（包括增量迁移）。切勿手动修改迁移历史。

在模式推进后执行回滚：

1. 停止引擎（`sudo systemctl stop olivares` 或停止容器）。
2. 保留已升级的数据目录、配置、TLS 材料与外部密封密钥以供核对。
3. 使用**前一版本的二进制文件**恢复步骤 1 中创建的升级前 `.drbundle`（参阅[备份与恢复](/zh/how-to/backup-and-restore/)）。
4. 确认账本连续性与审计密钥校验均通过后，启动前一版本并重新检查 `/readyz`。

## 5. 版本迁移（Community → Engineer → Business）

依据版本模型：

- **Community**（免费，AGPL-3.0）：提供单人或小型服务器所需的基础能力: 会话、对话、个人提供商、终端、文件、Git、本地用户、备份、更新、操作系统隔离以及签名审计记录。
- **Engineer**（US$19/月或 US$190/年，1 台活跃服务器）：包含 Community 的全部功能，并增加多会话驾驶舱、访问图谱、规则、技能、知识库、MCP 服务器、用量与限额、面向个人的文件夹授权、共享提供商以及智能体使用的密钥。
- **Business**（US$99/月或 US$990/年，1 台活跃服务器）：包含 Engineer 的全部功能，并增加组织身份（SSO/LDAP）、群组与部门、管理员分配的提供商与限额、成员门户、跨人员监管、连接、记录导出与留存、合规以及车队管理。全部四个 Business 功能家族均包含在内，且不限用户数。

从 Community 原地升级到 Engineer 或 Business：

```sh
sudo olivares activate
sudo olivares license status --data-dir /var/lib/olivares
```

在 DEB 和 RPM 主机上，`olivares activate` 会配置授权频道并将软件包切换为 `olivares-business`（同时承载 Engineer 与 Business）。若授权频道尚未发布你当前的引擎版本，请在发布后运行 `sudo olivares edition-switch`。如需将许可证迁移到另一台服务器，请在旧主机运行 `sudo olivares deactivate`（或在新主机运行 `sudo olivares activate --transfer`，每 30 天最多迁移 3 次）。

若许可证停用或过期，已存储的数据仍可读取、导出和删除；付费路由在重新激活前会返回 `403 edition_required`。
