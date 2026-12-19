---
title: "Olivares AI 向けに AIDE、Tripwire、Samhain でホストファイル整合性監視（FIM）を強制する"
description: >-
  AIDE、Tripwire Enterprise、Samhain を用いて Olivares AI バイナリ、systemd ユニット、
  /etc/olivares/ 設定、SELinux モジュール、トラストバンドルの暗号学的 FIM を実装し、
  ホスト外署名ベースラインと SIEM ドリフト通知を構築する手順です。
---

セルフホスト型の Olivares AI では、アプリケーション層のイベントを追記専用・ハッシュ連鎖・Ed25519 署名付きの監査台帳で保護します。ホスト層の **ファイル整合性監視（FIM）** を組み合わせることで、OS 層の独立した統制を追加できます。攻撃者がエンジンの通常実行経路外から Olivares AI バイナリ、systemd サービスユニット、`/etc/olivares/` 設定ファイル、SELinux ポリシーモジュール、システムトラストバンドルを改ざんした場合でも確実に検知できます。

:::note[統合境界の明示]
Olivares AI には、AIDE、Tripwire Enterprise、Samhain 向けのネイティブプラグイン、組み込みエージェント、専用 CLI サブコマンドは **含まれていません**。ホスト FIM は OS 層で Olivares AI と並行稼働し、[リリースの検証](/ja/how-to/verify-a-release/) および [デプロイの強化](/ja/how-to/security-hardening/) を補完します。
:::

## 1. 監視対象と除外対象の定義

Olivares AI ホストで有効な FIM を運用するには、変更管理下のアーティファクトと高頻度更新パスを明確に分離する必要があります。アクティブなワークスペースや可変データベースファイルを監視すると大量の誤検知が発生し、実際の改ざんが埋もれてしまいます。

| ホストパス | 推奨 FIM ポリシー | 理由 |
|---|---|---|
| `/usr/bin/olivares` または `/usr/local/bin/olivares` | 厳格な暗号学的ハッシュ（`SHA-256`/`SHA-512`）、権限、所有者、グループ、inode、SELinux コンテキスト、xattrs | 計画アップグレード間での不正なバイナリ差し替えを検知します。 |
| `/etc/systemd/system/olivares*.service`、`/usr/lib/systemd/system/olivares*.service` および drop-in ディレクトリ | 厳格なハッシュ、権限、所有者、SELinux コンテキスト | `ExecStart`、環境変数ファイル、サンドボックス設定の密かな改変を防ぎます。 |
| `/etc/olivares/`（`/etc/olivares/olivares.env` を含む） | 厳格なハッシュ、権限（`0600`/`0640`）、所有者、SELinux コンテキスト | TLS 設定、DB DSN、バインドアドレス、ガバナンス設定を保護します。 |
| `/var/lib/selinux/targeted/active/modules/` および `/usr/share/selinux/packages/` | 厳格なハッシュ、権限、所有者、SELinux コンテキスト | SELinux ポリシーの不正な緩和や非制限遷移ルールの追加を検知します。 |
| `/etc/pki/ca-trust/source/anchors/`、`/usr/local/share/ca-certificates/`、`/etc/ssl/certs/` | 厳格なハッシュ、権限、所有者 | モデル API 通信やコレクター mTLS を狙う不正 CA 注入を検知します。 |
| `/var/lib/olivares/tls.crt` および静的なコレクター CA ファイル | 厳格なハッシュ、権限、所有者（計画ローテーション時にベースライン更新） | 揮発的な DB 状態を監視せずに静的 TLS 証明書を保護します。 |
| アクティブなワークスペースディレクトリ、`/var/lib/olivares/` 配下の可変 DB/WAL/SHM ファイル、`/var/lib/olivares/backups/`、`/var/log/olivares/` | 暗号学的 FIM から **除外** | 正常な高頻度書き込みによるアラート過多を防ぎ、OS 権限・SELinux・[バックアップ](/ja/how-to/backup-and-restore/) で保護します。 |

## 2. 選択肢 A: AIDE（Advanced Intrusion Detection Environment）

AIDE は、商用エージェントを導入せずパッケージ管理された軽量な暗号学的検証を行いたい RHEL、Rocky Linux、Debian、Ubuntu 上の Olivares AI ホストに適しています。

### 対象を絞った AIDE ルールの設定

`/etc/aide/aide.conf.d/90-olivares-ai.conf`（RHEL 系では `/etc/aide.conf` から読み込み）を作成し、非推奨の `MD5` を避けた厳格ルールとアクティブワークスペースの明示的除外を定義します。

