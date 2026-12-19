---
title: "使用 NetBox 和 Nautobot（IPAM/DCIM）追踪自托管 Olivares AI 飞地资产"
description: >-
  在 NetBox 或 Nautobot 中对 Olivares AI 服务器、GPU 推理节点、隔离 VLAN 与 VRF、
  TLS 证书到期自定义字段以及出站允许前缀进行建模，自动生成防火墙与 DNS 配置，
  启用零密钥只读代理查询，并持续校正配置漂移。
---

当你在专用控制平面主机、GPU 推理节点以及分段隔离的网络飞地中运行 Olivares AI 时，电子表格和手工维护的清单文件很快就会与实际环境脱节。将 Olivares AI 拓扑记录在 **NetBox** 或 **Nautobot** 中，可让 IPAM/DCIM 数据库成为地址分配、VLAN/VRF 隔离、证书生命周期和出站允许列表的权威 **单一事实来源（Source of Truth, SoT）**。

本指南介绍如何在 NetBox 或 Nautobot 中对 Olivares AI 部署进行建模，基于该模型自动生成防火墙和 DNS 配置，在不向代理沙箱注入 API 令牌的前提下提供只读资产查询，并持续检测与校正漂移。

## 1. 对 Olivares AI 服务器、GPU 节点、VLAN 与 VRF 进行建模

首先明确描述每个 Olivares AI 飞地的物理与逻辑边界，使每台主机、监听端口和网段都有清晰的归属。

### 推荐的 DCIM 与 IPAM 分类体系

| 对象类型 | 命名规范 | 在 Olivares AI 飞地中的作用 |
| --- | --- | --- |
| **VRF** | `vrf-ai-enclave-prod` | 将 Olivares AI 控制平面和推理路由表与普通企业网络隔离。 |
| **VLAN** | `vlan-410-ai-control`, `vlan-420-ai-gpu` | 将 Olivares AI Go 服务器（TCP `8443` HTTPS/SSE/WebSocket 与 `8444` gRPC）与东西向 GPU 推理流量分开。 |
| **Prefix** | `10.240.10.0/24`, `10.240.20.0/24` | 为控制平面主机和 GPU 工作节点分配确定性子网，并为虚拟 IP 预留 `/32` 地址。 |
| **Device Role** | `olivares-control-plane`, `olivares-gpu-node` | 区分运行 `olivares` systemd 服务或 Kubernetes 节点的主机与承担模型推理的 GPU 硬件。 |
| **Service** | `olivares-https (8443/tcp)`, `olivares-grpc (8444/tcp)` | 记录每台设备或虚拟机的监听端口，用于自动生成主机防火墙规则。 |

在 Linux 主机上部署时，请将每台设备或虚拟机的主 IP 与 `OLIVARES_PUBLIC_URL` 中配置的 DNS 名称保持一致（例如 `https://ai.example.lan:8443`，或位于反向代理后的 `https://ai.example.lan`）。

## 2. 追踪 TLS 证书到期时间与出站允许前缀

NetBox 和 Nautobot 均支持 **Custom Fields**、**Tags** 与 **Config Contexts**，让安全与网络团队可以直接在主机记录旁追踪证书状态和出站白名单。

### 用于 Olivares AI TLS 追踪的自定义字段

为 `dcim.device` 和 `virtualization.virtualmachine`（限定为 `olivares-control-plane` 角色）创建以下自定义字段：

- `olivares_public_url` (`text`)：面向用户、通行密钥（passkeys）和 OIDC/SAML 回调的规范 HTTPS 地址。
- `tls_ca_mode` (`select`：`local-ca`、`enterprise-pki`、`acme-dns`)：标明主机当前提供的是 `Olivares AI local CA`、上传的 PEM 证书链还是 ACME 自动续期证书。
- `tls_cert_expiry` (`date`)：证书 `notAfter` 到期日期，由 `olivares certificate show` 或自动 TLS 探测填充。
- `tls_cert_sha256` (`text`)：当前叶证书或 CA 证书的 SHA-256 指纹，用于带外校验。

### 出站允许列表的前缀角色与标签

不要在各主机防火墙中分散维护 IP 列表，而是将已批准的出站目标建模为带有 `olivares-egress-allow` 标签的 IPAM 前缀：

- **身份提供商（OIDC/SAML）：** 指向企业 IdP 端点的专用前缀或 FQDN 配置上下文。
- **模型提供商与内部推理：** 已批准的上游 LLM API 或内部 GPU 推理 VLAN（`10.240.20.0/24`）的前缀。
- **SIEM 与遥测采集器：** 审计日志转发目标和 Prometheus 抓取目标的前缀。
- **软件包与更新镜像：** 签名软件包仓库或内部离线镜像的前缀。

## 3. 由事实来源自动驱动防火墙与 DNS 配置

在 NetBox 或 Nautobot 中完成设备、服务和出站前缀建模后，通过其 GraphQL 或 REST API 生成确定性的基础设施配置，避免手工修改防火墙规则。

### 通过 GraphQL 查询飞地端点

NetBox 和 Nautobot 均提供 GraphQL 端点（`/graphql/`），可在单次请求中返回控制平面主机、主 IP 与出站允许前缀：

```graphql
query OlivaresEnclaveIntent {
  device_list(role: "olivares-control-plane", status: "active") {
    name
    primary_ip4 { address }
    custom_field_data
  }
  prefix_list(tag: "olivares-egress-allow", status: "active") {
    prefix
    description
  }
}
```

将返回的 JSON 接入配置管理流水线（Ansible、Terraform 或 CI 渲染模板），实现：

