---
title: "NetBoxとNautobot（IPAM/DCIM）でセルフホストOlivares AIエンクレーブを管理する"
description: >-
  NetBoxまたはNautobot上でOlivares AIサーバー、GPU推論ノード、分離されたVLAN/VRF、
  TLS証明書有効期限のカスタムフィールド、エグレス許可リストプレフィックスをモデル化し、
  ファイアウォール・DNSの自動生成、ゼロシークレットの読み取り専用エージェント照会、
  ドリフト調整を実現する手順を解説します。
---

専用のコントロールプレーンホスト、GPU推論ノード、セグメント化されたネットワークエンクレーブにまたがって Olivares AI を運用する場合、スプレッドシートや手作業のインベントリファイルはすぐに実態と乖離します。Olivares AI のトポロジーを **NetBox** または **Nautobot** に記録することで、IPAM/DCIM データベースをアドレス管理、VLAN/VRF 分離、証明書ライフサイクル、エグレス許可リストの権威ある **Source of Truth（SoT）** として活用できます。

本ガイドでは、NetBox または Nautobot で Olivares AI デプロイメントをモデル化し、そこからファイアウォールと DNS 設定を自動生成し、エージェントサンドボックス内に API トークンを置かずに読み取り専用インベントリ照会を提供し、継続的にドリフトを検出する方法を説明します。

## 1. Olivares AI サーバー、GPU ノード、VLAN、VRF をモデル化する

まず、各 Olivares AI エンクレーブの物理的および論理的な境界を定義し、すべてのホスト、待受ポート、ネットワークセグメントに明確な責任範囲を持たせます。

### 推奨 DCIM / IPAM タクソノミ

| オブジェクト種別 | 命名規則 | Olivares AI エンクレーブでの役割 |
| --- | --- | --- |
| **VRF** | `vrf-ai-enclave-prod` | Olivares AI のコントロールプレーンおよび推論ルーティングテーブルを一般社内ネットワークから分離します。 |
| **VLAN** | `vlan-410-ai-control`, `vlan-420-ai-gpu` | Olivares AI Go サーバー（TCP `8443` HTTPS/SSE/WebSocket および `8444` gRPC）と東西方向の GPU 推論トラフィックを分離します。 |
| **Prefix** | `10.240.10.0/24`, `10.240.20.0/24` | コントロールプレーンホストと GPU ワーカー向けのサブネット、および仮想 IP 用の `/32` 予約を割り当てます。 |
| **Device Role** | `olivares-control-plane`, `olivares-gpu-node` | `olivares` systemd サービスや Kubernetes ノードを実行するホストと、モデル推論用 GPU ハードウェアを区別します。 |
| **Service** | `olivares-https (8443/tcp)`, `olivares-grpc (8444/tcp)` | 自動ホストファイアウォール生成のため、各デバイスまたは VM の待受ソケットを記録します。 |

Linux ホストにデプロイする際は、各デバイスまたは仮想マシンのプライマリ IP を `OLIVARES_PUBLIC_URL` に設定する DNS 名（例: `https://ai.example.lan:8443`、またはリバースプロキシ背後の場合は `https://ai.example.lan`）と一致させてください。

## 2. TLS 証明書の有効期限とエグレス許可リストプレフィックスを追跡する

NetBox と Nautobot の両方で **Custom Fields**、**Tags**、**Config Contexts** が利用でき、セキュリティおよびネットワークチームはホストレコードの隣で証明書の状態とアウトバウンド許可リストを一元管理できます。

### Olivares AI TLS 追跡用カスタムフィールド

`dcim.device` および `virtualization.virtualmachine`（ロール `olivares-control-plane` に限定）に次のカスタムフィールドを作成します。

- `olivares_public_url` (`text`): ユーザー、パスキー、OIDC/SAML コールバックに提供される正規の HTTPS URL。
- `tls_ca_mode` (`select`: `local-ca`, `enterprise-pki`, `acme-dns`): ホストが `Olivares AI local CA`、アップロード済み PEM チェーン、または ACME 自動更新証明書のいずれを使用しているかを示します。
- `tls_cert_expiry` (`date`): `olivares certificate show` または自動 TLS プローブから取得した証明書の `notAfter` 日付。
- `tls_cert_sha256` (`text`): 帯域外検証用のアクティブ証明書または CA 証明書の SHA-256 フィンガープリント。

