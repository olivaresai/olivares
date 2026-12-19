---
title: "配置自定义 CA 证书包与企业出站 TLS 代理"
description: >-
  企业级操作手册：在 Linux、systemd 与容器部署中信任私有企业根 CA，配置
  HTTPS_PROXY 与 NO_PROXY 出站代理规则，并在连接器、模型提供商与隔离会话中保持严格 TLS 验证。
---

## 执行摘要

本手册介绍如何在不关闭 TLS 证书校验的前提下，使 Olivares AI 运行在企业出站 HTTPS 代理之后，或与由企业私有证书颁发机构（CA）签发的内部服务通信。将企业根 CA 安装至 Linux 主机信任库（或将 `SSL_CERT_FILE` 指向合并后的根证书包）即可自动向 Olivares AI 引擎、模型提供商、连接器、OIDC 联合认证及隔离代理会话传播信任；同时，合理配置 `HTTPS_PROXY` 与 `NO_PROXY` 可确保出站流量经由企业代理转发而不影响本地控制流量。

## 架构：Olivares AI 如何解析根 CA 与出站代理

Olivares AI 默认对所有出站连接执行 TLS 证书校验，除非运维人员在特定执行器或开发用 CLI 参数中显式开启，否则绝不启用 `InsecureSkipVerify`。

| 组件 | 信任库解析方式 | 出站代理行为 |
|---|---|---|
| **Olivares AI 引擎**（连接器、模型提供商、Webhook） | Go `crypto/x509` Linux 系统根证书（`/etc/ssl/certs/ca-certificates.crt`、`/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`、`/etc/ssl/cert.pem` 等）或 `SSL_CERT_FILE` / `SSL_CERT_DIR`。 | 通过 Go `http.ProxyFromEnvironment` 遵循 `HTTPS_PROXY`、`HTTP_PROXY` 与 `NO_PROXY`（兼容大小写）。 |
| **OIDC / 联合认证**（Olivares AI Business） | 读取主机信任文件与目录（或 `SSL_CERT_FILE` / `SSL_CERT_DIR`），并监测文件大小与修改时间以使更新后的根证书生效。 | 遵循标准代理环境变量。 |
| **隔离代理会话**（每会话出站代理） | 读取 `SSL_CERT_FILE`（或首个 Linux 系统信任包），追加本次运行的临时会话代理 CA，写入权限为 `0600` 的合并证书包并通过 `NODE_EXTRA_CA_CERTS`、`SSL_CERT_FILE`、`REQUESTS_CA_BUNDLE`、`CURL_CA_BUNDLE`、`GIT_SSL_CAINFO` 传递给子进程。 | 会话在引擎会话代理后的隔离网络命名空间中运行，阻断环回地址、主机自身地址、容器桥接网络及 `169.254.169.254`。 |
| **ACME DNS-01 辅助程序** | 继承引擎环境的 `SSL_CERT_FILE` 与 `SSL_CERT_DIR`。 | 继承引擎环境的 `HTTPS_PROXY`、`HTTP_PROXY` 与 `NO_PROXY`。 |
| **CLI（`olivares`）** | 使用系统信任库、`--ca-cert <path>` 或叶证书 SPKI 固定（`--pin-sha256`）。 | 遵循 `HTTPS_PROXY` / `NO_PROXY`。 |
| **部署执行器**（Kubernetes、Nomad、远程 Docker，Olivares AI Business） | 使用系统根证书或在执行器配置中显式指定的 PEM 路径（`ca_file` / `remote_ca_file` / `status_ca_file`）。 | 除 `NO_PROXY` 排除项外遵循环境代理变量。 |

## 前置条件

开始前请准备：

1. **PEM 格式企业 CA 证书**（包含 `-----BEGIN CERTIFICATE-----` 块的 `.crt` 或 `.pem` 文件: 含根 CA 及必需中间 CA，切勿包含私钥）。
2. **企业代理 URL**（例如 `http://proxy.corp.example:3128`）以及必须绕过代理的内部主机名、域名与 CIDR 精确列表。
3. **主机管理员权限（`sudo`）**：用于更新系统 CA 信任库并编辑 `/etc/olivares/olivares.env`（systemd/OpenRC 软件包安装）或容器卷挂载配置（Docker/Compose）。

## 步骤 1：将企业根 CA 安装至 Linux 主机信任库

