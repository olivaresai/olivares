---
title: ダウンロードしたものを検証する
description: >-
  実行する前に、リリースの署名、SLSA プロベナンス、SBOM、OpenVEX の表明を検証する。
---

> デプロイ用パッケージは Olivares AI Business チャネルで提供されます。ローカルチャートを使う前に、チャネルの手順でパッケージと発行者を検証してください。マニフェストの例では Olivares AI Business が提供する `business-install.yaml` を使います。エアギャップ環境へのインストールには Olivares AI Enterprise が必要です。


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

使用前に Olivares AI リリースの各アーカイブ、パッケージ、コンテナーイメージを署名付き `checksums.txt`・SBOM・OpenVEX・SLSA 来歴証明で検証してください。

Olivares AI は自分のホスト上で動くので、リリースに対して最初にすべきことは、それが
**プロジェクトが公開したものであると証明すること** です。Olivares AI のリリースは、
暗号的に検証するために必要なすべてを同梱しています: チェックサムに対する署名、SLSA
プロベナンスの表明、そしてコンテナイメージに対して表明された SBOM (SPDX) と OpenVEX
ドキュメントが 1 つずつ — すべて **タグではなくダイジェストで** 参照されます。

:::caution[`curl | sh` か、先にダウンロードするか]
インストールコマンド `curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh` が実行する
スクリプトは、インストールするものを検証します: パッケージリポジトリの署名鍵、またはリリースの
署名とアーカイブの SHA-256 です。スクリプト自体は、実行前に検証されません。ポリシーでその検証が
必要な場合は、成果物をダウンロードし、**検証し**、
その後でのみ実行してください。以下の手順がその方法です。
:::

## リリースに同梱されるもの

| 成果物 | 内容 |
|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | アーカイブ、パッケージ、インストーラー、`release-commit.txt`、`release-build-context.json` の SHA-256。cosign の署名と証明書付き |
| `*_<os>_<arch>.tar.gz` | リリースアーカイブ |
| `olivares.spdx.sbom.json` | リリースの SBOM (SPDX)。コンテナイメージから生成され、ダイジェストでイメージに表明 |
| `olivares.vex.openvex.json` | リリースの OpenVEX。ダイジェストでコンテナイメージに表明 |
| `*.intoto.jsonl` | SLSA Build L3 プロベナンス |
| コンテナイメージ | GHCR と Docker Hub に公開され、digest で検証・固定 |
| Helm チャートのソース | `./business-chart` からインストール。OCI 公開は未検証です（`publication-unverified`：このリポジトリから公開されたことはありません） |

## ワンコマンドの経路

リポジトリには `scripts/verify-release.sh` が同梱されており、チェーン全体を実行します:
`checksums.txt` に対する署名を検証し、すべての成果物の SHA-256 を再計算し、SLSA プロベナンスを検証します。アーカイブごとの SBOM と OpenVEX のステップはスキップと報告されます。リリースはこの 2 つの文書を代わりにコンテナイメージに対して証明しているためです (下記参照)。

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

プロベナンスのステップは、リリースのバージョンにかかわらず fail closed です。[slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) がインストールされていない場合、リリースの `multiple.intoto.jsonl` がディレクトリにない場合、または照合できる `.tar.gz` か `.zip` アーカイブがない場合、スクリプトはエラーで終了します。エラーはプロベナンスが**検証されていない**こと (英語で `provenance was NOT verified`) と、何をすべきかを示します。プロベナンスを意図的にスキップする方法は `--no-provenance` だけで、そのときスクリプトは provenance が NOT verified だと表示し、最後の行も成功の行の代わりに同じことを示します。これから実行するリリースにこのフラグを使わないでください。SBOM と OpenVEX のステップは異なります。スキップと報告され、実行はそのまま成功します。リリースは両方の文書をコンテナイメージに対して証明しているためです (下記参照)。

`--key` は、リリースワークフローのアイデンティティではなく公開鍵に対して署名を検証し、透明性ログを
無視します。これで証明されるのは、ファイルが対応する秘密鍵で署名されたことであり、プロジェクトが
公開したことではありません。その公開鍵は、検証するファイルとは別の経路で鍵の所有者から入手して
ください。

