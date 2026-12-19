---
title: "安全收集脱敏支持包"
description: >-
  通过 CLI 或控制台生成脱敏支持包，校验清单的 SHA-256 摘要与脱敏摘要，并
  在分享诊断信息前确认密钥清理保证。
---

生成和下载脱敏支持包（`olivares support bundle` 与
`POST /v1/console/support-bundle`）在**所有版本**中均可使用: **Olivares AI Community**、
**Olivares AI Engineer** 与 **Olivares AI Business**。**Olivares AI Engineer**
增加商业许可证、签名发布通道以及本地追踪、指标与健康视图；
**Olivares AI Business** 增加工作时间电子邮件支持、外部审计导出与组织级合规能力。

支持包是以 `0600` 权限创建的封闭白名单 `tar.gz` 归档文件。它绝不会遍历任意目录，
绝不会复制密钥文件或数据库二进制块，也绝不会解析密钥引用（`file:`、`env:` 或
`store:`）。

## 支持包收集的内容

归档中的每个部分均来自固定的诊断白名单：

| 归档路径 | 来源 | 脱敏策略 |
|---|---|---|
| `manifest.json` | 写入时生成 | 记录 `tool_version`、`olivares_version`、`created_at`、各部分 `sha256`、`redaction_summary` 与 `notice`。 |
| `config/effective.txt` | 环境文件（`--config`）或生效的实时配置 | 保留公开的非密钥键；未知键与内联凭据替换为 `[REDACTED]`；精确的 `file:`、`env:` 与 `store:` 引用保持原样。 |
| `status/status.json` | `GET /status` | 清理自由文本与凭据模式。 |
| `logs/engine.log` | `--logs` 文件和/或 `journalctl`（`--journal`），或控制台日志环形缓冲区 | 逐行脱敏；上限 32 MiB（超出部分从最旧字节截断并附带头部提示）。 |
| `manifests/schema.json` | 编译期模式收集器（CLI） | 非密钥模式清单（API 层记录跳过说明）。 |
| `manifests/dr-001.json` | `--dr-bundle` 输入（CLI） | 仅包含非密钥 DR 捆绑包清单，写入前进行脱敏。 |
| `verify/doctor.json` | `olivares doctor`（CLI） | 脱敏后的诊断报告。 |
| `verify/report-001.json` | `--verify-report` 输入（CLI） | 运维人员提供的 `audit verify` 或恢复校验 JSON，写入前进行脱敏。 |
| `secrets/inventory.txt` | 密钥存储元数据（仅 `List`） | 列出 `NAME`、`DESCRIPTION` 与 `UPDATED`；绝不包含密钥值或基于值派生的指纹。 |

## 内置密钥清理保证

支持包生成器在写入归档前强制执行四条失效闭合规则：

1. **拒绝密钥材料**：名称为 `secret-store.key`、`*-signing.key`、`*.key` 或
   `*.pem` 的输入以及数据目录内的文件在读取前即被拒绝。
2. **绝不解析密钥引用**：`file:`、`env:` 与 `store:` 定位符在
   `config/effective.txt` 中保持字面字符串。
3. **最终内容守卫**：封装归档前，每个部分都会经过敏感内容检查。若检测到未脱敏
   的密钥或个人身份信息模式，命令将中止并删除临时归档。
4. **状态收集失效闭合**：如果实时 `GET /status` 请求失败（例如首次启动时使用
   未受信任的自签名证书），CLI 会中止执行，而不会静默输出不完整的捆绑包。

## 从 CLI 收集支持包

在服务器主机上运行 `olivares support bundle`。传入 `--ca-cert` 或
`--pin-sha256` 以验证本地 TLS 证书；仅当你已信任该主机上的自签名证书时才使用
`--insecure`；或使用 `--offline` 跳过实时 `GET /status` 调用：

```bash
sudo olivares support bundle \
  --server https://127.0.0.1:8443 \
  --pin-sha256 <pin_sha256> \
  --journal \
  --since "24 hours ago" \
  --out /tmp/olivares-support.tar.gz
```

在离线状态下附加 DR 捆绑包清单和现有审计校验报告：

```bash
olivares audit verify -o json > /tmp/audit-verify.json
sudo olivares support bundle \
  --offline \
  --logs /var/log/olivares/engine.log \
  --dr-bundle /var/backups/olivares/olivares-dr-latest.drbundle \
  --verify-report /tmp/audit-verify.json \
  --out /tmp/olivares-support-offline.tar.gz
```

使用 `--include` 或 `--exclude` 搭配 `config`、`status`、`logs`、`manifests`、
`verify` 和 `secrets` 缩小收集范围。当 `--dsn` 为 `file:`、`env:` 或 `store:`
引用时，请传入字面 DSN 或 `--exclude secrets`，因为支持包绝不会解析密钥引用。

CLI 以 `0600` 权限原子写入归档，并打印输出路径和清单摘要：

```text
support bundle written to /tmp/olivares-support.tar.gz
manifest.json sha256:<64-hex-digest>
```

## 从控制台 API 下载支持包

系统管理员可通过 `POST /v1/console/support-bundle` 从运行中的引擎生成并下载
支持包。该端点要求 AAL3 增强认证会话，会记录审计事件，设置
`Cache-Control: no-store`，并在响应头 `X-Olivares-Manifest-SHA256` 中返回清单
摘要：

```bash
curl -sS -D /tmp/bundle-headers.txt \
  -X POST "https://<host>:8443/v1/console/support-bundle" \
  -H "Authorization: Bearer <aal3-step-up-token>" \
  -o /tmp/olivares-support-console.tar.gz
```

## 校验清单摘要并在分享前检查

将支持包附加到工单或事件报告前，请核对归档内的 `manifest.json` 是否与生成时
打印的摘要一致，并查看脱敏摘要：

```bash
mkdir -p /tmp/inspect-bundle
tar -xzf /tmp/olivares-support.tar.gz -C /tmp/inspect-bundle
sha256sum /tmp/inspect-bundle/manifest.json
cat /tmp/inspect-bundle/manifest.json
```

发送归档前请确认以下检查项：

1. `manifest.json` 的 `sha256sum` 输出与 CLI 打印的 `manifest.json sha256:...`
   行或 `X-Olivares-Manifest-SHA256` 响应头一致。
2. `manifest.json` 包含 `notice`：
   `secret references (file:/env:/store:) are recorded verbatim and were NOT resolved; signing/sealer keys are excluded`。
3. `redaction_summary.total_redactions` 与 `sections_scrubbed` 符合预期清理
   情况，且抽查 `config/effective.txt`、`logs/engine.log` 和
   `secrets/inventory.txt` 后未发现需要保留的敏感主机名、凭据或内部备注。
4. 检查完成后删除临时解压目录（`rm -rf /tmp/inspect-bundle`）。

如需在提交工单前按症状排查，请参阅
[故障排查](/zh/how-to/troubleshooting/) 与
[备份与恢复](/zh/how-to/backup-and-restore/)。