更新操作系统信任库是最稳妥的方式，因为它在保留公共根 CA 的同时添加企业私有 CA，且会被引擎、联合认证与会话出站代理自动继承。

### Debian 与 Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

该命令会重建 `/etc/ssl/certs/ca-certificates.crt`。

### RHEL、Rocky Linux、AlmaLinux 与 Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

该命令会重建 `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`（以及 `/etc/pki/tls/certs/ca-bundle.crt`）。

### Alpine Linux（OpenRC）

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

该命令会更新 `/etc/ssl/cert.pem`。

## 步骤 2：为 systemd 或 OpenRC 配置 `SSL_CERT_FILE` 与出站代理

软件包安装会从 `/etc/olivares/olivares.env` 读取运维环境变量覆盖（归属 `root:olivares`，升级时保留）。

:::caution[`SSL_CERT_FILE` 会替换默认系统 CA 证书包]
设置 `SSL_CERT_FILE` 后，Go `crypto/x509` 与会话出站代理将**仅读取**该文件而不再读取系统默认 CA 包。若引擎既需要访问内部主机（企业 CA 签发），又需要访问公网端点（如 `api.anthropic.com` 或 `api.github.com`）且代理不对公网流量执行 TLS 重签，请务必先将系统 CA 包与企业 CA 合并为单个 PEM 文件。
:::

### 生成合并 CA 证书包（使用 `SSL_CERT_FILE` 时）

```bash
# Debian/Ubuntu 示例（RHEL 系列请使用 /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem）
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### 在 `/etc/olivares/olivares.env` 中添加代理与信任变量

编辑 `/etc/olivares/olivares.env`，设置企业代理与 `NO_PROXY` 绕过规则：

```dotenv
# 可选：仅在使用自定义合并证书包替代系统信任库时设置
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# 企业出站代理
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# 务必排除环回地址与不应经过代理的内部基础设施
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

重启服务使配置生效：

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## 步骤 3：在容器部署中配置自定义 CA 证书包与代理

在 Docker 或 Docker Compose 部署中，将合并后的 CA 证书包以只读方式挂载进容器，并通过环境变量传入 `SSL_CERT_FILE`、`HTTPS_PROXY` 与 `NO_PROXY`：

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

若在容器内运行原生会话，请按 [使用 Docker 部署](/zh/how-to/docker-deployment/) 与 [各工具网络目标](/zh/reference/network-destinations/) 保留 `/dev/net/tun` 设备映射，使每会话出站代理在保持命名空间隔离的同时继承挂载的 `SSL_CERT_FILE`。

## 步骤 4：配置 CLI 客户端、采集器与引擎入站 TLS

- **CLI 信任引擎**：使用 `olivares login` 登录时传入 `--ca-cert /path/to/corp-root-ca.pem`（或使用 `--pin-sha256 <hash>` 固定叶证书）。本地开发之外切勿使用 `--insecure`。
- **在控制台使用企业服务器证书**：通过 `olivares certificate upload --cert chain.pem --key server-key.pem` 上传证书链与私钥，或在 `/etc/olivares/olivares.env` 中通过 `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key` 固定配置。参阅 [更改端口与证书](/zh/how-to/change-port-and-certificate/)。
- **采集器双向 TLS（Olivares AI Business）**：为核心传递 `--grpc-client-ca /path/to/collector-ca.pem`，要求边缘采集器使用企业 CA 签发的客户端证书完成认证。

## 步骤 5：验证信任链与出站连通性

向用户开放服务前，验证 PEM 证书包与经由代理的实际 TLS 握手：

```bash
# 1. 确认企业 CA 为有效 PEM 并查看主题与有效期
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. 使用同一证书包通过企业代理测试出站 HTTPS 请求
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. 检查引擎健康状态与诊断信息
olivares readyz
olivares doctor

# 4. 查看服务日志确认无 TLS 或代理错误
sudo journalctl -u olivares -n 100 --no-pager
```

## 故障排查

