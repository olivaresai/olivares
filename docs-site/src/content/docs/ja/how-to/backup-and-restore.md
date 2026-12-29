---
title: "バックアップとリストア"
description: >-
  olivares dr による、暗号化され台帳の連続性が保証されたバックアップ。SQLite と Postgres
  のためのスケジュール化されたバンドル、チェーンを検証するリストア、本番に触れずに実行できる
  ドリル —— そして、あなたの証跡が生き残るかどうかを決める二つの鍵。
---

Olivares AI のバックアップは、多くのものより難しい仕事を担います。すなわち、
その**改ざん検知可能な台帳が証明可能なほど無傷な状態**で戻ってこなければなりません。
`olivares dr` はこの要件を中心に構築されています —— すべてのバンドルはテナントごとの
チェーンの先端を記録し、リストアは**復元された台帳が連続性安全でない場合に非ゼロで失敗**します。
`dr drill` はスクラッチディレクトリ上の合成台帳で、バックアップからリストアまでの台帳連続性を確認し、測定した RTO を表示します。`--scratch-dsn` を指定すると、同じ往復を使い捨てのデータベース上の PostgreSQL に対しても実行し、その RTO を SQLite の RTO の隣に表示します。権限、鍵の保管、リストア時点より後の作用は確認せず、本番のデータディレクトリには触れません。

バンドルは**あなたが提供する KEK** —— Argon2id 由来のパスフレーズ（`--passphrase-file`）か、
KMS からの生の 32 バイト鍵（`--kek-key-file`）—— の下で暗号化されます。ちょうど一つが必須です。
監査署名鍵とカタログ署名鍵は、バンドル内に**封緘されて**移動します。

**登録済みの DR 復元制御は PostgreSQL 15、16、17、18 をサポートします**（15.19、16.15、17.11、18.6 で測定）。その他のメジャーバージョンは `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)` というエラーで拒否されます。`<major>` は検出されたサーバーのメジャーバージョンです。制御が修復されることはありません。既存環境を新しいメジャーバージョンにアップグレードした後、そのバージョンのカタログと権限に合致しない制御は拒否されます。

サーバーのライセンスも、それを検証する信頼ドキュメントとともにバンドル内に封印されて移動します。作成したサーバーにリストアすると、ライセンスは戻り、そのまま機能します。そのサーバーが現在保持しているライセンスは保持されます。サーバーはマシン ID（`/etc/machine-id`）で識別されます。同じマシン ID のまま複製した仮想マシンは同じサーバーとみなされ、ライセンスが戻ります。そのため複製にリストアする前に、独自の ID を与えてください（`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`）。ライセンスは一度に 1 台のサーバーでのみ有効で、移動するのはライセンスサービスです。そのため別のサーバーにリストアしたバンドルが持ち込むのは信頼ドキュメントだけです。リストアは開始前と最終行で、サーバーが有効なライセンスなしで戻ることを伝え、そこで有効化するコマンド（`sudo olivares activate --transfer`、ライセンスファイルの場合は `sudo olivares license install <file>`）を示します。1.0.0<!-- release-fixed --> と 1.0.1<!-- release-fixed --> で作成されたバンドルにはライセンスが含まれず、有償エディションではリストアがその旨を伝えます。デプロイメントが `OLIVARES_LICENSE_PATH` または `OLIVARES_LICENSE` で与えるライセンスはデプロイメントのものとして残り、バックアップは含めないものの一つとしてそれを挙げます。

## バックアップに含まれるものと含まれないもの

データディレクトリのすべてのエントリには規則があり、バンドルは含めるか、明示した理由で除外するかのいずれかを行います。