1. **发布内部 DNS 记录：** 按 `olivares_public_url` 生成 `A` 与 `PTR` 记录，确保浏览器客户端和通行密钥解析到证书所绑定的准确主机名。
2. **生成主机与边界防火墙规则：** 仅允许已授权用户子网访问入站 TCP `8443`（或经代理的 `443`），仅允许已注册采集器子网访问 TCP `8444`，并将 `vlan-410-ai-control` 的出站流量严格限制在带有 `olivares-egress-allow` 标签的前缀内。
3. **更新反向代理或 Kubernetes Gateway 后端：** 每当替换控制平面节点时，自动同步上游 IP 列表。

## 4. 使用零密钥令牌启用代理只读资产查询

AI 编程和运维代理常常需要回答基础设施问题（例如「`olivares-prod-01` 位于哪个 VLAN？」或「哪些出站前缀已获批准？」），但绝不能向沙箱授予可修改网络状态或存在泄露风险的凭据。

请采用 **零密钥沙箱（zero-secret sandbox）** 模式：

1. **在 NetBox 或 Nautobot 中创建严格只读令牌：** 将令牌绑定到仅对 `dcim`、`ipam` 和 `virtualization` 拥有 `view` 权限的组，排除密钥、用户管理和所有写入操作。
2. **将令牌保存在代理沙箱之外：** 仅在代理执行环境外部的受控服务端连接器或只读 HTTP/MCP 网关中保存 NetBox/Nautobot 令牌，切勿通过环境变量传入代理容器或 Shell。
3. **应用 Olivares AI 的 restrict-only 策略与 RBAC：** 通过 RBAC 限制可调用资产查询工具的角色，仅允许只读 HTTP 方法（`GET` 或只读 GraphQL 查询），并将每次查询及操作者身份记录到 Olivares AI 结构化审计日志中。

## 5. 校正生产飞地与事实来源之间的漂移

如果实际基础设施偏离记录，单一事实来源就会失效。通过 systemd 定时器、Kubernetes CronJob 或 Nautobot Job 定期运行漂移校正任务，将 Olivares AI 实时状态与 NetBox/Nautobot 进行比对：

```sh
# 示例：从 Olivares AI 主机读取当前证书到期时间
olivares certificate show
openssl s_client -connect ai.example.lan:8443 -servername ai.example.lan </dev/null 2>/dev/null \
  | openssl x509 -noout -enddate -fingerprint -sha256
```

重点校正四类漂移：

- **证书到期漂移：** 将实时 `notAfter` 日期与 NetBox/Nautobot 中的 `tls_cert_expiry` 对比，若证书将在 30 天内到期或指纹发生意外变更则立即告警。
- **主机健康与地址漂移：** 将在线主机及 `olivares readyz` / `olivares doctor` 输出与 `olivares-control-plane` 角色下状态为 `active` 的设备核对。
- **未纳管监听端口：** 标记 `vlan-410-ai-control` 中任何暴露 `8443/tcp` 与 `8444/tcp` 之外端口的主机。
- **出站前缀漂移：** 将当前生效的防火墙规则集（`nft list ruleset` 或边界 ACL 导出）与 `olivares-egress-allow` 前缀做差异比对，拒绝未登记规则。

## 6. NetBox 与 Nautobot 在 Olivares AI 飞地中的对比

| 能力维度 | NetBox | Nautobot |
| --- | --- | --- |
| **核心 IPAM/DCIM 模型** | 开箱即用的站点、机柜、设备、VRF、VLAN、前缀和服务模型，成熟稳定。 | 源自 NetBox，提供灵活的层级位置模型以及原生的状态与关系建模。 |
| **GraphQL 与 API 查询** | 提供只读 GraphQL API 与完备 REST API，适合 CI/CD 和只读查询。 | 支持保存的 GraphQL 查询及面向网络自动化流水线的 REST API。 |
| **自动化与漂移任务** | 通过 Event Rules、Webhooks 与 Custom Scripts 实现校验和外部触发。 | 内置 Jobs 框架并支持 Git 仓库同步，便于定时执行漂移校正。 |
| **数据校验与治理** | 支持 Custom Validation Rules、Custom Fields 以及完整对象变更日志。 | 提供 Data Validation Engine 应用、Custom Fields 和丰富的关系约束。 |
| **最适合的 Olivares AI 场景** | 已将 NetBox 作为数据中心 DCIM 标准并采用轻量 Webhook 流水线的团队。 | 需要内置定时 Jobs、Git 管理配置上下文及原生 SoT 聚合的团队。 |

## 验证清单

- [ ] 每台 Olivares AI 控制平面主机和 GPU 推理节点均已登记明确的 VRF、VLAN、主 IP 和 `Device Role`。
- [ ] 自定义字段（`olivares_public_url`、`tls_ca_mode`、`tls_cert_expiry`、`tls_cert_sha256`）均已填写并与 `olivares certificate show` 一致。
- [ ] 所有已批准的出站目标（IdP、模型提供商、SIEM、镜像源）均已打上 `olivares-egress-allow` 标签并驱动防火墙规则生成。
- [ ] `OLIVARES_PUBLIC_URL` 对应的内部 DNS 记录由 IPAM 自动生成，且可在客户端子网正常解析。
- [ ] 代理资产查询使用保存在沙箱外部的 `view` 只读令牌，受 Olivares AI RBAC 约束并记录于审计日志。
- [ ] 定时漂移校正任务已将证书到期时间、活动端口和出站防火墙集合与事实来源持续比对。

## 相关文档

- [在您的网络上安装 Olivares AI](/zh/how-to/install-on-your-network/)
- [更改端口和证书](/zh/how-to/change-port-and-certificate/)
- [安全加固](/zh/how-to/security-hardening/)
- [自托管指南](/zh/how-to/self-hosting/)
