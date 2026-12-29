---
title: 为私有镜像仓库镜像 Olivares AI 容器镜像并验证摘要
description: >-
  解析 Olivares AI 容器镜像的不可变 SHA-256 摘要，校验无密钥 Cosign 签名、
  SPDX SBOM、OpenVEX 与 SLSA 溯源证明，将镜像与证明一并镜像到私有仓库，
  并按摘要固定部署。
---

要在不破坏供应链验证的前提下将 Olivares AI 容器镜像镜像到私有仓库，请先在 Docker Hub 或 GHCR 上将发布标签解析为不可变的 `@sha256:<digest>`，针对该摘要校验无密钥 Sigstore 签名、`spdxjson` SBOM、`openvex` 与 SLSA 溯源证明，然后使用 `cosign copy` 将镜像与签名、证明一并复制到私有仓库，确认镜像后的摘要完全一致，并严格按 `@sha256:<digest>` 部署。

> 从 Docker Hub 或 GHCR 进行的标准联网镜像适用于每一个 Olivares AI 发布版本。加固版 FIPS 140-3 与 STIG 容器归档（通过 `licenses.olivares.ai` 分发供 `docker load` 加载，仅限 `linux/amd64`）属于 Olivares AI Business 制品。使用运维方托管 Cosign 密钥签名离线包的完全断网（air-gapped）安装需要 Olivares AI Enterprise（参见 [在 air-gapped 环境中安装](/zh/how-to/air-gap-install/)）。

## 前置条件

- 在可信中转主机或 CI Runner 上安装 `curl`、`crane`、`cosign` 和 `slsa-verifier`，并具备访问 GitHub、Sigstore Rekor 及源镜像仓库的出站网络权限。
- 具备私有 OCI 仓库（例如 `registry.internal.example/platform/olivares`）的推送凭据（`docker login` 或 `crane auth login`）。
- 支持在多架构清单旁存储 Cosign 签名与证明制品的 OCI 1.1 兼容私有仓库（如 Harbor、GitLab Container Registry、AWS ECR、Artifact Registry 或 Azure Container Registry）。

## 上游仓库与镜像坐标

Olivares AI 将完全一致的多架构镜像（需要 `x86-64-v2` 的 `linux/amd64` 与 `linux/arm64`）同步发布到两个公共仓库：

| 仓库 | 坐标 | 说明 |
|---|---|---|
| Docker Hub（主仓库） | `docker.io/olivaresai/olivares:<version>` | 官方拉取坐标；匿名拉取受 Docker Hub 速率限制。 |
| GHCR（备用 / 构建仓库） | `ghcr.io/olivaresai/olivares:<version>` | 具有完全相同的 SHA-256 摘要、签名与证明（通过 `cosign copy` 同步）；公开镜像匿名拉取不限速。 |
| 加固变体（Business） | `licenses.olivares.ai`（`docker load` 归档） | 仅限 `linux/amd64`；作为 Olivares AI Business 的已签名 FIPS 140-3 与 STIG 容器归档分发，而非公开镜像仓库标签。 |

发布标签**不带前导 `v`**（例如 `<MAJOR.MINOR.PATCH>`，而非 `v<version>`）。

## 1. 解析发布标签与不可变 SHA-256 摘要

切勿先校验可变标签再单独按标签拉取或镜像。首先将发布标签解析为不可变的多架构索引摘要：

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# 若 Docker Hub 触发匿名拉取限速，可切换至摘要完全一致的 GHCR：
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. 验证签名、SBOM、OpenVEX 与 SLSA 溯源证明

在向私有仓库复制任何内容之前，针对项目的 GitHub Actions 发布工作流身份验证已解析的摘要：

```bash
IDENTITY="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag"
ISSUER="https://token.actions.githubusercontent.com"

cosign verify "$REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "$tag"
```

每条命令都必须以退出码 `0` 结束。`spdxjson` 与 `openvex` 证明分别对应绑定到该镜像摘要的发布 SBOM（`olivares.spdx.sbom.json`）和 OpenVEX（`olivares.vex.openvex.json`）。

## 3. 按摘要镜像镜像本体、签名与证明