- **含まれるもの:** メインストア（SQLite は `VACUUM INTO`、PostgreSQL は `pg_dump`）と、データディレクトリ内で宣言されたすべてのモジュールストア（Olivares AI Engineer / Business の `session-cockpit` を含む。SQLite では `VACUUM INTO` でスナップショット取得、PostgreSQL ではデータベースダンプが行を保持し `session-cockpit` がノード鍵と証明書を保持）。署名鍵・シーラー鍵、ローカル通信キーリング、`execution-environment-id`、データディレクトリ内の TLS ファイル、ACME 更新ファイル（`acme.json`、`acme-account.key`、`acme-credential-namespace`）、SFTP ホスト鍵（`sftp-host-key`）、オフライン有効化監査ジャーナル（`enterprise-activation.audit.jsonl`、`enterprise-activation.audit.draining.jsonl`）、強制ダウングレード監査ログ（`upgrade-audit.log`）、ライセンス保管情報。データツリー（`profile-homes`、`tool-logins`、`tools`、`tools.jobs`、`session-skill-homes`、`accounts`、`gitpublish`、`skills`、`enterprise-activation.d`、`session-checkpoints`、`outside-stores`、`session-cockpit`）および `backup: false` 以外の登録済みフォルダー。
- **規則により除外されるもの（`not_included` に記載）:** メッセージ添付ファイル（`session-attachments`）、未コミットの変更を含むセッション Git ワークツリー（`session-worktrees`）、ターミナル出力履歴（`terminal-history`）、ライセンス紐付けディレクトリ `connect/`（同一ホストでは識別ファイルがライセンス保管経由で運ばれ、ホスト固有ロックは残ります。別ホストでは再有効化で紐付けてください）、登録済みフォルダーを指定しないセッションの作業フォルダー（`session-workspaces` および Engineer / Business の `local-node-workspaces` — 残したい作業は登録済みフォルダーで行うか、バックアップと別にコピーしてください）、一時・実行時・ロック・ログ（`olivares.log`）・ホストメトリクスファイル、ダウンロード済みモデル（`ollama`、`model-servers`）、`backups/` と `dr-recovery.key`、消去トゥームストーン（`erasure-tombstones.jsonl`、`erasure-tombstone.key` — ホスト外には出ません）、マウントポイントのシステム項目（`lost+found`、クォータファイル、`.snapshots`、`.snapshot`、`.zfs`）。
- **シンボリックリンク:** 登録後にパスまたは親ディレクトリがシンボリックリンクになった登録済みフォルダーは拒否され `not_included` に記載されます（実パスで再登録するかバインドマウントを使用してください）。データディレクトリ直下のサブツリー（`profile-homes`、`session-cockpit` など）がシンボリックリンクの場合、バックアップ時にリンク先をたどり、復元時には実ディレクトリとして書き戻します（ツリー内のシンボリックリンクはリンクのまま保持）。通常の鍵・状態ファイル（`*.key`、TLS、ACME、`sftp-host-key`、`upgrade-audit.log`）は `O_NOFOLLOW` で開くため、シンボリックリンクのファイルはコピーされず `not_included` に記載されます。
- **未知のファイルまたはフォルダー（CLI 終了コード `7`、API `failed`）:** 最上位のすべてのファイルとフォルダーを個別に判定します（ワイルドカードで無言スキップすることはありません）。サーバーのどのバージョンも宣言していない項目がある場合、CLI と API のいずれもそれを除いたバンドルを書き出して保持し、各パスを `not_included`（種別 `unknown`）に記録します。`olivares dr backup`、`dr verify`、`dr drill --from` は終了コード `7` で終了し、コンソールおよびスケジュール実行・検証は `failure_reason: "unknown_content"` と除外パス付きで `failed` になります。管理者自身のファイルは外へ移すか、最上位の名前をカンマ区切りで `OLIVARES_DR_LEAVE_OUT` に指定すると除外として記録され `0` で終了します。サーバーが管理する名前はこの変数では除外されません。登録済みフォルダーとそれ以外の項目の両方を含むフォルダーも同じ方法で判定され、理由にはそれ以外の項目の名前が示されます。
- **1.0.0<!-- release-fixed --> から 1.0.5<!-- release-fixed --> のバンドル:** そのままリストアできます。これらのバンドルには `edition` が記録されないため、Engineer / Business で `session-cockpit` が含まれない場合は SQLite・PostgreSQL（ノード鍵と証明書）の双方について書き込み前に警告します。新しいバンドルは `edition` を記録するため、Community のバンドルを Business に復元しても誤警告は出ません。1.0.0<!-- release-fixed --> から 1.0.5<!-- release-fixed --> のバンドルには `acme.json`、`acme-account.key`、`acme-credential-namespace`、`sftp-host-key`、`upgrade-audit.log`、`session-cockpit` が含まれないため、1.0.5<!-- release-fixed --> ではバックアップごとにコピーを保管し、`dr restore` 後・初回起動前に `/var/lib/olivares/` へ戻してください（ファイルはモード `0600`、所有者 `olivares:olivares`、SELinux 環境では `restorecon` を実行）。`dr restore`、`dr verify`、およびコンソールからの復元のメモは、これらのファイルを 1 つの警告で示します。ただし `session-cockpit` については、Olivares AI Engineer と Olivares AI Business で別の警告が出ます。独自の ACME ファイルを持つサーバーへの復元では、バンドルに置き換えるファイルがないため、それらはそのまま残ります。

