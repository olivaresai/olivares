---
title: 供应链完整性与可验证构建
description: >-
  Olivares AI 如何构建、签名并证明其发布版本——涵盖无密钥 Cosign 签名、SLSA
  Build L3 溯源、SPDX SBOM、OpenVEX 以及各版本的验证流程。
---

Olivares AI 运行在您自主控制的基础设施上，并直接访问您的代码仓库、终端和 AI 工具。信任二进制文件或容器镜像不应依赖厂商承诺：每次发布都会随附密码学证明，说明构建产物的内容、对应的源码提交以及执行构建的自动化工作流。

## 可验证的构建链

每个带标签的正式发布版本（`MAJOR.MINOR.PATCH`）均基于固定的工具链构建，并在发布前完成门禁校验：

1. **固定的源码与 Actions：** 发布工作流中的第三方 GitHub Actions 均按完整的 40 位提交 SHA 固定；可复用的 `slsa-github-generator` 工作流则按语义化版本标签固定，以便 `slsa-verifier` 校验其构建器身份。
2. **固定的 Go 工具链与静态构建：** `core/go.mod` 固定了 Go 工具链版本（`go 1.26.6`），配合 `CGO_ENABLED=0`、纯 Go 实现的 SQLite（`modernc.org/sqlite`）、`-trimpath`、`-buildid=` 以及锁定到提交时间戳的 `mod_timestamp`，为 Linux 和 macOS（`amd64` 与 `arm64`）生成确定性的静态二进制文件。使用 `-tags release` 及已公开的两个验证锚点公钥（`OLIVARES_LICENSE_PUBKEY` 和 `OLIVARES_OTA_PUBKEY`）从源码重新构建，可复现已发布的 SHA-256 摘要。
3. **发布前安全门禁：** 在对任何产物签名或推广之前，CI 会对每个 Go 模块运行 `govulncheck`（存在可达且未豁免漏洞时阻断发布）、`gitleaks` 密钥扫描，以及针对生成 SBOM 的 `scripts/sbom-check-cisa.sh` 检查。

## 产物签名、SBOM 与 OpenVEX

| 产物 | 格式 / 标准 | 验证方式 |
|---|---|---|
| `checksums.txt`（+ `.sig`, `.pem`） | 使用无密钥 Cosign（Fulcio + Rekor）签名的 SHA-256 清单 | 针对发布工作流的 GitHub OIDC 身份执行 `cosign verify-blob`，再运行 `sha256sum --check` |
| 二进制、`.tar.gz`、`.deb`、`.rpm`、`.apk`、`.pkg.tar.zst`、Windows `.exe` | 原生安装包与压缩包 | 由 `checksums.txt` 覆盖，并可使用 `slsa-verifier verify-artifact` 对照 `multiple.intoto.jsonl` 验证 |
| 容器镜像（`docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares`） | 按 `@sha256:...` 摘要固定的多架构 OCI 镜像（`amd64`, `arm64`） | `cosign verify` 与 `slsa-verifier verify-image` |
| `olivares.spdx.sbom.json` | SPDX-JSON 格式的单一发布 SBOM（由 `syft` 基于已发布容器镜像生成） | 按摘要对镜像执行 `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | 基于可达性的 OpenVEX 文档（`govulncheck -format openvex`） | 按摘要对镜像执行 `cosign verify-attestation --type openvex` |
| Olivares AI Server 镜像（ISO、QCOW2、OVA） | 托管于 `downloads.olivares.ai/server/` | 对照 `SHA256SUMS-server` 执行 `sha256sum --check`（Server 镜像未发布 Cosign 签名） |

每次发布仅提供**一份**通过摘要证明关联到容器镜像的 SPDX-JSON SBOM（`olivares.spdx.sbom.json`），不为每个压缩包单独附带 SBOM；所有压缩包、原生安装包及 Windows 安装程序均由已签名的 `checksums.txt` 覆盖。

:::note[切勿将安装脚本直接通过管道交给 Shell]
请勿对任何发布 URL 执行 `curl | bash`。请先下载产物，按照[验证下载内容](/zh/how-to/verify-a-release/)校验 Cosign 签名与 SHA-256 校验和，然后再执行安装。
:::

## 各版本的验证范围

供应链验证属于基础信任底座，从不设置付费许可门槛：

- **Olivares AI Community：** 免费、AGPL-3.0-only 授权且不限制人数。包含所有已签名的二进制文件、Linux 原生安装包、Windows `.exe`、多架构容器镜像、Olivares AI Server 安装镜像，以及无需许可证即可校验离线更新包的 `olivares upgrade --bundle ./release-bundle --check`。
- **Olivares AI Engineer：** 在同一套已签名发布底座之上，增加智能体产物注册表与物料清单（BOM）能力。
- **Olivares AI Business：** 通过 Business 渠道提供 Helm Chart、Kubernetes Operator、Terraform 模块、模型治理记录（含产品内置的 CycloneDX 1.6 与 SPDX 3.0.1 AI 配置文件模型 AIBOM），以及 FIPS 140-3（`GOFIPS140=v1.0.0`, `GODEBUG=fips140=on`）和 STIG 容器镜像变体。
- **Olivares AI Enterprise：** 覆盖完整的离线气隙安装（不带 `--check` 的 `olivares upgrade --bundle`）、使用独立 `cosign.pub` 公钥验证的运维方签名气隙包，以及定制 LTS 或镜像仓库方案。

具体验证命令请参阅[验证下载内容](/zh/how-to/verify-a-release/)，版本边界请参阅[开放内核与授权许可](/zh/explanation/open-core-and-licensing/)。
