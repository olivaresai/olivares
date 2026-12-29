---
title: "トラブルシューティング (症状 → 診断 → 修正)"
description: >-
  製品自身の runbook から抽出した、オペレーター向けの障害モードガイド:
  起動と初回実行の問題、readiness の失敗、ingest のバックプレッシャー、
  ledger 検証の失敗、そしてエンジンが意図的に出力する警告。
---

各エントリは同じ形式に従います: 目にする症状、それが何かを確認する方法、そして修正です。
引用されているログ行はエンジンの実際の文字列なので、grep で検索できます。より詳細な
runbook が存在する場合、エントリはそれを再導出するのではなく、関連ページへリンクします。

## 初回起動とセットアップ

### セットアップトークンを見逃した

再起動しても **再表示はされません** (トークンのハッシュのみが、データディレクトリの
`setup.token` に保存されます)。まだユーザーが存在しないあいだは、ホスト上で代わりのトークンを発行します:
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` (コンテナでは `docker exec olivares olivares first-boot --new-token`)。
以前のトークンはすぐに使えなくなります。これはユーザーが存在しないインストールでの *み* 機能するため、
乗っ取りの経路にはなりません。エンジンがトークンを表示するのは、出力が他のアカウントに読まれるログでは
ない場所だけです: ターミナル、または Docker/Kubernetes のコンテナログ。systemd では出力は `adm` と
`wheel` グループが読む journal なので、そこには表示せず、初回起動パネルが上のコマンドを示します。
トークンを自分で決めるには、
[セットアップトークンを自分で決める](/ja/how-to/docker-deployment/#セットアップトークンを自分で決める) を参照してください。

### セットアップが `setup_token_unreadable` (HTTP 503) を返す

エンジンにはセットアップトークンのファイルがありますが、そこからトークンを読み取れません。
別のアカウントがファイルを所有している、モードが `0600` より広い、または内容が壊れている
のいずれかです。誤ったトークンは引き続き `403 forbidden` を返します。この応答は、ファイル
を修復するまでどのトークンも機能しないことを意味します。エンジンのログには、
`api: refused by design` の行に `code=setup_token_unreadable` とともにファイルと理由が
記録されます。root またはエンジンのアカウントとしてトークンを置き換え、出力されたトークン
でセットアップを完了してください (再起動は不要です)。

```sh
sudo olivares first-boot --data-dir /var/lib/olivares --new-token
```

### `=== FIRST-BOOT SETUP ===` が一度も表示されない

そのデータディレクトリにはすでにユーザーが存在します — 初回起動ではありません。
既存の管理者でログインするか、本当に新規で始めたい場合は、新しい `--data-dir` を
使ってください。

### サインイン時に、サーバーがリバースプロキシを信頼していないと表示される

プロキシがサーバーの知らないアドレスから接続しているため、サーバーは、そのリクエストが自身のコンソールから
来たことを確認できません。サーバーのログでは、`refused a request of this server's console` で始まる行に
そのアドレスが出ます。それが自分のプロキシのアドレスなら、`OLIVARES_LOGIN_TRUSTED_PROXIES` に追加し
（例: `127.0.0.1/32`）、サーバーを再起動してください。