## バックアップ

エンジンの稼働中、`olivares dr backup` はエンジン経由でバックアップを監査台帳に記録します。バックアップを実行するアカウントと同じアカウントで CLI に一度サインインするか（`sudo` は `root` として実行されるため、自分の非 root アカウントでのサインインでは足りません）、`--token-file <file>`（または `OLIVARES_TOKEN`）を渡します。

```bash
sudo olivares login
```

スーパー管理者アカウントでサインインするか、スーパー管理者のトークン（`olivares tokens issue --superadmin`）を使用してください。バックアップの台帳エントリはサーバー全体のものなので、組織のトークンはロールにかかわらず、バックアップの開始前に拒否されます。

**SQLite**（シングルノード）—— `serve` の実行中でも安全です（スナップショットは
`VACUUM INTO` を使用し、WAL が並行読み取りを許可します）。

パッケージでインストールした場合、データディレクトリとその鍵はサービスアカウント `olivares` の所有です。後述の復元と同じように、バックアップも `sudo` で実行し、存在するディレクトリに書き込みます。root 所有で、他のユーザーには閉じたディレクトリを一度だけ作成します。

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

出力ディレクトリがない場合、コマンドはそのディレクトリ名を示して知らせます。データディレクトリのファイルが読めない場合は、そのファイル名を示して `sudo` を求めます。

**Postgres** —— 同じコマンドで駆動される一貫した `pg_dump --format=custom`
（下記）、または `--snapshot-file` で事前に作成した
ダンプを渡すこともできます。ダンプを直接実行する場合は **`--admin-dsn` が必須です**。
`pg_dump` は `row_security=off` を維持するため、アプリケーションロールでは
`FORCE ROW LEVEL SECURITY` が設定されたテーブルに対して**中断**します。したがって
コマンドは何も生成しないまま終わるのではなく、最初の時点で拒否します。
ほぼゼロの RPO を実現するには、`--pitr-ref` が鍵+マニフェストの
コンパニオンバンドルを生成し、これがあなたの WAL アーカイブ PITR セットアップ
（`deploy/postgres/backup/pitr-setup.md`）と組み合わさります。ラッパースクリプト
`deploy/postgres/backup/pg-dump.sh` / `pg-restore.sh` は同じフローをパッケージ化します。

postgres-prod のインストールでは（`sudo olivares login` の後、またはエンジン稼働中に `--token-file <file>` を指定して）、`olivares setup` がサービス用に
`/etc/olivares/secrets` に書き込んだ接続を使い、root で実行します。

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

`--owner-dsn` は、postgres-prod がアプリケーションロールと分けている所有者ロール
です。バックアップはこのロールでスキーマの確認を行い、指定がなければ拒否します。
省略するのは単一ロールのデータベースの場合だけです。

知っておく価値のある二つの正直さのスイッチ:

- バックアップは、バックアップ時に**検証されない台帳のキャプチャを拒否します** ——
  `--allow-unverified` は存在し、ログに記録され、推奨されません。
- **事前に作成した**スナップショット（`--snapshot-file`/`--pitr-ref`）を
  `--admin-dsn` なしで使う場合、バックアップは
  キャプチャされたテナント集合が RLS により制限され**不完全**である可能性を警告します ——
  ダンプ自体は正しく、admin ロールを必要とするのはマニフェストのテナント横断インベントリです。
  （`pg_dump` を*直接*実行するのは別のケースで、上記のとおり最初の時点で拒否されます。）

