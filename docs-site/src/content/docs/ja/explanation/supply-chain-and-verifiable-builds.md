---
title: サプライチェーンの完全性と検証可能なビルド
description: >-
  Olivares AI がどのようにリリースをビルド・署名・証明しているか。キーレス Cosign
  署名や SLSA Build L3 プロベナンスから、SPDX SBOM、OpenVEX、各エディションの
  検証フローまでを解説します。
---

Olivares AI は、リポジトリやターミナル、AI ツールへ直接アクセスできる自社管理のインフラ上で稼働します。バイナリやコンテナイメージを信頼するためにベンダーの約束を信じる必要はありません。すべてのリリースには、どのソースコミットからどの自動ワークフローによってビルドされたかを示す暗号学的な証明が付属します。

## 検証可能なビルドチェーン

タグ付けされたすべてのリリース（`MAJOR.MINOR.PATCH`）は、固定されたツールチェーンでビルドされ、公開前に検証されます。

1. **ソースとアクションの固定:** リリースワークフロー内のサードパーティ製 GitHub Actions は 40 文字の完全なコミット SHA で固定されています。一方、再利用可能な `slsa-github-generator` ワークフローは、`slsa-verifier` がビルダー ID を検証できるよう semver タグで固定されています。
2. **Go ツールチェーンの固定と静的ビルド:** `core/go.mod` で Go ツールチェーン（`go 1.26.6`）を固定し、`CGO_ENABLED=0`、純粋 Go の SQLite（`modernc.org/sqlite`）、`-trimpath`、`-buildid=`、コミット時刻に固定した `mod_timestamp` により、Linux と macOS（`amd64` / `arm64`）向けの決定論的な静的バイナリを生成します。`-tags release` と公開済みの 2 つの検証用公開アンカー（`OLIVARES_LICENSE_PUBKEY` および `OLIVARES_OTA_PUBKEY`）を指定してソースから再ビルドすると、公開されている SHA-256 と一致します。
3. **公開前のセキュリティゲート:** アーティファクトへの署名や公開の前に、CI は全 Go モジュールに対する `govulncheck`（到達可能で未免除の脆弱性があれば失敗）、`gitleaks` によるシークレットスキャン、および生成された SBOM に対する `scripts/sbom-check-cisa.sh` を実行します。

## アーティファクト署名、SBOM、OpenVEX

| アーティファクト | 形式 / 標準 | 検証方法 |
|---|---|---|
| `checksums.txt`（+ `.sig`, `.pem`） | キーレス Cosign（Fulcio + Rekor）で署名された SHA-256 マニフェスト | リリースワークフローの GitHub OIDC ID に対して `cosign verify-blob` を実行し、続いて `sha256sum --check` |
| バイナリ、`.tar.gz`、`.deb`、`.rpm`、`.apk`、`.pkg.tar.zst`、Windows `.exe` | ネイティブパッケージおよびアーカイブ | `checksums.txt` で検証し、`multiple.intoto.jsonl` に対して `slsa-verifier verify-artifact` を実行 |
| コンテナイメージ（`docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares`） | `@sha256:...` ダイジェスト固定のマルチアーキテクチャ OCI イメージ（`amd64`, `arm64`） | `cosign verify` および `slsa-verifier verify-image` |
| `olivares.spdx.sbom.json` | SPDX-JSON 形式の単一リリース SBOM（公開イメージから `syft` で生成） | ダイジェスト指定でイメージに対し `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | 到達可能性に基づく OpenVEX ドキュメント（`govulncheck -format openvex`） | ダイジェスト指定でイメージに対し `cosign verify-attestation --type openvex` |
| Olivares AI Server イメージ（ISO, QCOW2, OVA） | `downloads.olivares.ai/server/` で配布 | `SHA256SUMS-server` に対して `sha256sum --check`（Server イメージ用の Cosign 署名は公開されていません） |

リリースではアーカイブごとの SBOM は配布せず、コンテナイメージにダイジェストでアテストされた **1 つ**の SPDX-JSON SBOM（`olivares.spdx.sbom.json`）を公開しています。すべてのアーカイブ、ネイティブパッケージ、および Windows セットアップ実行ファイルは署名済み `checksums.txt` で網羅されます。

:::note[インストーラーをシェルへ直接パイプしないでください]
リリース URL に対して `curl | bash` を実行しないでください。まず成果物をダウンロードし、[ダウンロードしたファイルの検証](/ja/how-to/verify-a-release/)の手順で Cosign 署名と SHA-256 チェックサムを確認したうえでインストールしてください。
:::

## エディションごとの検証範囲

サプライチェーン検証は信頼基盤の一部であり、有償ライセンスで制限されることはありません。

- **Olivares AI Community:** 無料、AGPL-3.0-only、ユーザー数無制限。署名済みバイナリ、各種 Linux ネイティブパッケージ、Windows `.exe`、マルチアーキテクチャコンテナイメージ、Olivares AI Server インストールイメージ、およびライセンス不要でオフライン更新バンドルを検証する `olivares upgrade --bundle ./release-bundle --check` を含みます。
- **Olivares AI Engineer:** Community と同じ署名済みリリース基盤上で、エージェント成果物レジストリと部品表（BOM）を追加します。
- **Olivares AI Business:** Business チャネルを通じて配布される Helm チャート、Kubernetes オペレーター、Terraform モジュール、モデルガバナンス記録（製品内の CycloneDX 1.6 / SPDX 3.0.1 AI プロファイル対応モデル AIBOM を含む）、および FIPS 140-3（`GOFIPS140=v1.0.0`, `GODEBUG=fips140=on`）/ STIG コンテナイメージバリアントを追加します。
- **Olivares AI Enterprise:** 完全エアギャップ環境でのインストール（`--check` なしの `olivares upgrade --bundle`）、独立した `cosign.pub` 鍵で検証する運用者署名のエアギャップバンドル、およびカスタム LTS やミラー構成に対応します。

具体的な検証コマンドは[ダウンロードしたファイルの検証](/ja/how-to/verify-a-release/)、エディションの境界については[オープンコアとライセンス](/ja/explanation/open-core-and-licensing/)を参照してください。