ブラウザで開いたアドレスをプロキシが渡さなかったと表示された場合は、
[リバースプロキシの背後で](/ja/how-to/change-port-and-certificate/#リバースプロキシの背後で) のように、
プロキシがそのアドレスを `X-Forwarded-Proto` と `X-Forwarded-Host` で送るように設定してください。

### コンテナで、ターミナルやツールセッションが起動しない

セッションに必要なオプションなしでコンテナが起動されています。拒否メッセージにその名前が表示されます。変更の方法は
[ターミナルとツールセッションが起動しない場合](/ja/how-to/docker-deployment/#ターミナルとツールセッションが起動しない場合)
を参照してください。

### エンジンが初回起動時に鍵について警告する

```text
generated a new audit signing key; back it up path=/var/lib/olivares/audit-signing.key
generated a local TLS certificate; clients must trust it, or pin it with --pin-sha256=<pin_sha256> (that value, verbatim) cert=/var/lib/olivares/tls.crt cert_fingerprint_sha256=d38567e8…378c4e7f pin_sha256=JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

どちらも意図的なもので、最初のものが後で問題になります: **強制されたエスクローは
存在しません** — 今すぐ `audit-signing.key` をボックス外にコピーし、公開鍵
(`GET /v1/audit/pubkey`) をボックス外でピン留めしてください。さもないと、将来ホストが
侵害された際に、自分自身の ledger を証明できなくなります
([バックアップと復元](/ja/how-to/backup-and-restore/#すべてを決める二つの鍵))。

TLS の行は **2 つ** のダイジェストを出力し、両者は交換できません。
`cert_fingerprint_sha256` は証明書のダイジェストで、ブラウザーが表示するものです。
`pin_sha256` はリーフ証明書の SPKI のダイジェストであり、`--pin-sha256` が比較するのは
こちらだけです。その値をそのままコピーしてください:

```bash
olivares status --server https://127.0.0.1:8443 \
  --pin-sha256 JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

代わりに証明書フィンガープリントをピン留めしても、不正なフラグ値としては失敗しません。
形式として正しい 32 バイトのダイジェストなので、接続が試みられたうえで
`TLS SPKI pin mismatch` で拒否され、そのエラーが本来使うべき値を示します。
`curl --pinnedpubkey sha256//…` を使う場合は、末尾の `=` パディングを補ってください。
エンジンは意図的にパディングなしの base64 を出力します（ログ上で引用符が付かず、
コピー＆ペーストで壊れないため）が、curl はパディング付きの形式を要求します。

### 停電の後、封印キーのファイルが空になっている

エンジンはデータディレクトリに 4 つの封印キーを持ち、初回起動時に作成します。

| ファイル | そのキーで封印されるもの |
|---|---|
| `secret-store.key` | 保存済みシークレット: プロバイダーのキー、接続と MCP の認証情報、ボールトの項目 |
| `totp-seed.key` | 認証アプリの登録（2 段階のサインイン） |
| `sso-secret.key` | シングルサインオンのクライアントシークレットとサービスプロバイダーのキー |
| `eventing-secret.key` | イベント購読の署名シークレットと配信用の認証情報。Web Push のキーもここから導出される |

1.0.5<!-- release-fixed --> までのエンジンは、ディスクへの書き出しを確定させずにこれらを書いていました。
初回起動から数秒の間に停電や仮想マシンの強制停止が起きると、4 つすべてが 0 バイトで残ることがありました。
測定では ext4 で最大 25 から 40 秒、XFS で 3 から 22 秒でした。その間に保存されたものは、ディスクに
届かなかったキーで封印されているため、もう開けません。ほかに失われるものはありません。ユーザー、
セッション、監査台帳、署名鍵はそのまま残ります。1.0.5<!-- release-fixed --> より後のリリースでは、
エンジンが使う前にどのキーもディスクに書き出されています。

1.0.5<!-- release-fixed --> までのリリースでは、その後の起動のたびに次のログが出ます。

```text
level=ERROR msg="secret-store: sealer unavailable; secret writes and store: references are disabled until fixed" err="eventing: \"/var/lib/olivares/secret-store.key\" is not a valid sealer key file"
```

そして新しいシークレットはすべて `503 secret_store_unavailable` で拒否されます。

**1.0.5<!-- release-fixed --> より後のリリースが起動時に行うこと。** 空、途中で切れている、または存在しない
封印キーのファイルごとに、エンジンは何も開かずに、そのキーで封印されたものがストアにいくつあるかを数えます。

- **何もない場合。** 新しいキーが代わりに作られ、使われる前にディスクに書き出されます。ログには
  `sealer keys: … nothing was sealed under it: a new key took its place` と出ます。何か入っていたファイルは
  `<name>.unusable-<time>` として隣に残り、空のファイルは削除されます。`olivares secrets put` のように
  手で実行するコマンドはシークレットストアのキーを置き換えず、その理由を示します。そのキーを自分の環境から
  得ているかどうかを知っているのはエンジンだけだからです。先にエンジンを一度起動してください。
- **何かある場合、または数えられない場合**（ストアが応答しない、組織が停止されている）。新しいキーは
  作られません。作ると、それらの値を二度と開けないことが隠れてしまうからです。ファイルはそのまま残り、
  その機能は無効のままで、サーバーの残りの部分は起動します。ログは失われたものと、やり直すためのただ
  1 つのコマンドを示します（`level=ERROR msg="sealer keys: /var/lib/olivares/secret-store.key is empty,
  and 1 stored secret(s) sealed under it cannot be opened any more …"`）。`olivares doctor` の
  `sealer-keys` チェックは同じ文で失敗し、コンソールの「シークレット」ページはキーが失われたことと、管理者が
  `olivares doctor` を実行することを伝えます。キーの一覧（`GET /v1/console/keys`）はそのキーを失われたものとして、
  件数とコマンドとともに示し、拒否されたシークレットの書き込みには対処キー `secret_store_key_lost` が付きます。

キーが失われている間もバックアップは作られ、以前のバックアップは削除されません。そのどれかにキーの唯一の
コピーが入っている可能性があるからです。サーバーの動作中にキーのファイルが削除された場合、
`olivares dr backup` がそれに気付けるのは、新しいバックアップと同じフォルダーに、そのキーを含む以前の
バックアップがあるときだけです。`olivares dr prune --offsite` を実行している場合は、キーが戻るまで止めてください。

**解決方法。** そのキーで取ったバックアップにキーが入っていれば、元に戻します。バックアップを復元する
（`olivares dr restore`）か、ファイルをモード `0600`、所有者をエンジンのアカウントにしてコピーし直します。
なければ、エンジンを停止した状態でやり直します。

```sh
sudo systemctl stop olivares
sudo olivares doctor
sudo olivares keys reset-store --data-dir /var/lib/olivares --confirm-lost-key --actor <you> --reason "secret-store.key empty after a power cut"
sudo systemctl start olivares
```

`reset-store` は使えないファイルを脇に置き、新しいキーを書き、もう開けない保存済みシークレットを削除し、
監査台帳に `secret.store_key.reset` を記録します。それらのシークレットを同じ名前で入力し直してから、新しい
バックアップを取ってください。ほかの 3 つのキーについては、`olivares doctor` が同じフラグの
`olivares keys reset-sealer --key totp|sso|eventing` を示します。このコマンドは新しいキーを書き、
`keys.sealer.reset` を記録します。`totp` では、もう検証できない登録も削除されるので、該当する人はパスワードで
サインインし、認証アプリを登録し直します。`sso` では、各設定のクライアントシークレットまたはサービス
プロバイダーのキーを入力し直します。`eventing` では、各購読に新しい署名シークレットと配信用の認証情報を
設定し直します。

複数のサーバーが 1 つの PostgreSQL ストアを共有している場合は、すぐにやり直さないでください。キーのない
サーバーは、たいていキーを渡されていないだけです。ほかのサーバーが使うキーを渡してください（同じ
`OLIVARES_SECRET_STORE_KEY` やほかのキー用の対応する変数、またはキーのファイルのコピー）。やり直すと、ほかの
サーバーがまだ開けるものが削除されます。このようなストアでは、`secret-store.key` が空、途中で切れている、
または存在しないサーバーは、ストアが使用中のキーを記録している間、独自のキーを作りません。

復旧の前に取るバックアップも作られます。キーの入っていないファイルを除き、その名前を示し、残りを含めます。

**1.0.5<!-- release-fixed --> までのリリースの場合。** その次のリリースにアップグレードし、上の解決方法に
従ってください。まだアップグレードできない場合、空のファイルを削除するだけでは足りません。次の起動で新しい
キーが作られ、その後 `secret store key does not match the key in effect for this store` で拒否されるからです。
エンジンを停止し、空のキーファイルだけを削除し
（`sudo find /var/lib/olivares -maxdepth 1 -name '*.key' -size 0 -delete`）、上の `olivares keys reset-store`
コマンドを実行し、書かれたキーをエンジンのアカウントに渡します。これらのリリースでは所有者が `root` のまま
だからです（`sudo chown olivares:olivares /var/lib/olivares/secret-store.key`）。その後
`sudo systemctl reset-failed olivares` を実行し、エンジンを起動してください。

## ホストインストールの診断

生成 CLI リファレンスは `olivares doctor` を次のように記述します: diagnose this host
installation without printing secrets
（[CLI](/ja/reference/cli/#command-olivares-doctor)）。フラグは `--data-dir`, `--mode` (`auto` \| `user` \| `system`), `--init` (`auto` \| `systemd` \| `openrc` \| `launchd`), `--config`, `--unit`, `--binary`, `--server`, `--timeout`, `--ca-cert`, `--audit-tenant`, `--check-updates` です。
この表を追加のヘルプ文として扱わないでください。それが生成コマンドです。パッケージインストールでは、個人のユーザーディレクトリではなくシステムインストールを確認するため `sudo olivares doctor` を実行してください。

### `agentops-layout` check

`olivares doctor` は `agentops-layout` という検査を報告します
（`cmd/olivares/cmd_doctor.go` `doctorAgentOpsCheck`）。
サブコマンドではありません。所有マニフェストが記録するネイティブ AgentOps
レイアウトを測ります: 管理 drop-in はその mode で存在し、記録された claude
`HOME`、トークンディレクトリ、ワークスペースを名付ける必要があります。runtime env は
設定 mode 付きで存在する必要があります（値は読まれません）。ワークスペースは
ディレクトリでなければなりません（`docs/RELEASE-INSTALLER.md`）。

検査が返すステータス:

| Status | When |
|---|---|
| `not_applicable` | no readable manifest; malformed manifest; or the manifest records no AgentOps files (`dropin`, `runtime-env`, `workspace_dir` all empty) |
| `fail` | drop-in does not reference a recorded token (`$dataDir/claude-home`, `$dataDir/run`, or `workspace_dir`); workspace path is absent or is not a directory |
| `unknown` | drop-in or workspace is not readable |
| `pass` | drop-in, runtime-env (values not read) and workspace directory agree with the record |

マニフェストが AgentOps ファイルを少なくとも 1 つ記録するまで Required は false
です。その後検査は required です。エンジンが印刷する修復文字列には
`rerun install-agentops.sh; the managed drop-in and the recorded layout disagree`
と `recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR`
が含まれます。

テキストも `-o json` もキー名とパスを含み、設定値は含みません
（`docs/RELEASE-INSTALLER.md`）。

### `secret-store-key` チェック

`olivares doctor` は `secret-store-key` という名前のチェックを報告します。このホストのエンジンが使う
ストアキー（`OLIVARES_SECRET_STORE_KEY`、なければデータディレクトリの `secret-store.key`）を、ストアが
封印されているキーについて記録しているチェック値と比較します。エンジンを起動せずにストアを読み取り、
何も変更しません。チェック値はキーのもとで固定ラベルに対して計算したキー付き MAC であり、キーそのもの
ではありません。

| ステータス | 条件 |
|---|---|
| `not_applicable` | ストアキーがまだなく、封印されたものがない |
| `pass` | キーがストアのものである。チェック値が存在する前に作られたストアでは、キーが保存済みシークレットを開き、エンジンは次の起動時にチェック値を記録する |
| `fail` | `secret store key does not match the key in effect for this store`、または中断された `olivares keys rotate-store` の `secret-store-next.key` が残っている |
| `unknown` | doctor を実行したアカウントがキーまたはストアを読み取れない |

ストアのものではないキーは、エンジンが起動しない理由です。`olivares serve` は同じ文と同じ次の手順を示して
停止します。ストアの他のノードが使うキーをこのノードに渡してください。`OLIVARES_SECRET_STORE_KEY` をその値に
設定する（`olivares keys rotate-store` の後は `--next-key-file` のキー）か、ストアが封印された
`secret-store.key` を戻します（それを使って取ったバックアップに含まれています）。比較するキーがある
場合、このチェックは必須です。

`olivares serve` に `--dsn` だけで渡しているストアでは、doctor にも同じ `--engine` と
`--dsn`（`file:` や `env:` の参照も可）を渡してください。渡さないと doctor はそのストアを
特定できず `unknown` と報告します。
パッケージでインストールした場合、指定していないキーとストアは、サービスの設定
`/etc/olivares/olivares.env` から読み取ります。

ストアのキーが完全に失われた場合（どのノードも持たず、どのバックアップにも含まれない）、
エンジンを停止したうえで
`olivares keys reset-store --confirm-lost-key --actor <誰が> --reason <理由>` を実行します。
1 つのトランザクションで、有効なキーで開けない保存済みシークレットすべてと、失われたキーの
ストア側の記録を削除し、監査台帳に 1 件のエントリ（`secret.store_key.reset`）を書き込みます。
エントリには実行者、理由、削除したものの名前と種類が含まれ、値は含まれません。エンジンを
起動すると有効なキーが記録されるので、削除したシークレットを同じ名前で入力し直してください。
この操作は元に戻せません。

### `sealer-keys` チェック

`olivares doctor` は `sealer-keys` という名前のチェックを報告します。データディレクトリにある 4 つの封印キーの
ファイルを調べ、エンジンを起動せずにストアを読み取り、何も変更しません。サービスの設定ファイルまたはコマンドの
環境で `OLIVARES_SECRET_STORE_KEY`、`OLIVARES_TOTP_SEED_KEY`、`OLIVARES_SSO_SECRET_KEY`、
`OLIVARES_EVENTING_SECRET_KEY` が与えるキーはファイルではないため、調べません。その設定ファイルが PostgreSQL の
ストアを指している場合、チェックはそのストアを読みます。別のストアには `--engine` と `--dsn` を渡してください。

| ステータス | 条件 |
|---|---|
| `pass` | どのファイルにも完全なキーが入っている、またはエンジンが初回起動時に作る |
| `warn` | キーのファイルが空または途中で切れていて、そのキーで封印されたものがない。次の起動で新しいキーに置き換わる |
| `fail` | キーのファイルが空または途中で切れている、もしくはエンジンの起動時に失われたと記録されていて、ストアにそのキーで封印された値があるか、それを確かめるためにストアを読み取れない。または、ファイルはあるがエンジンが拒否する（ほかのアカウントが読めるか、通常のファイルではない） |
| `unknown` | キーのファイルがなく、ストアにそのキーで封印された値があり、エンジンのどの起動もそのキーを失われたと記録していない。または、このアカウントがキーのファイルを読み取れない。または、失われたように見えるキーを与えている可能性のあるサービスの設定ファイルを doctor が使えない |

エンジンは doctor から見えないキーを持っていることがあります。たとえばユニットの drop-in から得たキーです。
そのキーは失われていないので、エンジンの起動時にエンジンにもキーがないと分かるまで、doctor は存在しない
ファイルを `unknown` とします。その起動は、失われたことをファイルの隣に `<name>.lost` として記録します。
存在しないファイルの `unknown` だけでは、doctor の終了コードは変わりません。

失敗したチェックは、各ファイルと無効になっている機能を示します。失われたキーについては、そのキーで封印された
値の数と、やり直すためのコマンドを示します
（[停電の後](#停電の後封印キーのファイルが空になっている)）。エンジンが拒否するファイルについては、それを
直す `chmod` を示します。ストアキーのファイルに完全なキーがない間、`secret-store-key` チェックは `unknown` を
報告し、こちらのチェックがその理由を示します。

## ソースと access map

### map が空である

まず、何かが結線されているかを確認します。エンジンは起動時に明示的にそう述べます:

```text
ingest: no observation sources configured (OLIVARES_SOURCES_CONFIG.sources is empty); no connector will ingest — the estate runs on no live traffic
```

### ソース設定を指定するとエンジンが起動しない

`OLIVARES_SOURCES_CONFIG` が、存在しないファイル、読み取れないファイル、または無効な JSON ファイルを指定している場合、`olivares serve` は終了コード `1` で終了します。`refusing to start instead of silently omitting operator configuration` を含む起動エラー `load sources operator config: OLIVARES_SOURCES_CONFIG` を探してください。サービスやコンテナから見たパスを確認し、実行ユーザーがファイルを読み取れることを確かめ、JSON を検証して再起動してください。このファイルエラーは起動を阻止するため、エンジンが空の map で動作し続けることはありません。

起動が成功すると、ソースごとに `ingest: wired source … kind=…` と表示されます。構築に失敗したソースは、その理由とともに `ingest: failed to register in-process source; not wired` を出力します。

### pgAudit は結線されているが edge が届かない

ほぼすべてのケースを 3 つの原因がカバーし、いずれも設計上のものです
([pgAudit ガイド](/ja/how-to/connectors/pgaudit/)):

1. **サーバーが UTC でログを記録していない。** UTC 以外のゾーン略称を持つレコードは、
   誤ったタイムスタンプを付けるのではなく **スキップ** されます — `log_timezone = 'UTC'`
   を設定してください。
2. **csvlog はバッチであり、tail ではない。** `follow` は `jsonlog` にのみ適用されます。
   csvlog ソースは継続的にではなく、各実行時に ingest します。
3. **監査対象のクラスがオフになっている** — `pgaudit.log` に `read, write` が含まれて
   いるか確認してください。

### すべてが drift として表示される

新規インストールでは想定どおりです: grant が一切宣言されていないため、観測された
すべてのアクセスは正直なところ「予期しない」ものです。これはバグではなく、開始状態です —
意図する grant を宣言して トリアージ (Olivares AI Engineer) してください。

## 可用性

### `/readyz` が 503 を返す

ボディを読んでください。503 は ready ではなく、成功でもありません。`/livez` が
200 のままなのはプロセスが生きていることだけを意味し、`/pod-readyz` が 200 の
ままなのは pod の健全性（ストア到達）だけを意味します。リーダーシップ検査も
初回起動の能力プローブもありません。どちらも、`/readyz` をコンテナの
`readinessProbe` として配線するデフォルト Helm chart やフラットマニフェストの
ロールアウトを解除しません。

- `{"status":"unavailable","store":"down"}` — ストアに到達できません。SQLite の場合:
  ディスク満杯、PVC の問題、ファイルパーミッション。Postgres の場合: 到達性と認証情報。
  **liveness は意図的に通り続ける** ため (プロセスは生きている)、ストア障害で
  再起動ループに陥るものはありません。ストアを修正した後も詰まったままなら、
  pod/サービスを手動で再起動してください。
- `{"status":"standby","store":"up","leader":false}` — HA standby が正直に応答しています。
  エラーではありません: Service はリーダーへルーティングし、standby は設計どおり drain
  します。**すべての** レプリカが standby を報告する場合、リーダー選出が詰まっています —
  Postgres の advisory-lock 接続を確認してください。
- `{"status":"setup_blocked","store":"up","leader":true,"setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`
  — PostgreSQL の初回起動が組織を権威ある形で列挙できません。
  `NOSUPERUSER BYPASSRLS` の管理ロールと `--admin-dsn` をプロビジョニングしてください
  （[Kubernetes 上の Postgres](/ja/tutorials/getting-started/kubernetes/#2-postgres-マルチテナント)）。
  ボディには固定の対処が入ります。その前提が直るまで、デフォルトの readiness
  プローブは pod を Not Ready のままにします。これを隠すためにプローブを
  差し替えてはいけません。
- `{"status":"setup_unavailable","store":"up","leader":true,"code":"setup_state_unavailable"}`
  — このノードはインストールがセットアップ済みかを観測できませんでした。
  値が未知のため `setup_required` は **省略** されます。これは既知の空インストール
  ではありません。
- `{"status":"setup_unavailable","store":"up","leader":true,"setup_required":true,"code":"setup_probe_unavailable"}`
  — インストールは未セットアップと分かっていますが、初回起動の能力プローブが
  管理プール拒否以外の理由で失敗しました。タイムアウトは空のエステートの証拠では
  ありません。

200 `{"status":"ok",…,"setup_required":true}` は別の観測です: 初回セットアップを
試せます。`POST /v1/setup` は権限検査を繰り返します。その 200 は可用性予算を
消費しません。これらの 503 は消費します。

### pod が死んだのに何も引き継がれない

**デフォルトの単一レプリカ** トポロジーでは自動フェイルオーバーはありません — 復旧は
StatefulSet の再スケジューリングと RWO ボリュームの再アタッチです (Multi-Attach
エラーに注意。ボリュームは復旧をその AZ に固定します)。自動フェイルオーバーは
[HA トポロジー](/ja/tutorials/getting-started/kubernetes/#3-active-passive-ha)
(Postgres + レプリカ + 共有署名鍵) の特性です。永続化を無効にして本番を運用しては
いけません: `emptyDir` は再スケジューリングのたびに署名鍵を失います。

## パフォーマンス

### Ingest レイテンシの p99 が上昇している (バックプレッシャー)

バスは **ドロップせずブロックします** — `olivares_ingest_duration_seconds` の p99 上昇は、
データ損失ではなく、サブスクライバーが飽和していることを示す設計どおりのシグナルです。
原因を直接特定します:

```promql
olivares_eventbus_queue_depth / olivares_eventbus_queue_capacity > 0.9
```

サブスクライバーごとのラベルが遅いモジュールを指し示します。
`olivares_eventbus_publish_blocked_total` はバックプレッシャーイベントをカウントします。
よくある根本原因は **ストアの書き込みスループット** (SQLite の単一ライター上限) です —
これはチューニングのつまみではなく、容量の修正です (Postgres に移行するか、書き込み
増幅を減らす)。遅い出力コネクター (webhook、SIEM) を同期サブスクライバーにしては
いけません。

分散バスを有効にしている場合 (`OLIVARES_BUS_CONFIG`)、ノード間ブリッジが **最大 1 回
(at-most-once)** であることを忘れないでください: 飽和したブリッジは
`olivares_eventbus_bridge_pending_messages` を満たし、その後 **リモートイベントを
ドロップ** します。これは `olivares_eventbus_bridge_dropped_total` でカウントされます —
増加があればアラートを発し、`olivares_eventbus_bridge_connected == 0` になったら
呼び出してください。

### ログインが「locked out」で失敗する

`olivares_auth_login_attempts_total{outcome="locked_out"}` の上昇は、繰り返しの失敗の後に
スロットルが試行を拒否したことを意味します。自身の繰り返しの失敗でロックされたアカウントか、
失敗が続くクライアントアドレスがすでに試していたアカウントです。履歴のきれいなアカウントが、
同じアドレスからの他者の失敗でロックされることはありません。代わりに 1 秒待ちます。
いずれも自動的に解除されます。上限を引き上げるのではなく、失敗の発生源を調査してください。

## 証跡

### ledger が検証に失敗する

まず、何を実行したかを把握してください: `audit verify` は、ledger が破損 (`corrupt`) していると判断したとき、
`--strict` の有無にかかわらず **終了コード 1 で終了します**。`--strict` だけが、より穏やかな 2 つの結果でも
失敗します: 署名済みチェックポイントがまだ存在しない間 (`unattested`) は 8、復旧済みのインシデント (`recovered`) では 1 です。
デフォルトモードはこの 2 つを JSON レポートに記載して 0 で終了します — 自動化では
`--strict` を使ってください:

```bash
sudo -u olivares olivares audit verify --tenant $TENANT --data-dir /var/lib/olivares --strict \
  --pubkey <BASE64-PINNED-OFF-BOX>
```

**ボックス外** の公開鍵をピン留めしてください: ピンがない場合、検証器は (侵害された
可能性のある) ホストから読み取った鍵を信頼します — 参考のチェックとしては問題ありませんが、
改ざんの証拠としては不十分です。次に `reason` フィールドで分類します:

| Reason | クラス | 対応 |
|---|---|---|
| `hash-mismatch`, `prev-mismatch`, `head-mismatch`, `tail-truncated` | 改ざんまたは切り詰め | SEV1 として扱う: ボックスを保全し、ボックス外のチェックポイントと突き合わせる |
| `checkpoint-sig-invalid`, `checkpoint-link-mismatch`, `event-sig-invalid` | 改ざんまたは誤った鍵 | 鍵管理の取り違えを証明できない限り SEV1 |
| `seq-gap` | 削除 **または** 復元の不整合 | 改ざんと騒ぐ前にボックス外のチェックポイントと比較する |
| `event-sig-missing` | 署名が有効化される前のレガシーレコードの可能性 | 有効化境界で `--from` を使って範囲を限定する。境界より前の不在は想定どおり |

台帳の末尾が切り取られた場合、次のエントリが書き込まれるまでは `tail-truncated` と報告され、
その後は最初に欠けたエントリで `seq-gap` と報告されます。再起動しても消えません。

素朴な walk は通過するが、ピン留めしたボックス外のチェックポイントと一致しない復元済み
バックアップは、復元アノマリーのケースです — その比較こそがピンが存在する理由です。

### `olivares_audit_checkpoint_age_seconds` が増え続ける

チェックポイントの書き込みが停止しています (デフォルトの間隔は 1h。
`OlivaresAuditCheckpointStale` は 2h で発火します)。エンジンログでチェックポイントの
エラーを、ストアの書き込み可能性を確認してください — 増えているあいだ、あなたの
改ざん証跡のアンカーは古くなっていきます。

## 通知とシンク

### 宛先が何も受信しない

不明な kind を持つ宛先は **スキップされ、ログに記録されます**
(`notify: destination has unknown connector kind; skipped` — `kind` のスペルを確認して
ください)。Business より下のバイナリでは、Business の kind の宛先 (`siem`、`pagerduty`、`servicenow`、`teamsbot` とその他の Business コネクタ) は `notify: destination connector kind is a Business capability; skipped` でスキップされます。イベンティングのシンクについては、`POST …/subscriptions/{id}/test` が観察
できる配信を送り、エンドポイントは HTTPS でなければなりません
(SIEM へプッシュする (Olivares AI Business))。

---

症状がここになく、エンジン自身のメッセージでも説明がつかない場合、それはドキュメントの
バグです — そのログ行を添えて報告してください。