**スケジューリング:** すべてのインストール環境は初回起動時から自動的にバックアップを行います。保存済みのスケジュールがない場合、エンジンは毎日 02:00 UTC のバックアップ（30 日間保持）、毎週日曜 03:00 UTC のリストアテスト、および 24 時間の RPO 目標を保存します。バンドルはデータディレクトリ内の `backups/` に書き出され、`OLIVARES_DR_PASSPHRASE_FILE` で独自のパスフレーズファイルを指定しない限り、同じ場所に生成される鍵 `dr-recovery.key` で封印されます。スケジュールの変更や無効化はコンソールの「バックアップ」ページで行えます。空にした場合を含め、保存済みのスケジュールがアップグレードで上書きされることはありません。このスケジュールが初めて保存される時点で `backups/` に既存のバンドルがある環境では、それらはすべて保持され、保持期間の設定を行うまで自動削除は有効になりません。バンドルは稼働データと空き容量を共有するため、大規模な環境ではディスク残量に注意してください。`olivares dr status` はスケジュール、直近のバックアップとリストアテストを表示し、すべてのコピーがデータディスク上にある場合はその旨を通知します。

```bash
olivares dr status
```

`olivares dr status` は稼働中のエンジンと通信するため、保存済みのサインイン情報（スクリプトでは `--server` / `OLIVARES_SERVER_URL`）を使用します。サーバー上では `olivares login` で一度サインインするか（[サーバー上の CLI](/ja/how-to/install-from-packages/) を参照）、サインインせずにサービスアカウントとして実行します。

```bash
sudo -u olivares olivares dr status
```

これらのコピーと鍵はデータと同じディスクを共有しているため、ディスク障害時には 3 つすべてが失われます。「バックアップ」ページでオフサイト保存先を追加するか（または `olivares dr push` でバンドルを転送し）、リカバリ鍵をホスト外に保管してください。スケジュール作成されたバンドルを手動で検証する場合は、`olivares dr verify` に `--passphrase-file /var/lib/olivares/dr-recovery.key` を渡します。
この鍵やバンドルを誰かに読まれた可能性がある場合は、[サーバーの鍵を交換してください](/ja/how-to/replace-the-keys-of-a-server/)。

