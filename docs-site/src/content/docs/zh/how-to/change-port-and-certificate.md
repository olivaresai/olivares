---
title: "更改端口和证书"
description: >-
  将控制台从端口 8443 移到 443 或其他端口，使用贵公司的证书（单一名称、通配符或
  Let's Encrypt 证书链）或改回服务器自己的证书，在前面放置 nginx，并在控制台无法访问时
  从服务器上恢复。
---

默认情况下，服务器在 **端口 8443** 上监听，并提供 **其自身证书颁发机构** 签发的证书；每台设备
从服务器的 `/trust` 页面信任它一次。两者可以单独更改：换端口不换证书，换证书不换端口。

这两项更改都需要系统管理权限，并且必须先将 **设置 › 登录 › 管理操作的额外验证**
设为验证器验证码或通行密钥；未启用时，服务器会拒绝更改。运行下方 CLI 命令前，请先执行
`olivares login` 登录。每次更改都会记入审计日志。

## 更改端口

**在控制台中：** 设置 › 服务器地址 › 端口。输入端口（例如 `443`），选择 **保存并重启** 并确认。
服务器会先检查能否在该端口上监听，然后保存端口并重启。控制台会等待服务器在新地址上响应，
并在那里打开同一页面。

**使用 CLI：**

```sh
olivares port show
olivares port set 443
olivares port set 0     # back to the deployment's port, 8443 by default
```

端口与服务器的设置一起保存。重启和升级后依然有效，无需编辑 unit 文件或环境文件。如果你在旧端口上
保存过服务器地址（例如 `https://ai.example.lan:8443`），该地址会改到新端口；证书名称、通行密钥的
来源和邀请链接也随之更改。更改前创建的通行密钥仍然可用，因为通行密钥属于服务器的名称，而不是端口。
`olivares port set` 还会更新 CLI 自己保存的登录信息。在服务器上，`olivares readyz` 和
`olivares doctor` 会从服务器自己的记录中读取新端口。

服务器会拒绝它无法监听的端口，并保留当前端口：

| 你输入的内容 | 服务器的回应 |
|---|---|
| `70000`、`abc` | 控制台接受的端口号为 1 到 65535。 |
| `0` | 控制台无法保存零值。运行 `olivares port set 0`，或向 `PUT /v1/server/port` 发送 `{"port": 0}`，可恢复部署时的端口。 |
| 其他程序正在使用的端口，或 8444（服务器自己的 gRPC 端口） | 正在使用 |
| 在不允许的安装上使用低于 1024 的端口 | 不允许（见下文） |

如果之后某次启动无法使用已保存的端口（例如服务器停止期间被其他程序占用），服务器会改为在 8443
上监听，并在 设置 › 服务器地址 中说明原因。

`--listen` 仍然指定网络接口。如果你的部署传入的 `--listen` 使用 8443 以外的端口（例如
`OLIVARES_EXTRA_ARGS="--listen=:9443"`），则以该端口为准：控制台和 CLI 会说明这一点且不做任何更改。
要从控制台管理端口，请从 `/etc/olivares/olivares.env` 中删除它。

## 低于 1024 的端口（按安装方式）

低于 1024 的端口（包括 443）需要一项权限，引擎是否拥有取决于安装方式：

- **deb 和 rpm：** 服务的 unit 只授予引擎使用这些端口的权限（`CAP_NET_BIND_SERVICE`）；
  引擎启动的任何程序都不会继承它。`olivares port set 443` 可以正常使用。
- **OpenRC（Alpine）：** 服务没有这项权限，因此服务器会拒绝低于 1024 的端口。请使用
  1024 及以上的端口，或使用反向代理。
- **容器：** 服务器在容器内继续监听 8443；用户通过容器发布的端口访问。请更改端口映射，
  例如 `docker run -p 443:8443`，或在 Compose 的 `ports:` 下写 `"443:8443"`，并设置
  `OLIVARES_PUBLIC_URL=https://<名称>`。控制台和 `olivares port set` 会说明这一点且不做任何更改。
  请参阅[使用 Docker 部署](/zh/how-to/docker-deployment/)。
- **Olivares AI Server 镜像：** 控制台保持在 8443，端口 443 已经通过防火墙的重定向访问到它。那里暂时
  还不能更改端口。

## 更改证书

**在控制台中：** 设置 › 服务器地址 › 证书 › 上传。提供证书链及其私钥，均为 PEM 格式。
**使用 CLI：**

```sh
olivares certificate show
olivares certificate upload --cert chain.pem --key server-key.pem
olivares certificate revert --yes
```

服务器会检查私钥是否匹配且强度足够、证书当前是否有效并包含服务器地址，以及证书链能否到达某个
证书颁发机构，然后无需重启即可提供该证书。检查失败时不做任何更改。

