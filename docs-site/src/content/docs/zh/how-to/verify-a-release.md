---
title: 验证你下载的内容
description: >-
  在运行之前，先验证一个发布的签名、SLSA 来源证明、SBOM 和 OpenVEX 证明。
---

> 部署包通过 Olivares AI Business 渠道提供。使用本地 chart 前，请按渠道说明验证包及其发布者。清单示例使用 Olivares AI Business 提供的 `business-install.yaml`。隔离环境安装需要 Olivares AI Enterprise。


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

使用前请依据已签名的 `checksums.txt` 清单、SBOM、OpenVEX 和 SLSA 来源证明校验每个 Olivares AI 版本的归档、软件包与容器镜像。

Olivares AI 运行在你自己的主机上，因此你拿到一个发布后首先应做的，就是 **证明它确实是项目所发布的那一个**。Olivares AI 的发布会随附你做加密验证所需的一切：对校验和的签名、一份 SLSA 来源证明，以及各一份对容器镜像做了证明的 SBOM（SPDX）和 OpenVEX 文档 — 全部 **按 digest 引用，绝不按标签**。

:::caution[`curl | sh`，还是先下载]
安装命令 `curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh` 运行的脚本会检查它所安装的内容：软件包仓库的签名密钥，或者发布的签名和归档的 SHA-256。脚本本身在运行之前没有经过检查。如果你的策略要求这项检查，请先下载产物，**验证它们**，然后才运行。下面的步骤就是做法。
:::

## 一个发布随附哪些内容

| 产物 | 它是什么 |
|---|---|
| `checksums.txt`（+ `.sig`、`.pem`） | 归档文件、软件包、安装脚本、`release-commit.txt` 和 `release-build-context.json` 的 SHA-256，附带 cosign 签名和证书 |
| `*_<os>_<arch>.tar.gz` | 发布归档文件 |
| `olivares.spdx.sbom.json` | 发布的 SBOM（SPDX），从容器镜像生成，并按 digest 对该镜像做证明 |
| `olivares.vex.openvex.json` | 发布的 OpenVEX，按 digest 对容器镜像做证明 |
| `*.intoto.jsonl` | SLSA Build L3 来源证明 |
| 容器镜像 | 发布到 GHCR 和 Docker Hub，按 digest 验证并固定 |
| Helm chart 源码 | 从 `./business-chart` 安装；其 OCI 发布未经验证（`publication-unverified`：从未从本仓库发布） |

## 单命令路径

仓库提供了 `scripts/verify-release.sh`，它会运行完整链条：验证对 `checksums.txt` 的签名，重新计算每个产物的 SHA-256，并验证 SLSA 来源证明。其中每个归档文件的 SBOM 和 OpenVEX 步骤会报告为已跳过：该发布改为把这两份文档证明到容器镜像上（见下文）。

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# Run it from the directory that holds the downloaded files.

# Default: keyless (Sigstore). Needs Rekor and Sigstore trusted-root material.
/path/to/olivares/scripts/verify-release.sh

# Pin the SLSA provenance to the latest (or a specific) source tag.
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
/path/to/olivares/scripts/verify-release.sh --source-tag "$tag"

# Key-based: only for files signed with a private key you control.
# Releases are signed keyless and do not publish a public key.
/path/to/olivares/scripts/verify-release.sh --key /path/to/your-cosign.pub