使用 `cosign copy` 将多架构索引、镜像层、Cosign 签名与证明一并复制到私有仓库，同时保持摘要完全不变：

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

确认镜像后的清单摘要与上游完全一致，并直接针对私有仓库引用重新验证 Cosign 签名：

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. 按摘要固定并部署

在所有部署清单中引用 `$MIRROR_REF`（`@sha256:<digest>`），切勿使用浮动标签：

| 目标 | 配置 |
|---|---|
| Docker Compose（`deploy/compose/.env`） | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` 并配置 `imagePullSecrets` |
| Olivares AI Business Helm chart | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

保持 `OLIVARES_TOOL_RELEASE_CHECK` 未设置（默认关闭），确保运行中的引擎在私有网络内不会向外部发布渠道发起版本检查。

## 5. 供应链准入控制与运行时策略执行

理解镜像同步、摘要固定与 Olivares AI 运行时安全模型之间的关系：

- **镜像准入采用 deny-closed：** 当 Kubernetes 准入控制器针对私有仓库校验 Cosign 签名与 `@sha256:<digest>` 时，未签名或被篡改的镜像会在 Pod 启动前被阻止。
- **运行时观测与强制执行的区分：** 运行期间，Olivares AI 的观测（采集器与审计接入）位于带外，而引擎支撑的强制执行 hook（例如 Claude Code hook）在引擎不可达时会以 **deny-closed** 方式拒绝执行。将已验证的镜像同步到高可用内部仓库，可防止节点替换或 Pod 重新调度因 Docker Hub 限速或外网中断而受阻。

## 验证摘要

| 步骤 | 命令 | 预期结果 |
|---|---|---|
| 摘要一致性 | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | 退出码 `0`（SHA-256 完全匹配） |
| 私有仓库签名 | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | 私有仓库上的无密钥签名验证通过 |
| 私有仓库 SBOM | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | 私有仓库上的 SPDX 证明验证通过 |
| 架构列表 | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | 列出 `linux/amd64` 与 `linux/arm64` |

## 故障排查

| 现象 | 可能原因 | 解决方法 |
|---|---|---|
| Docker Hub 返回 `TOOMANYREQUESTS` | 触发了 `docker.io` 匿名拉取速率限制。 | 执行 `docker login` 认证，或将 `SOURCE_REPO` 切换为 `ghcr.io/olivaresai/olivares`（摘要一致）。 |
| 复制到私有仓库后 `cosign verify` 失败 | 使用了 `docker pull`/`docker push` 或 `crane copy`，遗漏了 Cosign 签名和证明标签。 | 使用 `cosign copy "$REF" "$PRIVATE_REPO:$tag"` 将签名与证明一并复制。 |
| 推送到私有仓库后摘要发生变化 | Docker 重新压缩了镜像层，或将多架构索引降级为单平台清单。 | 不要用 `docker pull`/`docker push` 做镜像同步，使用 `cosign copy` 保持多架构 OCI 索引摘要不变。 |
| `cosign verify` 报证书身份不匹配 | `--certificate-identity` 中的标签带了前导 `v` 或与解析的 `$tag` 不一致。 | 确认 `$tag` 不含前导 `v` 且与 GitHub 发布标签完全一致。 |
| 私有仓库拒绝 OCI referrer 制品 | 旧版仓库不支持 Cosign 标签或 OCI 1.1 referrer 存储。 | 升级镜像仓库或在目标仓库中启用 OCI 制品 / Cosign 支持。 |

## 运维检查清单

- 验证前已将上游发布标签解析为不可变 `@sha256:<digest>`。
- 无密钥 Cosign 签名、`spdxjson` SBOM、`openvex` 与 `slsa-verifier` 全部以退出码 `0` 通过。
- 使用 `cosign copy` 完成镜像、签名与证明同步（未通过 `docker push` 重推）。
- 确认私有仓库摘要与上游一致，并直接针对私有仓库重新完成签名验证。
- 所有 Docker Compose、Kubernetes 与 Helm 部署均引用 `@sha256:<digest>`，且 `OLIVARES_TOOL_RELEASE_CHECK` 保持未设置。