### エグレス許可リスト用のプレフィックスロールとタグ

ホストファイアウォールごとに IP リストを分散管理する代わりに、承認済みアウトバウンド宛先を `olivares-egress-allow` タグ付き IPAM プレフィックスとしてモデル化します。

- **ID プロバイダー（OIDC/SAML）:** 社内 IdP エンドポイント専用のプレフィックスまたは FQDN Config Context。
- **モデルプロバイダーおよび内部推論:** 承認済みアップストリーム LLM API または内部 GPU 推論 VLAN（`10.240.20.0/24`）のプレフィックス。
- **SIEM およびテレメトリコレクター:** 監査ログ転送先や Prometheus スクレイプ対象のプレフィックス。
- **パッケージおよび更新ミラー:** 署名済みパッケージリポジトリや内部エアギャップミラーのプレフィックス。

## 3. Source of Truth からファイアウォールと DNS 設定を自動生成する

デバイス、サービス、エグレスプレフィックスを NetBox または Nautobot に登録したら、手動でファイアウォールルールを編集するのではなく、GraphQL または REST API から決定論的なインフラ設定を生成します。

### GraphQL でエンクレーブのエンドポイントを取得する

NetBox と Nautobot はどちらも GraphQL エンドポイント（`/graphql/`）を提供しており、1 回のリクエストでコントロールプレーンホスト、プライマリ IP、エグレスプレフィックスを取得できます。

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

取得した JSON を構成管理パイプライン（Ansible、Terraform、または CI テンプレート）に渡し、以下を自動化します。

1. **内部 DNS レコードの公開:** `olivares_public_url` に対応する `A` / `PTR` レコードを生成し、ブラウザとパスキーが証明書と一致するホスト名を解決できるようにします。
2. **ホストおよび境界ファイアウォールルールの生成:** 許可されたユーザーサブネットからのインバウンド TCP `8443`（プロキシ経由の場合は `443`）を許可し、TCP `8444` は登録済みコレクターサブネットのみに制限し、`vlan-410-ai-control` からのアウトバウンド通信を `olivares-egress-allow` タグ付きプレフィックスのみに限定します。
3. **リバースプロキシまたは Kubernetes Gateway バックエンドの更新:** コントロールプレーンノードの入れ替え時にアップストリーム IP リストを同期します。

## 4. ゼロシークレットトークンによる読み取り専用エージェント照会を有効にする

AI コーディングエージェントや運用エージェントは、「`olivares-prod-01` はどの VLAN に属しているか」「承認済みのエグレスプレフィックスは何か」といったインフラ照会を行う必要がありますが、ネットワークを変更できる認証情報や漏洩リスクのあるトークンをサンドボックスに渡してはなりません。

**ゼロシークレットサンドボックス** パターンを適用します。

1. **NetBox または Nautobot で厳格な読み取り専用トークンを作成する:** `dcim`、`ipam`、`virtualization` に対する `view` 権限のみを持つグループにトークンを紐づけ、シークレット、ユーザー管理、書き込み操作を除外します。
2. **エージェントサンドボックスの外側にトークンを保管する:** NetBox/Nautobot トークンは、エージェント実行環境の外部にある統制されたサーバー側コネクターまたは読み取り専用 HTTP/MCP ゲートウェイのみに配置します。エージェントコンテナの環境変数やシェルには決して渡しません。
3. **Olivares AI の restrict-only ポリシーと RBAC を適用する:** インベントリ照会ツールを呼び出せるロールを RBAC で制限し、読み取り専用 HTTP メソッド（`GET` または読み取り専用 GraphQL クエリ）のみを許可し、すべての照会と実行主体を Olivares AI の構造化監査ログに記録します。

## 5. 実稼働エンクレーブと Source of Truth のドリフトを調整する

実環境と乖離した Source of Truth は信頼を失います。systemd タイマー、Kubernetes CronJob、または Nautobot Job として定期的なドリフト調整ジョブを実行し、稼働中の Olivares AI 状態と NetBox/Nautobot を突合します。

