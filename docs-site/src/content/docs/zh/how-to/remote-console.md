---
title: 在局域网之外访问控制台
description: 检查控制台的本地暴露情况，并使用私有 tailnet 或具名隧道进行远程访问。
---

以系统管理员身份打开**设置 → 登录与安全 → 控制台访问**。该卡片会显示 HTTP/HTTPS 和 gRPC
监听器、本地地址、传输方式、公共 URL 以及管理操作增强认证策略。`olivares doctor` 会根据已保存的
启动记录增加一项 `console-exposure` 检查。如果已为此本地引擎保存了 CLI 登录，它还会读取当前策略；
否则它会把策略报告为 `not read`。经过认证的 API 是 `GET /v1/console/exposure`。

**外部可达性没有经过验证。** 存在监听器或声明的 URL，并不能证明网络之外的手机能够访问该服务。
请把报告的监听器地址与主机当前的套接字进行比对：

```sh
ss -ltn
```

在保存受管公共 URL 之前，请在**管理操作增强认证**下启用验证器代码或通行密钥
（passkey）。策略 `none` 会被拒绝。只要仍记录着受管公共暴露，增强认证就不能降为 `none`。首次
启动及其受保护的设置流程仍可继续使用。

请在注册通行密钥之前确定最终的 HTTPS 主机名：通行密钥绑定到依赖方（relying party）的主机名，
该主机名变更后可能无法再使用。在配置新地址期间，请使用验证器代码进行管理操作增强认证，然后从最终
地址注册通行密钥。

## 通过 tailnet 进行私有访问

1. 在服务器和手机上安装 Tailscale 客户端，并使用你自己的 tailnet 账户登录。
2. 配置 [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve)，让它代理引擎的
   本地监听器。请使用受信任的 HTTPS 来源并验证其证书；Serve 的 HTTPS 主机名就是手机要打开的地址。
   Serve 只对你的 tailnet 私有；Funnel 会把服务公开。
3. 用 `tailscale serve status` 检查路由。如果希望 Olivares AI 对外通告该地址，请把 HTTPS 地址保存到
   **控制台访问 → 公共 URL**。保存只是记录该地址；需要重启引擎才会生效。保存并不会配置 Tailscale。
   显式的 `--public-url` 或 `OLIVARES_PUBLIC_URL` 优先于已存储的地址。
4. 在手机上关闭 Wi-Fi，保持 Tailscale 连接，然后打开该地址。登录并启动一个会话，确认实时活动仍在
   持续流式传输。

浏览器必须信任该 HTTPS 证书。在受支持的移动浏览器上，使用**安装应用**或**添加到主屏幕**来安装
控制台 PWA。

## 通过具名 Cloudflare Tunnel 进行公共访问

在你的 Cloudflare 账户中创建一个远程管理的具名隧道，使用稳定的 HTTPS 主机名，并路由到引擎实际的
本地监听器。请在 Cloudflare 中为该监听器配置源站证书信任。请使用具名隧道：Cloudflare 的
[Quick Tunnels 不支持 Server-Sent Events](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)，
而控制台用它来传输实时活动。

在 Olivares AI Server 上，请用 Docker Compose 运行连接器。服务器镜像包含 Docker 及其 Compose 插件；
Olivares AI 不会安装、启动或监视该容器。下面的 Compose 文件就是 Olivares AI 源代码中的
`docs/compose/cloudflared/compose.yaml`。

1. 在受保护的主机会话中，创建归 root 所有、模式为 `0700` 的目录 `/var/lib/olivares-apps/cloudflared`，
   并把下面的 Compose 文件保存到其中，命名为 `compose.yaml`。
2. 通过该会话或密钥管理器，把隧道令牌放到 `/var/lib/olivares-apps/cloudflared/tunnel-token`：
   一个非空的普通文件，归 root 所有，模式为 `0600`。不要让令牌出现在命令、环境变量、截图和日志中。
3. 在同一个受保护的主机会话中放置 `/var/lib/olivares-apps/cloudflared/origin-ca.pem`。引擎默认的自签名
   证书使用引擎公开的 `tls.crt`；由 CA 签发的证书则使用签发 CA 的证书包。它同样必须是非空的普通文件，
   归 root 所有，模式为 `0600`，且不能是符号链接。切勿复制或暴露 `tls.key`。
   容器会把这个公开的信任证书包以只读方式挂载到 `/run/certs/origin-ca.pem`。在隧道路由的
   **Additional application settings → TLS** 中，把 **CA Pool** 设置为该挂载路径，把 **Origin Server
   Name** 设置为引擎证书中的某个 DNS 名称或 IP 地址。请保持 **Disable TLS certificate verification**
   关闭（`noTLSVerify=false`）。参见 Cloudflare 的
   [源站 TLS 参数](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/)。
4. 启用管理操作增强认证，然后用 `cd /var/lib/olivares-apps/cloudflared && sudo docker compose up -d`
   启动连接器。容器从只读文件 `/run/secrets/tunnel-token` 读取令牌；不会在参数中传递令牌。
5. 把隧道的 HTTPS 主机名保存到**控制台访问 → 公共 URL**。当保存的响应要求时，请重启引擎。
6. 在手机上通过移动数据打开该主机名，登录，并在安装 PWA 之前确认实时会话活动正常。

```yaml
name: olivares-cloudflared
services:
  app:
    image: docker.io/cloudflare/cloudflared@sha256:404528c1cd63c3eb882c257ae524919e4376115e6fe57befca8d603656a91a4c
    container_name: olivares-cloudflared
    restart: unless-stopped
    user: "0:0"
    network_mode: host
    command: ["tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:20241", "run", "--token-file", "/run/secrets/tunnel-token"]
    volumes:
      - type: bind
        source: ./tunnel-token
        target: /run/secrets/tunnel-token
        read_only: true
        bind:
          selinux: z
      - type: bind
        source: ./origin-ca.pem
        target: /run/certs/origin-ca.pem
        read_only: true
        bind:
          selinux: z
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

Cloudflare Tunnel [建立出站连接](https://developers.cloudflare.com/tunnel/concepts/)。
连接器使用主机网络，不发布任何端口。主机防火墙是 firewalld；请在启动前后检查它的区域：

```sh
sudo firewall-cmd --list-all
```

隧道不需要入站规则。`sudo docker compose down` 会停止并删除容器，但保留令牌和公开的信任证书包；
停用隧道时请自行删除它们。无论是容器状态还是已保存的 URL，都不能证明外部路由正在工作。

要移除受管公共 URL，请清空其字段、保存并重启。启动时显式指定的公共 URL 会一直有效，直到你更改该启动
选项。移除已存储的地址并不会停止独立配置的 tailnet、隧道或反向代理；也请通过它们各自的生命周期停用
该路由。

一旦保存过公共 URL，即使之后清空或替换了该地址，管理操作增强认证仍是必需的。正在运行的节点在重启前
可能仍使用之前的地址，而且仅仅清空某个字段，并不能证明外部路由已经停止。
