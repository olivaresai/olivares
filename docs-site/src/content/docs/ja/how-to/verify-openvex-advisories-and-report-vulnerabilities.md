---
title: "OpenVEX アドバイザリと SBOM の検証、および脆弱性の報告"
description: >-
  CI で Olivares AI のリリース署名、SPDX・CycloneDX SBOM、OpenVEX 到達可能性
  ステートメントを検証し、SECURITY.md に従って脆弱性を責任ある形で開示する手順。
---

すべてのエディションは同一の暗号検証および協調的脆弱性開示フローを共有します。**Olivares AI Community**（無料の AGPL-3.0 ベースエディション）は公開リリースで署名付きチェックサム、SLSA Build L3 プロベナンス、SPDX SBOM、OpenVEX ステートメントを公開し、**Olivares AI Engineer** はエージェント成果物レジストリと BOM を追加し、**Olivares AI Business** は同じ検証済みビルドパイプライン上で製品内コンプライアンス証跡 API（CycloneDX 1.6 および SPDX 3.0.1 AI プロファイルによるモデル AIBOM を含む）を追加します。

## 1. リリース保証アーティファクト

Olivares AI の標準リリースでは以下の検証可能アーティファクトが公開されます。

| アーティファクト | 用途 | 検証方法 |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | アーカイブ、パッケージ、インストーラの SHA-256 マニフェスト | `cosign verify-blob`（キーレス Sigstore）+ `sha256sum --check` |
| `multiple.intoto.jsonl` | SLSA Build L3 プロベナンス | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | リリース SBOM（SPDX JSON） | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | 到達可能性に基づく OpenVEX 脆弱性ステートメント | `cosign verify-attestation --type openvex` |
| コンテナイメージ (`@sha256:…`) | GHCR および Docker Hub 上の署名済み OCI イメージ | ダイジェスト固定の `cosign verify` |

コンテナイメージと検証コマンドは、可変タグのみではなく常に不変ダイジェスト（`@sha256:…`）で固定してください。

## 2. CI でリリース署名とチェックサムを検証する

CI パイプラインでは、ダウンロードしたバイナリやパッケージを信頼する前に、プロジェクトの GitHub Actions OIDC ID に対して `checksums.txt` の署名を検証します。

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

コンテナデプロイでは、ダイジェストを解決してイメージ署名と SLSA プロベナンスを検証します。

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

## 3. SPDX および CycloneDX SBOM の検証と利用

Olivares AI は各リリースに `olivares.spdx.sbom.json` を添付し、コンテナイメージダイジェストへアテストしています。CI でアテステーションを検証しペイロードを抽出します。

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

脆弱性スキャナや調達フローで SPDX と併せて **CycloneDX 1.6**（`cyclonedx-json@1.6`）が必要な場合は、検証済みイメージダイジェストから `syft` で CycloneDX SBOM を生成できます。

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. OpenVEX 脆弱性ステートメントの活用

Olivares AI は Go のコールグラフ到達可能性解析（`govulncheck -format openvex`）を用いて `olivares.vex.openvex.json` を生成します。依存関係の CVE が `go.mod` やイメージに含まれていても、コンパイル済みコールグラフ上で到達不能な場合、OpenVEX ドキュメントは `vulnerable_code_not_in_execute_path` の根拠付きで `status: "not_affected"` を記録します。

### OpenVEX アテステーションの検証

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### OpenVEX によるスキャナ検出結果のフィルタリング

検証済み OpenVEX ドキュメントを CI スキャナへ渡し、到達不能な推移的 CVE を監査可能な根拠とともに抑制します。

```bash
# Trivy の例: 検証済み SPDX SBOM に OpenVEX を適用してスキャン
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# status != not_affected のステートメントを確認
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. SECURITY.md に基づく脆弱性報告

Olivares AI のセキュリティ脆弱性を発見した場合は、`SECURITY.md` に公開され、[`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)（RFC 9116）で機械可読に案内されている協調的開示プロセスに従ってください。

- **非公開チャネル**: **`security@olivares.ai`** 宛に報告してください。疑わしい脆弱性について公開 GitHub Issue、Pull Request、Discussion を**作成しないでください**。
- **暗号化**: 報告を暗号化する場合は、機密情報を送る前に `security@olivares.ai` へ PGP 鍵を請求してください。
- **含めるべき情報**:
  - 問題の内容とセキュリティ上の影響の明確な説明。
  - 影響を受けるコンポーネントと正確なバージョンまたはコミット（`olivares version`）。
  - 最小限の再現手順、概念実証（PoC）、関連する構成。
  - 推奨される修正案（ある場合）。
- **サポート対象バージョン**: セキュリティ修正は `main` に適用され、次の署名付き `1.x` リリースで出荷されます。過去のリリースにはパッチが提供されないため、最新リリースへアップグレードしてください。
- **協調的開示の目標**（単一メンテナプロジェクトの目標であり、契約上の SLA ではありません）:
  - **受領確認**: 3 営業日以内。
  - **初期評価／トリアージ**: 10 営業日以内。
  - **開示ウィンドウ**: 受領確認から最長 90 日（早期に修正が公開された場合は短縮、複雑な案件は双方合意の上で延長）。
- **セーフハーバー**: `SECURITY.md` は、対象範囲を守り、所有または許可されたシステムのみをテストし、公開前に修正のための妥当な期間を確保する善意の研究者に対するセーフハーバーを定めています。

## 関連ガイド

- [ダウンロードの検証](/ja/how-to/verify-a-release/)
- [セキュリティ強化](/ja/how-to/security-hardening/)
- [信頼性と調達](/ja/explanation/security/trust-and-procurement/)