# Skip the SLSA provenance on purpose. The script says provenance was NOT verified.
/path/to/olivares/scripts/verify-release.sh --no-provenance
```

无论发布版本是多少，来源证明这一步都是失败即关闭的。当 [slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) 未安装、目录中没有该发布的 `multiple.intoto.jsonl`，或没有可用于核对的 `.tar.gz` 或 `.zip` 归档时，脚本会报错退出。错误信息会说明来源证明**未经验证**（英文为 `provenance was NOT verified`），以及应当怎么做。唯一能有意跳过来源证明的方式是 `--no-provenance`；此时脚本会说明 provenance NOT verified，最后一行也会以此代替成功行。不要对你即将运行的发布使用该选项。SBOM 和 OpenVEX 步骤不同：这两步会报告为已跳过，运行仍然成功，因为该发布把这两份文档证明到容器镜像上（见下文）。

`--key` 使用公钥而不是发布工作流的身份来验证签名，并忽略透明日志。它证明文件是用对应的私钥签名的，但不能证明这些文件由项目发布。请通过与待验证文件分离的渠道，从密钥所有者处获取该公钥。

`--offline` 只从 cosign 调用中去掉 Rekor 查询，并不会让验证无需网络。无密钥验证仍然需要 Sigstore 信任根材料，尚未缓存时由 cosign 获取；而且脚本没有 `--trusted-root` 选项。SLSA 步骤运行 `slsa-verifier` 时不带任何离线选项。

## 它逐步检查什么

如果你更愿意自己运行这些检查，脚本所做的就是：

1. **对校验和的签名** — 无密钥，对照项目的 GitHub
   Actions 身份和 OIDC issuer 进行验证：

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **产物完整性** — 每个下载的产物都必须与 `checksums.txt` 匹配：

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM（SPDX）和 OpenVEX**（项目基于可达性的漏洞声明）— 该发布把这两份文档各一份证明到容器镜像上；参见下文“验证容器镜像”。

4. **SLSA 来源证明**（需先安装 [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation)）：

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path multiple.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## 验证容器镜像

请先安装 [`crane`](https://github.com/google/go-containerregistry/blob/main/cmd/crane/README.md#installation)、[`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/) 和 [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation)。

对于已发布的镜像，解析其 digest 并对照 GitHub Actions 身份进行验证（此路径无密钥且需要网络）。`spdxjson` 和 `openvex` 证明即发布的 SBOM（`olivares.spdx.sbom.json`）和 OpenVEX（`olivares.vex.openvex.json`），按 digest 对镜像做了证明：

```bash
IMAGE=docker.io/olivaresai/olivares
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares --source-tag "$tag"
```

始终 **按 digest** 部署镜像（`@sha256:…`），绝不按可变标签。

## 验证 Server 镜像

从 [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/) 下载**同一版本**的 ISO 和 `SHA256SUMS-server`，并保存在同一目录中。GitHub 发布中的文件不能超过 2 GiB，因此镜像从这里提供。[Olivares AI Server 发布页](https://github.com/olivaresai/olivares-server/releases)上该版本的页面包含发布说明以及指向每个镜像的链接。请使用 downloads.olivares.ai 上的 `SHA256SUMS-server`：从 Server 1.0.5<!-- release-fixed --> 起，GitHub 发布中的同名文件只列出两个 Server 软件包（`.rpm`），不包含镜像。使用 `SHA256SUMS-server` 校验已下载的镜像：

```bash
set -euo pipefail
# 校验所下载的具体 ISO，并要求它必须存在于校验和表中。
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

仅当 ISO 输出 `OK` 时才继续安装。对于桌面版 ISO，请设置 `ISO=olivares-appliance-server-gnome-amd64.iso`。同一流程也适用于校验和表中列出的 QCOW2 或 OVA 文件。

这表明你手中的镜像就是 `SHA256SUMS-server` 中列出的那个，但并不能表明该文件由谁发布：本指南没有提供 Server 镜像的签名验证步骤。

## 在气隙环境中

**气隙 bundle** 由运维人员使用自己控制的 cosign 密钥构建，bundle 中包含对应的 `cosign.pub`。bundle 的脚本在不使用 Rekor 的情况下，用该密钥验证 Helm chart 和已保存的镜像；只有带有该密钥所做签名的镜像才能通过。从被验证的 bundle 本身读取的密钥不能认证该 bundle：在信任 bundle 之前，请将它与密钥所有者通过独立渠道交给你的副本进行比较。参阅
[在气隙环境中安装](/how-to/air-gap-install/)。

:::note[关于证明可用性的诚实说明]
验证的完整程度只取决于某个发布实际发布了哪些证明。验证器会报告它运行的每个步骤；如果某个发布省略了某个产物（例如某次构建未附带 SBOM），相应步骤就无内容可检查。发布工作流会为标准构建附带上面列出的 SBOM、OpenVEX 和 SLSA 产物。
:::
