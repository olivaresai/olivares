---
title: プライベートレジストリ向けに Olivares AI コンテナイメージをミラーリングしダイジェストを検証する
description: >-
  Olivares AI コンテナイメージの不変 SHA-256 ダイジェストを解決し、キーレス
  Cosign 署名・SPDX SBOM・OpenVEX・SLSA 来歴を検証したうえで、プライベート
  レジストリへミラーリングしてダイジェスト固定でデプロイする手順。
---

サプライチェーン検証を損なわずに Olivares AI コンテナイメージをプライベートレジストリへミラーリングするには、Docker Hub または GHCR 上のリリースタグを不変の `@sha256:<digest>` に解決し、そのダイジェストに対してキーレス Sigstore 署名・`spdxjson` SBOM・`openvex`・SLSA 来歴を検証します。次に `cosign copy` でイメージ・署名・証明（attestation）を一括コピーし、ミラー後のダイジェストが完全一致することを確認したうえで、`@sha256:<digest>` のみでデプロイします。

> Docker Hub または GHCR からの標準ミラーリングはすべての Olivares AI リリースで利用できます。堅牢化 FIPS 140-3 および STIG コンテナアーカイブ（`licenses.olivares.ai` 経由で `docker load` 向けに配布、`linux/amd64` 専用）は Olivares AI Business の成果物です。運用者管理の Cosign 鍵で署名されたオフラインバンドルを用いる完全エアギャップ環境へのインストールには Olivares AI Enterprise が必要です（[エアギャップ環境にインストールする](/ja/how-to/air-gap-install/) を参照）。

## 前提条件

- GitHub、Sigstore Rekor、およびソースレジストリへ外部アクセスできる信頼されたステージング端末または CI ランナー上に、`curl`、`crane`、`cosign`、`slsa-verifier` がインストールされていること。
- プライベート OCI レジストリ（例: `registry.internal.example/platform/olivares`）へのプッシュ認証情報（`docker login` または `crane auth login`）。
- マルチアーキテクチャマニフェストに加えて Cosign の署名・証明アーティファクトを保存できる OCI 1.1 対応プライベートレジストリ（Harbor、GitLab Container Registry、AWS ECR、Artifact Registry、Azure Container Registry など）。

## アップストリームレジストリとイメージ座標

Olivares AI は同一のマルチアーキテクチャイメージ（`x86-64-v2` が必要な `linux/amd64`、および `linux/arm64`）を 2 つの公開レジストリに配信しています。

| レジストリ | 座標 | 備考 |
|---|---|---|
| Docker Hub（プライマリ） | `docker.io/olivaresai/olivares:<version>` | 公式プル座標。匿名プルには Docker Hub のレート制限が適用されます。 |
| GHCR（フォールバック / ビルド） | `ghcr.io/olivaresai/olivares:<version>` | 同一の SHA-256 ダイジェスト・署名・証明（`cosign copy` で複製）。公開イメージの匿名プルにレート制限はありません。 |
| 堅牢化バリアント（Business） | `licenses.olivares.ai`（`docker load` アーカイブ） | `linux/amd64` 専用。公開レジストリタグではなく、Olivares AI Business の署名済み FIPS 140-3 / STIG コンテナアーカイブとして配布されます。 |

リリースタグに**先頭の `v` は付きません**（例: `v<version>` ではなく `<MAJOR.MINOR.PATCH>`）。

## 1. リリースタグと不変の SHA-256 ダイジェストを解決する

可変タグを検証してから別コマンドでプルやミラーを行わないでください。最初にリリースタグを不変のマルチアーキテクチャインデックスダイジェストへ解決します。

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# Docker Hub の匿名プル制限に達した場合の同一ダイジェスト代替先:
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. 署名・SBOM・OpenVEX・SLSA 来歴を検証する

プライベートレジストリへコピーする前に、解決したダイジェストをプロジェクトの GitHub Actions リリースワークフロー ID に対して検証します。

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

すべてのコマンドが終了コード `0` を返す必要があります。`spdxjson` と `openvex` の証明は、イメージダイジェストに紐付けられたリリース SBOM（`olivares.spdx.sbom.json`）および OpenVEX（`olivares.vex.openvex.json`）に対応します。

## 3. イメージ・署名・証明をダイジェストでミラーリングする

`cosign copy` を使用すると、マルチアーキテクチャインデックス、レイヤー、Cosign 署名、証明を正確なダイジェストを保ったままプライベートレジストリへ一括転送できます。

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

