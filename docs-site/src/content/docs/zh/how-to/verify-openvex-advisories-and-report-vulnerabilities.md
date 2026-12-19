---
title: "验证 OpenVEX 公告、SBOM 并报告漏洞"
description: >-
  在 CI 中验证 Olivares AI 发布签名、SPDX 与 CycloneDX SBOM 以及 OpenVEX
  可达性声明，并依据 SECURITY.md 负责任地披露安全漏洞的端到端指南。
---

所有版本共用同一套密码学验证与协调漏洞披露流程：**Olivares AI Community**（免费的 AGPL-3.0 基础版）在公开发布中提供签名校验和、SLSA Build L3 构建溯源、SPDX SBOM 与 OpenVEX 声明；**Olivares AI Engineer** 提供代理制品库与物料清单，而 **Olivares AI Business** 则在同一经过验证的构建流水线之上，进一步提供产品内合规证据 API（包括 CycloneDX 1.6 与 SPDX 3.0.1 AI 配置文件的模型 AIBOM）。

## 1. 发布保障制品

每个标准 Olivares AI 发布版本都会提供以下可验证制品：

| 制品 | 用途 | 验证方式 |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | 归档、软件包与安装程序的 SHA-256 清单 | `cosign verify-blob`（无密钥 Sigstore）+ `sha256sum --check` |
| `multiple.intoto.jsonl` | SLSA Build L3 构建溯源 | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | 发布软件物料清单（SPDX JSON） | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | 基于可达性分析的 OpenVEX 漏洞声明 | `cosign verify-attestation --type openvex` |
| 容器镜像 (`@sha256:…`) | GHCR 与 Docker Hub 上已签名的 OCI 镜像 | 按摘要固定的 `cosign verify` |

请始终使用不可变摘要（`@sha256:…`）固定容器镜像与验证命令，切勿仅依赖可变标签。

## 2. 在 CI 中验证发布签名与校验和

在 CI 流水线中使用任何下载的二进制文件或软件包之前，请先对照项目的 GitHub Actions OIDC 身份验证 `checksums.txt` 的签名：

```bash
set -euo pipefail

cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt

sha256sum --check --ignore-missing checksums.txt
```

对于容器部署，请解析摘要并验证镜像签名与 SLSA 溯源：

```bash
IMAGE="docker.io/olivaresai/olivares"
TAG="<release-tag>"
DIGEST="$(crane digest "${IMAGE}:${TAG}")"
REF="${IMAGE}@${DIGEST}"

cosign verify "${REF}" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

slsa-verifier verify-image "${REF}" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "${TAG}"
```

## 3. 验证与使用 SPDX 和 CycloneDX SBOM

Olivares AI 会随每个发布附带 `olivares.spdx.sbom.json`，并将其证明绑定至容器镜像摘要。在 CI 中验证证明并提取负载：

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

若您的漏洞扫描器或采购流程除 SPDX 外还需要 **CycloneDX 1.6**（`cyclonedx-json@1.6`），可使用 `syft` 直接从已验证的镜像摘要生成 CycloneDX SBOM：

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. 使用 OpenVEX 漏洞声明

Olivares AI 使用 Go 的调用图可达性分析（`govulncheck -format openvex`）生成 `olivares.vex.openvex.json`。当依赖项中的某个 CVE 存在于 `go.mod` 或镜像中、但在已编译调用图中不可达时，OpenVEX 文档会以 `vulnerable_code_not_in_execute_path` 为依据记录 `status: "not_affected"`。

### 验证 OpenVEX 证明

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### 使用 OpenVEX 过滤扫描结果

在 CI 中将已验证的 OpenVEX 文档传递给扫描器，以可审计的依据抑制不可达的传递性 CVE：

```bash
# Trivy 示例：扫描已验证的 SPDX SBOM 并应用 OpenVEX 文档
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# 检查所有 status != not_affected 的声明
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. 依据 SECURITY.md 报告漏洞

如果您在 Olivares AI 中发现安全漏洞，请遵循 `SECURITY.md` 中发布并通过 [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)（RFC 9116）以机器可读方式公布的协调披露流程：

- **私密渠道**：请将报告发送至 **`security@olivares.ai`**。对于疑似漏洞，请**勿**公开提交 GitHub Issue、Pull Request 或 Discussion。
- **加密通信**：如需加密报告，请在发送敏感细节前向 `security@olivares.ai` 索取 PGP 公钥。
- **报告内容**：
  - 问题的清晰描述及其安全影响。
  - 受影响的组件及准确版本或提交（`olivares version`）。
  - 最小复现步骤、概念验证（PoC）与相关配置。
  - 任何修复建议。
- **受支持版本**：安全修复会合入 `main` 分支，并随下一个已签名的 `1.x` 版本发布。更早的版本不再提供补丁，请升级至最新版本。
- **协调披露目标**（单维护者项目的目标，并非合同 SLA）：
  - **确认收到**：3 个工作日内。
  - **初步评估 / 分级**：10 个工作日内。
  - **披露窗口**：自确认收到起最多 90 天（若提前发布修复则相应缩短，复杂情况可双方协商延长）。
- **安全港（Safe Harbor）**：`SECURITY.md` 为善意安全研究人员提供安全港承诺，前提是遵守测试范围、仅测试自有或获授权的系统，并在公开披露前留出合理的修复窗口。

## 相关指南

- [验证下载的文件](/zh/how-to/verify-a-release/)
- [安全加固](/zh/how-to/security-hardening/)
- [信任与采购](/zh/explanation/security/trust-and-procurement/)