```sh
# 例: Olivares AI ホストから稼働中証明書の有効期限を取得する
olivares certificate show
openssl s_client -connect ai.example.lan:8443 -servername ai.example.lan </dev/null 2>/dev/null \
  | openssl x509 -noout -enddate -fingerprint -sha256
```

以下の 4 種類のドリフトを監視します。

- **証明書有効期限のドリフト:** 稼働中の `notAfter` 日付と NetBox/Nautobot の `tls_cert_expiry` を比較し、有効期限まで 30 日未満の場合やフィンガープリントが予期せず変化した場合にアラートを発報します。
- **ホスト稼働状態およびアドレスのドリフト:** 稼働中のホストおよび `olivares readyz` / `olivares doctor` の結果を、`olivares-control-plane` ロールの `active` デバイスと照合します。
- **未管理の待受ポート:** `vlan-410-ai-control` 内で `8443/tcp` および `8444/tcp` 以外のポートを公開しているホストを検出します。
- **エグレスプレフィックスのドリフト:** 稼働中のファイアウォールセット（`nft list ruleset` または境界 ACL エクスポート）と `olivares-egress-allow` プレフィックスの差分を取り、未登録のルールを拒否します。

## 6. Olivares AI エンクレーブにおける NetBox と Nautobot の比較

| 機能 | NetBox | Nautobot |
| --- | --- | --- |
| **基本 IPAM/DCIM モデル** | サイト、ラック、デバイス、VRF、VLAN、プレフィックス、サービスを標準で網羅。 | NetBox から派生し、柔軟なロケーション階層とネイティブなステータス・リレーションモデルを提供。 |
| **GraphQL および API 照会** | 読み取り専用 GraphQL API と包括的な REST API を備え、CI/CD や参照用途に適合。 | 保存済み GraphQL クエリとネットワーク自動化パイプライン向け REST API を標準搭載。 |
| **自動化とドリフトジョブ** | Event Rules、Webhooks、Custom Scripts による検証および外部トリガー。 | Git リポジトリ同期を備えた組み込み Jobs フレームワークで定期ドリフト調整を実行可能。 |
| **データ検証とガバナンス** | Custom Validation Rules、Custom Fields、完全な変更履歴ログ。 | Data Validation Engine アプリ、Custom Fields、高度なリレーション制約。 |
| **Olivares AI に適したケース** | データセンター DCIM で既に NetBox を標準化し、軽量な Webhook パイプラインを運用するチーム。 | 組み込みの定期 Jobs、Git 管理の Config Contexts、ネイティブな SoT 集約を重視するチーム。 |

## 検証チェックリスト

- [ ] すべての Olivares AI コントロールプレーンホストと GPU 推論ノードが、明示的な VRF、VLAN、プライマリ IP、`Device Role` 付きで登録されている。
- [ ] カスタムフィールド（`olivares_public_url`、`tls_ca_mode`、`tls_cert_expiry`、`tls_cert_sha256`）が入力され、`olivares certificate show` と一致している。
- [ ] 承認済みアウトバウンド宛先（IdP、モデルプロバイダー、SIEM、ミラー）すべてに `olivares-egress-allow` タグが付与され、ファイアウォールルール生成に反映されている。
- [ ] `OLIVARES_PUBLIC_URL` 用の内部 DNS レコードが IPAM から生成され、クライアントサブネットから正常に名前解決できる。
- [ ] エージェントのインベントリ照会が、サンドボックス外で保持された `view` 専用トークンを使用し、Olivares AI の RBAC と監査ログで保護されている。
- [ ] 定期ドリフト調整ジョブが証明書有効期限、待受ポート、エグレスファイアウォールセットを Source of Truth と照合している。

## 関連ドキュメント

- [ネットワーク上に Olivares AI をインストールする](/ja/how-to/install-on-your-network/)
- [ポートと証明書を変更する](/ja/how-to/change-port-and-certificate/)
- [セキュリティ強化](/ja/how-to/security-hardening/)
- [セルフホスティングガイド](/ja/how-to/self-hosting/)