- **单一名称：** 当服务器地址为 `https://ai.example.lan` 时，使用 `ai.example.lan` 的证书。
- **通配符：** `*.example.lan` 的证书覆盖 `https://ai.example.lan`。
- **Let's Encrypt 或其他公共证书颁发机构：** 上传 `fullchain.pem`（先是服务器证书，再是中间证书）
  和 `privkey.pem`。续期后，用同样的方式上传新的证书对。

**还原** 会把上传的证书对放到一边，无需重启即可重新提供服务器自身证书颁发机构的证书。只信任贵公司
证书颁发机构的设备会发出警告，直到它们从 `/trust` 信任服务器自己的证书颁发机构。

## 让服务器自行续期证书

如果您的 DNS 提供商是服务器支持的，服务器可以为自己的地址向 Let's Encrypt（或其他 ACME 机构）申请证书，
并在到期前 30 天续期。它用您的 DNS 提供商发布的 TXT 记录证明域名，因此不需要公开端口。目前支持
Cloudflare，使用能够编辑您区域 DNS 记录的 API 令牌。

请先在 设置 › 服务器地址 中把人们输入的服务器地址保存为 `https` 名称。证书必须包含该地址。若部署用
`--tls-cert` 和 `--tls-key` 自行指定了证书对，则沿用该证书对：请在那里更改。

**在控制台中：** 设置 › 服务器地址 › 服务器自行续期的证书。填写联系地址、DNS 提供商及其令牌，然后选择
**保存并获取证书**。令牌是密码字段，之后不会再显示。**使用 CLI：**

```sh
olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
olivares certificate acme show
olivares certificate acme remove --yes
```

`--token-file -` 从标准输入读取令牌。令牌绝不会成为命令参数。`--directory` 指定另一个 ACME 机构的
`https` 地址；省略时使用 Let's Encrypt。省略 `--token-file` 时，保留之前保存的令牌。

- 保存需要系统管理权限和管理操作的额外校验（设置 › 登录）。令牌进入密封的机密存储，
  绝不会被返回、写入日志或审计。
- 保存后立即获取证书。只有当机构签发了证书且服务器检查通过后，服务器才开始提供新证书。
  `olivares certificate acme show` 会说明最近一次尝试的结果。
- 服务器每天检查所提供的证书是否到期，并在到期前 30 天续期。每次签发都记入系统账本。
- **停止续期**（或 `acme remove --yes`）会忘记设置和令牌。当前提供的证书保留到过期。
  `olivares certificate revert --yes` 可重新提供服务器自己的机构。

## 在反向代理之后

TLS 监听端口启用 HTTP/2。经过验证的最早软件包是 Debian 12 上的 nginx 1.22.1。同一文件也通过了 Ubuntu 24.04 上 nginx 1.24.0 的 `nginx -t` 检查。

[`deploy/reverse-proxy/nginx.conf`](https://github.com/olivaresai/olivares/blob/main/deploy/reverse-proxy/nginx.conf)
是一个完整示例：nginx 使用你的证书在 443 上终止 TLS，并把每个请求转发给 `127.0.0.1:8443` 上的
服务器。服务器的测试发送的正是此文件设置的请求头。在服务器上：

1. 让服务器只在本机可达：`OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"`。
2. 保存用户输入的服务器地址，**不带端口**：`https://olivares.example.com`，在 设置 › 服务器地址 中
   或通过 `OLIVARES_PUBLIC_URL` 设置。通行密钥就在这个确切地址上创建和使用。
3. 设置 `OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32`。服务器会在来自该源地址的连接上接受
   `X-Forwarded-Host`、`X-Forwarded-Proto` 和 `X-Forwarded-For`。
   能连接同一回环监听端口的其他本地进程也属于这个信任范围。在共享主机上，先通过网络隔离或访问控制
   确保只有 nginx 能连接该端口，再启用此设置。

如果登录时提示此服务器不信任该反向代理，服务器日志会给出代理连接时使用的地址。请将其加入
`OLIVARES_LOGIN_TRUSTED_PROXIES`，然后重启服务器。

在容器中运行的代理也可以通过未加密的 HTTP 连接服务器：参见
[代理在容器中运行](/zh/how-to/docker-deployment/#代理在容器中运行)。

前面有代理时，不要更改服务器的端口，而应更改代理。

## 如果控制台无法访问

在服务器上停止引擎，执行修复，然后重新启动引擎：

```sh
sudo systemctl stop olivares
sudo -u olivares olivares admin address --data-dir /var/lib/olivares --actor "$USER" --reason "read the address"
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --port 0 --actor "$USER" --reason "console unreachable" --yes
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --revert-certificate --actor "$USER" --reason "wrong certificate" --yes
sudo systemctl start olivares
```

不带参数时，该命令显示上次启动提供的地址，以及已保存的端口和地址。`--port 0` 恢复为部署的端口，
`--revert-certificate` 重新提供服务器自身证书颁发机构的证书。每次修复都会连同你提供的 `--actor`
和 `--reason` 一起记入审计。
