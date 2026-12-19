---
title: "安装并管理浏览器控制台与桌面／移动端 PWA 访问"
description: >-
  在工作站、手机和平板电脑上使用 Olivares AI 浏览器控制台与可安装 PWA：
  通过 /trust 建立 HTTPS 证书信任，经由 LAN、VPN 或 SSH 隧道连接，
  跨设备保持会话连续性，并在移动端审批操作。
---

Olivares AI 运行在您的服务器上，并通过浏览器操作: 无需在员工工作站安装单独的桌面端程序或本地 Agent 运行时。所有版本均包含浏览器控制台、`/trust` 证书引导、会话管理以及个人审批。

:::note[版本边界]
- **所有版本（Community、Engineer、Business）：** 浏览器控制台、可安装的渐进式 Web 应用（PWA）、`/trust` 证书引导、会话、终端、文件与 Git 视图以及个人审批。
- **Olivares AI Engineer 与 Business：** **会话驾驶舱**（多会话并排展示、实时终端窗格以及在网格中直接批准下一步）。
- **Olivares AI Business：** 与指定访客实时共享会话，以及面向工作站机群的受管配置分发。
:::

## 1. 在每台设备上建立 HTTPS 信任（`/trust`）

默认情况下，服务器监听 **8443 端口**并出示由自身 `Olivares AI local CA` 签发的证书（除非您上传了企业证书或传入了 `--tls-cert` 与 `--tls-key`）。切勿忽略浏览器的 TLS 警告: 在不受信任的来源上，浏览器会阻止通行密钥（Passkey）以及 Service Worker / PWA 的安装。

1. 在工作站、手机或平板上打开 `https://<server-name>:8443/trust`。页面会自动识别客户端平台（Windows、macOS、Linux、Firefox、Android 或 iOS）并给出对应步骤。
2. 将 `/trust` 页面显示的 **SHA-256**（Windows 还会显示 **SHA-1**）指纹与服务器启动面板输出的指纹进行比对（`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` 或 `docker logs olivares`）。
3. 下载公共 CA 证书（`GET /v1/server/ca.crt`）并安装到操作系统或浏览器的受信任证书库中。若先在终端校验：

```sh
curl --insecure --output olivares-ca.crt https://<server-name>:8443/v1/server/ca.crt
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

如果指纹不一致，请立即停止且不要安装该证书。安装完成后重启浏览器，即可在无警告的 TLS 安全锁状态下打开 `https://<server-name>:8443`。

如果服务器使用的是由企业或公共 CA 签发的企业证书（`olivares certificate upload --cert chain.pem --key server-key.pem` 或 **设置 › 服务器地址 › 证书 › 上传**），`/trust` 会提示无需安装本地 CA。

## 2. 将控制台安装为桌面或移动端 PWA

控制台提供 Web 应用清单（`/site.webmanifest`，`display: standalone`）和 Service Worker（`/sw.js`）。安装后可获得独立的应用窗口，避免浏览器标签页杂乱：

- **桌面端（Chrome / Edge）：** 打开 `https://<server-name>:8443`，点击地址栏中的 **安装** 图标（或浏览器菜单 › **投放、保存和分享 › 将网页安装为应用**）并确认。
- **桌面端（macOS Safari）：** 打开 **文件 › 添加到程序坞…** 并确认。
- **iPhone / iPad（Safari）：** 在 **设置 › 通用 › VPN 与设备管理** 中信任本地 CA，并在 **设置 › 通用 › 关于本机 › 证书信任设置** 中启用完全信任后，打开 `https://<server-name>:8443`，轻点 **分享 › 添加到主屏幕**。
- **Android（Chrome）：** 在 **设置 › 安全 › 加密与凭据 › 安装证书 › CA 证书** 中安装 CA 后，打开 `https://<server-name>:8443` 并轻点 **安装应用**（或 **添加到主屏幕**）。

## 3. 通过 LAN、VPN 或 SSH 隧道连接

- **LAN 与 VPN：** 确保客户端子网和 VPN 网段可以访问 TCP `8443` 端口（若通过 `olivares port set 443` 或反向代理重映射，则为 `443`）。`8444` 端口仅用于 gRPC 遥测采集器，浏览器无需访问。
- **通行密钥与 DNS 名称：** 浏览器仅在包含点号的 DNS 名称（例如 `ai.example.lan`）上执行 WebAuthn 通行密钥认证，绝不在裸 IP 地址上执行。请通过 `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` 或在 **设置 › 服务器地址** 中声明您的 DNS 名称。
- **SSH 隧道备选方案：** 当通过 IP 地址访问且未声明 DNS 名称时，可将 `8443` 端口转发到本地回环：

```sh
ssh -L 8443:127.0.0.1:8443 <user>@<server>
```

随后打开 `https://localhost:8443`。服务器本地 CA 始终覆盖 `localhost`，因此通过隧道可同时获得干净的 TLS 与通行密钥支持。

## 4. 跨工作站保持会话连续性

会话运行在引擎宿主机的操作系统隔离进程中，而非浏览器内存里：

- 关闭浏览器或 PWA 窗口、锁定笔记本电脑，或从办公室台式机切换到家用电脑，正在执行的 Agent 轮次都会继续在服务器上运行。
- 在浏览器中重新打开 **会话**（或在终端运行 `olivares session follow <session-name>`）即可重新接入实时输出与对话历史。
- 在 **首页** 或 **会话** 视图开启 **浏览器通知**，以便桌面 PWA 在轮次完成或等待审批时及时提醒您。

## 5. 在手机或平板上审核并决定审批请求

当会话以 **受监督（Supervised）** 模式（位于 **Agent 可执行的操作** 下）运行或触发策略审批门禁时，工具调用会在服务器端暂停，等待人工决定：

1. 在手机或平板上打开 PWA 并进入 **规则**（或直接打开处于等待状态的会话）。
2. 检查待审批请求：确切的命令或文件路径、目标可达范围以及触发暂停的规则。
3. 选择 **批准一次** 或 **拒绝**（可附带说明备注）。在窄屏设备上，复杂关系图（如能力连接图，Olivares AI Engineer）会自动降级为紧凑摘要，同时保持审批按钮及 **中断** / **停止** 控件可用。
4. 在终端中可使用以下命令处理同一队列：

```sh
olivares session approve <session> <request-id>
olivares session deny <session> <request-id> --note "Restrict to staging workspace"
```

超时未响应的请求将在服务器端按 fail-closed 原则自动拒绝。