ミラー後のマニフェストダイジェストがアップストリームと完全一致することを確認し、プライベートレジストリ上の参照に対して Cosign 署名を再検証します。

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. ダイジェスト固定でデプロイする

デプロイマニフェストでは浮動タグを使わず、常に `$MIRROR_REF`（`@sha256:<digest>`）を指定します。

| 対象 | 設定例 |
|---|---|
| Docker Compose（`deploy/compose/.env`） | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` および `imagePullSecrets` |
| Olivares AI Business Helm チャート | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

稼働中のエンジンが閉域ネットワーク内から外部のリリースチャネルへ通信しないよう、`OLIVARES_TOOL_RELEASE_CHECK` は未設定（既定オフ）のままにしてください。

## 5. サプライチェーンアドミッションとランタイム強制の関係

ミラーリングおよびダイジェスト固定と、Olivares AI のランタイムセキュリティモデルとの関係を把握しておきます。

- **イメージアドミッションは deny-closed:** Kubernetes アドミッションコントローラーがプライベートレジストリ上の Cosign 署名と `@sha256:<digest>` を検証する場合、未署名または改ざんされたイメージは Pod 起動前にブロックされます。
- **実行時の観測と強制の違い:** 稼働後、Olivares AI の観測（コレクターおよび監査インジェスト）はアウトオブバンドで動作する一方、エンジン連携型の強制フック（Claude Code フックなど）はエンジン到達不能時に **deny-closed** で拒否します。検証済みイメージを高可用性の社内レジストリへミラーしておくことで、ノード交換や Pod 再スケジュール時に Docker Hub のレート制限や外部障害で停止するリスクを排除できます。

## 検証サマリー

| 項目 | コマンド | 期待される結果 |
|---|---|---|
| ダイジェスト一致 | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | 終了コード `0`（SHA-256 完全一致） |
| ミラー先署名検証 | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | プライベートレジストリ上でキーレス署名が検証成功 |
| ミラー先 SBOM 検証 | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | プライベートレジストリ上で SPDX 証明が検証成功 |
| 対応アーキテクチャ一覧 | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | `linux/amd64` と `linux/arm64` が表示される |

## トラブルシューティング

| 症状 | 考えられる原因 | 対処方法 |
|---|---|---|
| Docker Hub から `TOOMANYREQUESTS` が返る | `docker.io` の匿名プルレート制限に達した。 | `docker login` で認証するか、`SOURCE_REPO` を `ghcr.io/olivaresai/olivares`（同一ダイジェスト）へ切り替えます。 |
| コピー後にプライベートレジストリで `cosign verify` が失敗する | `docker pull`/`docker push` や `crane copy` を使ったため Cosign 署名・証明タグがコピーされていない。 | `cosign copy "$REF" "$PRIVATE_REPO:$tag"` を使用し、署名と証明を含めてコピーします。 |
| プライベートレジストリへのプッシュ後にダイジェストが変わる | Docker がレイヤーを再圧縮したか、マルチアーキテクチャインデックスが単一プラットフォーム化された。 | ミラーリングに `docker pull`/`docker push` は使わず、`cosign copy` で OCI インデックスダイジェストを維持します。 |
| `cosign verify` で証明書 ID 不一致エラーが出る | `--certificate-identity` のタグに先頭の `v` が含まれているか、解決済み `$tag` と異なっている。 | `$tag` に先頭の `v` が付いておらず、GitHub リリースタグと一致していることを確認します。 |
| プライベートレジストリが OCI referrer アーティファクトを拒否する | 古いレジストリが Cosign タグまたは OCI 1.1 referrer 保存に対応していない。 | レジストリを更新するか、対象リポジトリで OCI アーティファクト / Cosign サポートを有効化します。 |

## 運用チェックリスト

- 検証前にアップストリームのリリースタグを不変の `@sha256:<digest>` へ解決した。
- キーレス Cosign 署名、`spdxjson` SBOM、`openvex`、`slsa-verifier` のすべてが終了コード `0` で通過した。
- `docker push` ではなく `cosign copy` でイメージ・署名・証明を一括ミラーリングした。
- ミラー後のダイジェストがアップストリームと一致することを確認し、プライベートレジストリ上で署名を再検証した。
- すべての Docker Compose、Kubernetes、Helm 構成で `@sha256:<digest>` を固定し、`OLIVARES_TOOL_RELEASE_CHECK` は未設定のままにしている。