`--offline` が cosign 呼び出しから取り除くのは Rekor の照会だけで、検証がネットワーク不要になる
わけではありません。keyless 検証には引き続き Sigstore の信頼ルート材料が必要で、キャッシュ済みで
なければ cosign が取得します。また、スクリプトには `--trusted-root` オプションがありません。
SLSA ステップはオフラインオプションなしで `slsa-verifier` を実行します。

## 何をチェックするか、ステップごと

チェックを自分で実行したい場合、スクリプトが行うのは以下のとおりです:

1. **チェックサムに対する署名** — keyless で、プロジェクトの GitHub Actions アイデンティティ
   と OIDC issuer に対して検証されます:

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **成果物の完全性** — ダウンロードしたすべての成果物が `checksums.txt` と一致しなければ
   なりません:

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM (SPDX) と OpenVEX** (プロジェクトの到達可能性ベースの脆弱性ステートメント) — リリースはそれぞれ 1 つをコンテナイメージに対して表明します。下の「コンテナイメージを検証する」を参照してください。

4. **SLSA プロベナンス** (先に [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation) をインストールしておく):

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path multiple.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## コンテナイメージを検証する

先に [`crane`](https://github.com/google/go-containerregistry/blob/main/cmd/crane/README.md#installation)、[`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/)、[`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation) をインストールしてください。

公開されたイメージについては、ダイジェストを解決し、GitHub Actions アイデンティティに
対して検証します (この経路は keyless でネットワークを必要とします)。`spdxjson` と `openvex` の
表明は、ダイジェストでイメージに表明されたリリースの SBOM (`olivares.spdx.sbom.json`) と
OpenVEX (`olivares.vex.openvex.json`) です:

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

イメージは常に **ダイジェストで** (`@sha256:…`) デプロイし、可変タグでは決してデプロイ
しないでください。

## Server イメージを検証する

**同じリリース**の ISO と `SHA256SUMS-server` を [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/) からダウンロードし、同じディレクトリに置きます。GitHub リリースのファイルは 2 GiB を超えられないため、イメージはこちらから配信されます。[Olivares AI Server リリース一覧](https://github.com/olivaresai/olivares-server/releases)にある各リリースのページには、リリースノートと各イメージへのリンクがあります。`SHA256SUMS-server` は downloads.olivares.ai のものを使用してください。Server 1.0.5<!-- release-fixed --> 以降、GitHub リリースにある同名のファイルに記載されているのは 2 つの Server パッケージ（`.rpm`）だけで、イメージは含まれません。ダウンロードしたイメージを `SHA256SUMS-server` と照合してください。

```bash
set -euo pipefail
# ダウンロードした ISO がチェックサム一覧に含まれていることを要求し、そのハッシュを検証する
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

ISO が `OK` と報告された場合にのみ次に進んでください。デスクトップ版 ISO の場合は `ISO=olivares-appliance-server-gnome-amd64.iso` を指定します。同じ手順で一覧に記載された QCOW2 や OVA ファイルも検証できます。

これで、手元のイメージが `SHA256SUMS-server` に記載されたものと一致することがわかります。そのファイルを誰が公開したかはわかりません。このガイドには Server イメージの署名検証の手順はありません。

## エアギャップ環境では

**エアギャップバンドル** は運用者が自分で管理する cosign 鍵を使って作成し、対応する
`cosign.pub` がバンドルに含まれます。バンドルのスクリプトは Rekor を使わずに、Helm チャートと
保存されたイメージをその鍵で検証します。イメージが検証を通るのは、その鍵で作成された署名を持つ
場合だけです。検証対象のバンドル自身から読み取った鍵は、そのバンドルを認証しません。バンドルを
信頼する前に、鍵の所有者から別の経路で受け取った写しと比較してください。
[エアギャップ環境でインストールする](/how-to/air-gap-install/) を参照してください。

:::note[表明の利用可能性に関する正直な注記]
検証は、あるリリースが実際に公開した表明の分だけ完全になります。検証器は実行する各
ステップを報告します。リリースが成果物を省略している場合 (たとえば SBOM を添付しなかった
ビルド)、対応するステップにはチェックするものがありません。リリースワークフローは、標準の
ビルドに対して上記の SBOM、OpenVEX、SLSA の成果物を添付します。
:::