```text
# /etc/aide/aide.conf.d/90-olivares-ai.conf
# Olivares AI ホストアーティファクト向けの厳格な暗号・メタデータルール
OLIVARES_STRICT = p+i+n+u+g+s+b+m+c+sha256+sha512+selinux+xattrs

# バイナリと systemd ユニット
/usr/bin/olivares$ OLIVARES_STRICT
/usr/local/bin/olivares$ OLIVARES_STRICT
/etc/systemd/system/olivares.* OLIVARES_STRICT
/usr/lib/systemd/system/olivares.* OLIVARES_STRICT

# 設定ファイルおよび環境ファイル
/etc/olivares OLIVARES_STRICT

# SELinux ポリシーモジュールおよびシステムトラストバンドル
/var/lib/selinux/targeted/active/modules OLIVARES_STRICT
/usr/share/selinux/packages OLIVARES_STRICT
/etc/pki/ca-trust/source/anchors OLIVARES_STRICT
/usr/local/share/ca-certificates OLIVARES_STRICT

# 静的 TLS 証明書（計画ローテーション時に再ベースライン）
/var/lib/olivares/tls\.crt$ OLIVARES_STRICT

# 高頻度更新のランタイム状態、バックアップ、ログ、アクティブワークスペースを除外
!/var/lib/olivares/backups
!/var/lib/olivares/.*\.(db|db-wal|db-shm|sqlite|sqlite-wal|sqlite-shm)$
!/var/log/olivares
!/srv/olivares-workspaces
```

### ベースラインの初期化・署名・ホスト外保管

監視対象ホスト上に未署名の AIDE データベースのみを保管しないでください。オフラインまたは KMS 管理の GPG 鍵でベースラインに署名し、データベース本体と分離署名をホスト外の不変ストレージ（Object Lock 付き S3 バケットや読み取り専用検証サーバーなど）へ保管します。

```bash
# 1. Olivares AI リリース検証直後にベースラインを作成
sudo aide --config=/etc/aide/aide.conf --init
sudo mv /var/lib/aide/aide.db.new.gz /var/lib/aide/aide.db.gz
sudo chmod 0600 /var/lib/aide/aide.db.gz

# 2. ホスト外で署名（署名ワークステーションまたは HSM/KMS パイプラインへ転送）
gpg --armor --detach-sign --output aide.db.gz.asc /var/lib/aide/aide.db.gz

# 3. aide.db.gz と aide.db.gz.asc の両方を不変のホスト外ストレージへアーカイブ
```

### 定期検証と SIEM へのドリフト通知

systemd タイマー（`olivares-aide-check.timer`）から、`aide --check` 実行前に固定公開鍵で分離署名を検証するサービスを実行します。終了コードが非ゼロ（`1`-`7` は追加・削除・変更を示します）の場合に構造化 syslog（`logger -t olivares-fim -p authpriv.alert`）を出力し、Olivares AI 自体の監査エクスポート（Splunk への監査転送（Olivares AI Business） または SIEM へのプッシュ（Olivares AI Business））と合わせて SIEM へ転送します。

## 3. 選択肢 B: Tripwire Enterprise

**Tripwire Enterprise** を標準採用している規制環境では、Tripwire Enterprise Console 上にベースラインを集約することで各 Olivares AI ホストでのローカル署名 DB 管理を不要にできます。

1. **Olivares AI ルールグループを作成する。** `/usr/bin/olivares`（または `/usr/local/bin/olivares`）、`/etc/systemd/system/olivares*`、`/usr/lib/systemd/system/olivares*`、`/etc/olivares/`、`/var/lib/selinux/targeted/active/modules/`、システム CA ストアに対し SHA-256 ハッシュ・権限・所有者・SELinux コンテキスト監視を設定します。
2. **明示的な除外を適用する。** アクティブワークスペース、`/var/lib/olivares/backups/`、SQLite/WAL ファイルを除外し、通常運用時のノイズをゼロにします。
3. **権威あるベースラインをホスト外で維持する。** エージェントは相互認証 TLS で中央コンソールへハッシュを送信するため、ホスト侵害時でもベースラインの信頼性を保てます。
4. **変更承認と SIEM 通知を連携する。** 承認済み変更チケットを計画アップグレードと紐付け、未承認の高深刻度変更を syslog/CEF で SIEM へ即時通知します。

## 4. 選択肢 C: Samhain（クライアント・サーバーモード）

**Samhain** は、クライアント・サーバー型レポート（`yule`）、署名済み設定、ステルス機能を備えた軽量 Linux FIM デーモンです。

### `/etc/samhainrc` の設定例

```ini
# /etc/samhainrc（Olivares AI ホスト向け抜粋）
[ReadOnly]
file = /usr/bin/olivares
file = /usr/local/bin/olivares
dir  = 2/etc/olivares
dir  = 2/etc/systemd/system
dir  = 2/usr/lib/systemd/system
dir  = 3/var/lib/selinux/targeted/active/modules
dir  = 2/etc/pki/ca-trust/source/anchors
dir  = 2/usr/local/share/ca-certificates

[IgnoreAll]
dir  = -1/var/lib/olivares/backups
dir  = -1/srv/olivares-workspaces
dir  = -1/var/log/olivares

[Misc]
Daemon = yes
SetCheckSum = SHA256
SetLoopTime = 3600

[Log]
SyslogSeverity = err
ExportSeverity = err
```