| 现象 | 可能原因 | 解决方法 |
|---|---|---|
| 连接内部代码平台或 IdP 时出现 `x509: certificate signed by unknown authority` | 主机信任库或 `SSL_CERT_FILE` 缺少企业根 CA 或中间 CA | 将完整 CA 链（根 + 中间）加入系统信任库，执行 `update-ca-certificates` / `update-ca-trust extract`，并重启 `olivares`。 |
| 内部主机正常，但公网模型提供商报错 `unknown authority` | `SSL_CERT_FILE` 仅包含私有企业 CA，覆盖了公共根证书 | 将系统 CA 包与企业 CA 合并至同一文件，或移除 `SSL_CERT_FILE` 以改用更新后的系统信任库。 |
| 代理会话内 `node` 或 `curl` 正常，但 `git` 校验 TLS 失败 | 仅在 `NODE_EXTRA_CA_CERTS` 中配置了自定义 CA，未写入系统信任库 / `SSL_CERT_FILE` | 将 CA 安装至系统信任库或引擎 `SSL_CERT_FILE`，由会话出站代理自动同时导出 `GIT_SSL_CAINFO`、`SSL_CERT_FILE` 与 `CURL_CA_BUNDLE`。 |
| 本地健康检查、Postgres 或环回调用超时或返回 `502`/`403` | `NO_PROXY` 遗漏项导致环回或内部服务流量被送往企业代理 | 在 `NO_PROXY` 与 `no_proxy` 中同时添加 `localhost,127.0.0.1,::1` 及内部主机名/CIDR。 |
| 代理认证失败或凭据泄露至日志 | 特殊字符未做 URL 编码，或在脚本中打印了代理 URL | 将凭据保存在 `/etc/olivares/olivares.env`（`0640 root:olivares`），对保留字符进行 URL 编码，条件允许时优先采用 IP 白名单或 Kerberos/mTLS 代理。 |
| 轮换企业 IdP 的 CA 后 OIDC 登录失败 | 新 CA 尚未生效前即移除了旧 CA | 轮换期间同时保留新旧 CA，运行 `update-ca-certificates` / `update-ca-trust extract`，验证登录成功后再移除旧 CA。 |

## 安全与治理注意事项

- **防止信任库劫持**：Olivares AI 会阻止不受信任的工作区项目配置覆盖 `SSL_CERT_FILE` 或 `NODE_EXTRA_CA_CERTS`，且 MCP 网关（Olivares AI Engineer）在启动受管 MCP 服务器时会剥离用户提供的 `SSL_CERT_FILE`、`SSL_CERT_DIR`、`NODE_EXTRA_CA_CERTS`、`REQUESTS_CA_BUNDLE`、`CURL_CA_BUNDLE`、`AWS_CA_BUNDLE` 及代理环境变量。
- **生产环境绝不关闭 TLS 校验**：避免在 CLI 使用 `--insecure` 或在部署执行器使用 `insecure_skip_verify`；通过配置正确的 CA 证书包防御中间人攻击。
- **保护 `/etc/olivares/olivares.env`**：保持严格权限（`root:olivares`，模式 `0640`），尤其在 `HTTPS_PROXY` 包含凭据时。

## 常见问题（FAQ）

### 是否需要为代理会话单独配置 `NODE_EXTRA_CA_CERTS`、`REQUESTS_CA_BUNDLE` 和 `GIT_SSL_CAINFO`？
不需要。只要将企业 CA 安装至 Linux 主机信任库（或配置在引擎的 `SSL_CERT_FILE` 中），Olivares AI 的每会话出站代理就会自动将主机证书包与临时会话代理 CA 合并，并自动向每个会话导出 `NODE_EXTRA_CA_CERTS`、`SSL_CERT_FILE`、`REQUESTS_CA_BUNDLE`、`CURL_CA_BUNDLE` 与 `GIT_SSL_CAINFO`。

### 是否应同时设置大写（`HTTPS_PROXY`、`NO_PROXY`）与小写（`https_proxy`、`no_proxy`）变量？
是的。Go `net/http` 优先读取大写再回退小写，而部分子进程工具优先读取小写。保持大小写一致设置可避免路由分叉。

### 在引擎上设置 `HTTPS_PROXY` 会绕过 Olivares AI 的会话网络隔离吗？
不会。原生代理会话仍受限于独立网络命名空间、套接字过滤器与每会话出站代理，依然禁止访问服务器环回地址、主机自身地址、容器网络及链路本地云元数据服务（`169.254.169.254`）。

### 如何查看各编程工具需要防火墙与企业代理放行的具体目标地址？
请查阅 [各工具网络目标](/zh/reference/network-destinations/)，其中列出了每个受支持工具的模型 API、厂商登录主机与包仓库地址。