独自の実行間隔や保存先を使う場合、Compose スタックは
[バックアッププロファイル](/ja/tutorials/getting-started/docker-compose/#3-暗号化された-dr-バックアップbackup-プロファイル)を、
Helm チャートは
[CronJob](/ja/tutorials/getting-started/kubernetes/#4-スケジュールされた暗号化バックアップ)を
提供します。ベアメタルでは、上記のコマンドを cron で実行します。表の数値は目標です。
cron のティアでは、RPO の目標は cron の間隔です。`dr drill` は合成台帳で RTO
（リストア、起動、検証）を測定します。SQLite では常に、PostgreSQL では `--scratch-dsn` を指定したときに測定します。RPO は測定しません。
測定された RTO の値は、イベント数と測定を行ったホストとともに `docs/DR-RUNBOOK.md` にあります。
それらはこの表の目標ではありません。

| ティア | メカニズム | 目標 RPO | 目標 RTO |
|---|---|---|---|
| SQLite | cron での `dr backup` | cron の間隔 | < 15 min |
| Postgres logical | cron での `pg-dump.sh` | cron の間隔 | < 30 min |
| Postgres PITR | ベースバックアップ + WAL アーカイブ | ≈ 秒単位 | < 30 min |

バンドルを**オフサイトに**ミラーリングし、KEK を**バンドルとは別に**保管してください
（3-2-1）。同一ホスト上のバックアップはディザスタリカバリではなく、パスフレーズと一緒に
移動するバンドルは、意味のあるいかなる意味でも暗号化されていません。

## ドリル —— 必要になる前に

`dr verify` は、**データディレクトリに触れずに**バンドルを確認します。SQLite では
スクラッチディレクトリへリストアして台帳の連続性を検証し、その確認に失敗すると非ゼロで
終了します。Postgres では `--scratch-dsn` でスクラッチサーバーを指定します。そのサーバー上に、
独自のロールを持つ使い捨てのデータベースを作成してバンドルをリストアし、台帳を検証したうえで、
データベースとロールの両方を削除します。確認は次のコマンドで実行します:

```bash
sudo olivares dr verify --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file>

# Postgres: a superuser maintenance DSN of the server (the role olivares setup uses)
sudo olivares dr verify --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file> \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

DSN は `file:` または `env:` の参照で指定し、インラインの認証情報は使いません。`--scratch-dsn` を指定しない場合、Postgres バンドルはダイジェストと鍵の復号のみが確認され、出力には台帳がリストアされていないことが示されます。

`dr inspect --in <bundle>` はマニフェストを表示します（KEK 不要、秘密情報は表示されません）
—— どのエンジンか、どのテナントか、どのチェーンの先端か。バックアップと同じ頻度でドリルを
実行してください。検証されていないバックアップは管理策ではなく、希望にすぎません。

## リストア

まず同じリリースをそのマシンにインストールします（パッケージから、または
Olivares AI Server として）。パッケージはインストール直後にサービスを起動するため、
マシンにはすでに新しい空のサーバーがあります。リストアはそれを置き換えます。そのためには
`--force` と、誰がなぜリストアするのかの宣言（`--operator` と `--reason`）が必要で、
宣言は復元された台帳に記録されます。ファイルを置き換えている間はエンジンを動かしては
いけません。停止し、リストアし、それから起動してください。データディレクトリに対して
エンジンが応答している間、リストアは実行を拒否し、何も変更しません。

**SQLite:**

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

**PostgreSQL:** まず、バックアップと一緒に保管した監査鍵（最初のマシンの
`/etc/olivares/pki/audit-ed25519.pem`）を、このマシンの同じパスに置きます。
新しいサーバー向けにインストールガイドが行うように新しい鍵を作ってはいけません。

```bash
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo install -m 0640 -g olivares <kept-audit-key> /etc/olivares/pki/audit-ed25519.pem
```

バンドルはこの鍵を名指ししますが、鍵そのものは含みません。別の鍵では復元は拒否
され、何も変更されません。次に最初のマシンと同様に、postgres-prod プロファイルで
`sudo olivares setup` を実行し、このマシンにデータベース、ロール、その接続
ファイルを用意します。監査署名鍵を尋ねられたら、このファイルを指定します。
そのうえで同じ手順に、それらの接続とデータベースのスーパーユーザーの接続を
渡します。

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:<dba-dsn-file> \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

`--superuser-dsn` には、root だけが読めるファイルを指定します。中身は
Olivares AI のデータベースそのものへの PostgreSQL スーパーユーザー接続で、setup
が尋ねたスーパーユーザー接続の末尾を `/postgres` から `/olivares` に変えたもの
です。リストアはこれを、setup がインストールしたテナントインベントリを復元する
ためだけに使います。これは Olivares AI のロールでは作り直せません。リストアの
検証が終わったらファイルを削除してください。単一ロールのデータベースでは
`--owner-dsn` を省略します。

PostgreSQL 15、16、17、18 では、リストアの前にサーバーの `postgresql.conf` で
`max_locks_per_transaction = 256` を設定し、PostgreSQL を再起動してください。
新しいサーバーのデータを置き換えると、すべてのテーブルを 1 つのトランザクションで
削除して作り直すため、既定のロックテーブルでは足りません。設定しないと、リストアは
全体として失敗し、何も変更せず、その設定名を示します。このファイルの場所は、データベース
サーバーで PostgreSQL のスーパーユーザーとして `SHOW config_file` を実行するとわかります。
パッケージで入れた PostgreSQL では `sudo -u postgres psql -c 'SHOW config_file'` です。

リストアは何かを書き込む前に、データディレクトリの外と書き込み先の各ファイルシステムで必要なものを確認します。登録済みの各フォルダーを作成して書き込めること、SELinux では各フォルダーにラベルを付けるルールがあること、各ファイルシステムにそこへ書き込むものすべての空きがあること（ストア、フォルダー、データディレクトリのファイルが同じファイルシステムにある場合は合計し、リストアを実行するアカウントが使える空き容量と inode を数えます。root で実行する場合は、ファイルシステムが root 用に予約しているブロックも含みます）、そしてシステムが宣言したマウントポイントのうち何もマウントされていないものの下にデータディレクトリやフォルダーがないことです。`/etc/fstab` の行は、`noauto` がない限りそのマウントポイントを宣言します。systemd のマウントユニットは、有効でマスクされていない場合に宣言します。何かが足りない場合は終了コード 5 で停止し、足りないものと実行すべきコマンドを示し、データディレクトリは元のままです。何もマウントされていないマウントポイントについては、次の順にすべての対処方法を示します。マウントするコマンド、フォルダーを別の場所にリストアする `--files-root <directory>`、下にあるディスクに書き込む `--force`（その場合、該当するパスごとに警告を 1 行表示します。ディスクをマウントすると、それらのファイルは隠れます）、そしてもう存在しないディスクについては、それを宣言している `/etc/fstab` の行またはユニットです。リストアの書き込み中に別のプログラムがディスクを埋めた場合、SQLite のリストアは見つけたときの状態に戻し、そのことを示します。`*.pre-restore-*` のコピーは元の名前に戻り、書き込んだものは削除され、フォルダー内で置き換えたファイルも戻ります。

バンドルとそのパスフレーズは root のものなので、リストアは root で実行します。
サービスは自身のアカウント `olivares` で動き、データディレクトリの所有者もこの
アカウントです。リストアがそこに書き込むファイルはすべて、エンジンが与えるのと同じ
モードでこのアカウントに引き渡されるため、サービスはそれ以上何もしなくても復元された
ファイルで起動します。以前から root が所有していたものは、その所有者のままです。
`--force` を使うと、以前のストアと鍵は復元されたものの隣に `*.pre-restore-*` として
残ります。確認が済んだら削除してください。

データディレクトリの外にある登録済みフォルダーでは、最初のサーバーで `olivares` のもの
だったファイルが、このサーバーでの番号にかかわらず、このサーバーの `olivares` に渡されます。
`olivares` を指定していた ACL エントリーも同じです。リストアは、変更したファイルとフォルダーの
数と例を 1 つ表示します。ほかのアカウントのファイルは番号を保ちます。その番号がこのサーバーの
`olivares` の番号と同じ場合は、リストアの最後の行がそのことを警告し、該当するファイルを
最大 5 つ示します。だれのファイルかを確認してください。

以前のバージョンで実行したリストアはこれを行いません。これらのフォルダーのファイルは、
最初のサーバーでの所有者番号とグループ番号を保ちます。このサーバーの `olivares` の番号が違うと、
サービスはそのフォルダーを開けず、開く権限がないと応答します。以前のバージョンは
`workspace root is not a directory on this node` と応答します。
これは、最初のサーバーを 1.0.0<!-- release-fixed --> または 1.0.1<!-- release-fixed --> で、この
サーバーをそれより後のバージョンでインストールした場合や、ほかの理由でアカウントの番号が
変わった場合に起こります。リストアの後に、ご自身のフォルダーのパスで番号を比べてください。

```bash
sudo stat -c '%u:%g %n' /var/lib/olivares
sudo stat -c '%u:%g %n' /srv/larkspur/platform-api
```

2 行目が 1 行目の番号ではなく、最初のサーバーでの `olivares` の番号を示す場合は、サービスを
起動する前に、該当するフォルダーごとに 1 回、それらのファイルをこのサーバーのアカウントに
渡してください。ここでは古い番号は 999 と 989 です。

```bash
sudo find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
sudo find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
```

変わるのはこの 2 つの番号を持つものだけです。ほかの人のファイルは所有者を保ち、シンボリック
リンクはリンク自体が変わってリンク先のファイルは変わらず、フォルダー内にマウントされた
ファイルシステムの中身には触れません。Olivares AI はこれらのフォルダーに ACL エントリーを追加しません。
ご自身でアカウントに与えたエントリーがある場合は、元の権限のまま置き換えてください：
`sudo setfacl -x u:999 -m u:olivares:rw <file>`。

リストアのシーケンスは意図的なものです。まず署名鍵（上書きに対してフェイルクローズ ——
`--force` が明示的なオーバーライドです）、次にストアのスナップショット、そして
**復元されたストアを起動して台帳の連続性を証明し**、チェーンが安全でない場合は非ゼロで
終了します。いかなるリストア後も、**オフボックス**のチェックポイントピンに対して再検証して
ください —— 復元された古いスナップショットは、単純なウォークは通過しても、オフボックスの
比較では失敗することがあります
（[トラブルシューティング § 台帳](/ja/how-to/troubleshooting/#ledger-が検証に失敗する)）。

Postgres では、既に estate を持つデータベースへのリストアは、それを宣言しない限り拒否されます。宣言するには `--operator` と `--reason`（復元された台帳に記録されます）と `--force` を指定します。その後、バックアップのオブジェクトが単一のトランザクションでデータベースの既存オブジェクトを置き換えるため、古い estate は全体が置き換えられるか、まったく置き換えられないかのどちらかになります。何かに触れる前に、データベースの `pg_dump` を（ここでは必須の `--admin-dsn` 経由で）保存します。これは以前の署名鍵の隣に置かれ、署名鍵は `*.pre-restore-*` として残ります。確認が済んだら、それらを削除してください。

## コンテナーで

[`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) のとおり `docker run` で起動したサーバーは、データを `olivares-data` ボリュームに
保持し、イメージ自身のユーザー（UID 65532）で動作します。同じイメージの使い捨てコンテナーを
そのボリュームで実行してバックアップとリストアを行い、すべてのファイルがそのユーザーとして
書き込まれるようにします。パスフレーズとバンドルは、そのユーザーが所有するホストの
ディレクトリに置きます。

サーバーで一度だけ:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

サーバーを動かしたまま、バックアップして検証します:

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

`/srv/olivares-backups/olivares-dr.drbundle` をサーバーの外へコピーし、
`/srv/olivares-dr/passphrase` はそれとは別に保管します。

2 台目のマシンにリストアするには、そこで [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) のとおりサーバーを起動します（自身の
`olivares-data` ボリューム上の、新しい空のサーバー）。バンドルとパスフレーズをそこへ
コピーし、そのサーバーのユーザーが読める場所に置きます:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

次にサーバーを停止し、そのボリュームにリストアしてから、再び起動します。リストアは新しい
空のサーバーを置き換えるため、`--force` と宣言（`--operator`、`--reason`）が必要です:

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

Compose スタックには専用の
[バックアッププロファイル](/ja/tutorials/getting-started/docker-compose/#3-暗号化された-dr-バックアップbackup-プロファイル)があります。

## すべてを決める二つの鍵

| 鍵 | ルール |
|---|---|
| **DR KEK**（パスフレーズまたは生の鍵） | これがなければ、すべてのバンドルはノイズです。バンドルとは別のシステムに保管してください。両方を同時に失うことが障害モードです |
| **`/etc/olivares/pki/audit-ed25519.pem`**（postgres-prod） | サーバーはこのオペレーター鍵で台帳に署名し、バンドルはこの鍵を名指ししますが含みません。DR KEK とは別の場所に、バンドルと一緒にコピーを保管してください。別のマシンでの復元には同じ鍵が必要です |
| **`audit-signing.key`**（データディレクトリ内） | プロビジョニング時にオフボックスでバックアップしてください —— エンジンは初回起動時に**警告するだけ**で、強制されたエスクローは存在せず、鍵を失うと台帳は恒久的に検証不能になります。公開鍵もオフボックスでピン留めしてください（`GET /v1/audit/pubkey`） |

## 封印キー

データディレクトリにはさらに 4 つのキーがあり、サーバーが保存するものを封印します。`secret-store.key`（保存済み
シークレット）、`totp-seed.key`（認証アプリの登録）、`sso-secret.key`（シングルサインオンのシークレット）、
`eventing-secret.key`（イベント購読のシークレット）です。エンジンは初回起動時にこれらを作り、どのバンドルにも
封印された状態で入るので、復元すると、封印していたものと一緒に戻ります。環境が与えるキー
（`OLIVARES_SECRET_STORE_KEY` や対応する変数）はデプロイ側のものです。DR KEK と同じように保管してください。

最初のバックアップは、初期設定が終わったらすぐに取ってください。ファイルが失われた場合、そのキーで封印された
ものを取り戻す方法は、キーと一緒に取ったバックアップだけです。1.0.5<!-- release-fixed --> までは、初回起動から
数秒の間に停電が起きると、これらのファイルが空で残ることがありました。それより後のリリースでは、エンジンは
使う前にどのキーもディスクに書き出し、キーのファイルが空であることを見つけた起動は、何が封印されていたかと
復旧方法を示します
（[停電の後](/ja/how-to/troubleshooting/#停電の後封印キーのファイルが空になっている)）。

署名鍵そのものの KMS ベースの保管（BYOK エンベロープ、ローテーションの儀式、`olivares keys`）
については [CLI リファレンス](/ja/reference/cli/) を、障害モードのウォークスルーについては
[トラブルシューティングページ](/ja/how-to/troubleshooting/) を参照してください。