### 中央 `yule` サーバーと署名データベースの運用

本番環境では Samhain を **クライアント・サーバーモード** で構成し、中央の `yule` サーバーが GPG 署名済みの設定とベースライン DB を保持して認証済みドリフト報告を受信します。`yule` のアラートを syslog/CEF で SIEM へ転送し、Olivares AI のホスト外監査台帳と相関分析します。

## 5. 計画アップグレード時の変更管理ワークフロー

計画アップグレードや証明書ローテーションでは監視対象ファイルが正当に更新されます。次の手順を標準化してください。

1. **先にリリースを検証する。** インストール前にチェックサム、署名、来歴を確認します（[ダウンロードの検証](/ja/how-to/verify-a-release/)）。
2. **管理されたメンテナンス枠で適用する。** [アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/) または [パッケージからのインストール](/ja/how-to/install-from-packages/) に従います。
3. **FIM 差分を確認する。** アップグレード直後に検証を実行し、想定したバイナリ・ユニット・SELinux モジュールのみが変更されたことを確認します。
4. **ベースラインを再生成してホスト外で再署名する。** 新しい FIM DB を生成・署名し（または Tripwire/Samhain `yule` で承認昇格）、以前の署名済みベースラインもフォレンジック比較用に不変ストレージへ保持します。

## 6. 検証チェックリスト

- [ ] 制御下のテスト変更（例：`/etc/olivares/` 内のテストファイル編集）が 1 検証間隔以内に SIEM でドリフトアラートとして検知される。
- [ ] アクティブワークスペースおよび `/var/lib/olivares/backups/` でのファイル作成・更新・削除が FIM アラートを **0 件** しか発生させない。
- [ ] ローカルの AIDE/Samhain データベースを未署名のまま変更すると、スキャン前の署名検証が失敗する。
- [ ] ホスト外の不変ストレージに現在の署名済みベースラインと少なくとも 1 世代前のベースラインが保管されている。
- [ ] FIM ポリシー更新に用いるホスト管理アクセス自体が公開 SSH なしで構成されている。

## 7. トラブルシューティング

| 症状 | 考えられる原因 | 対処法 |
|---|---|---|
| `/var/lib/olivares/` やワークスペース配下で毎時数百件のアラートが発生する | 可変 SQLite/WAL ファイル、バックアップ、アクティブワークスペースが再帰ルールに含まれている | AIDE の `!`、Samhain の `[IgnoreAll]`、Tripwire の除外ルールでワークスペース・バックアップ・`*.db-wal`/`*.db-shm` を明示的に除外します。 |
| OS パッチ適用や Olivares AI アップグレード直後に予期しないドリフト通知が出る | 変更枠内で FIM ベースラインが更新されていない | パッケージ検証（`rpm -V` / `debsums`）とリリースチェックサムで変更ファイルを照合した後、ベースラインを再生成・再署名します。 |
| AIDE が `selinux` または `xattrs` 属性エラーを報告する | AIDE バイナリが SELinux/xattr 無効でビルドされている、またはファイルシステムが非対応 | `aide --version` で `WITH_SELINUX` と `WITH_XATTR` を確認し、SELinux 非搭載ディストリビューションでのみ該当属性を外します。 |
| スキャン前にローカル AIDE/Samhain ベースラインの署名検証が失敗する | ローカル DB の破損、改ざん、または未署名更新 | ホスト外の不変ストレージから既知の正常な署名済みベースラインを取得してハッシュを比較し、改ざんの有無を調査します。 |
| ローカルではドリフトを検知したが SIEM にアラートが届かない | syslog facility 不一致、SELinux による転送ブロック、または UDP syslog の欠落 | TLS syslog または構造化ファイル監視転送に切り替え、制御下のカナリア変更で SIEM 取り込みを確認します。 |

## 関連ドキュメント

- [デプロイの強化](/ja/how-to/security-hardening/): Olivares AI の基本セキュリティ構成。
- [ダウンロードの検証](/ja/how-to/verify-a-release/): インストール・アップグレード前の暗号学的検証。
- [アップグレードとロールバック](/ja/how-to/upgrade-and-rollback/): FIM 再ベースライン前の計画メンテナンス手順。
- Splunk への監査転送（Olivares AI Business） および SIEM へのプッシュ（Olivares AI Business）: アプリケーション監査ログとホスト FIM アラートの相関。
- [セキュリティモデル](/ja/explanation/security/security-model/) および [脅威モデル](/ja/explanation/security/threat-model/): 信頼境界とホスト侵害前提。
