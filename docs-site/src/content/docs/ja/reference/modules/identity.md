---
title: アイデンティティ
description: 読み取り専用の ID ポスチャとワークロード ID フェデレーション。ガバナンスとは別に選択できます。
---

**エディション:** すべてのエディション（Olivares AI Community 以上）。

`identity` は、読み取り専用の ID ポスチャを扱うモジュールです。新規インストールでは
**既定で選択されて**おり、[ガバナンス](/ja/reference/modules/vi-governance/)が必要です。
ディスクリプターは `olivares.identity-console` で、選択時の名前と API 名前空間は `identity` です。
ガバナンスのパッケージを共有していても、ガバナンスと同じモジュールになるわけではありません。

コンソールの **ユーザー** ページには、各ユーザー、そのロール、最終アクティビティが表示されます。

<img class="light:sl-hidden" src="/console/identity-dark.png" alt="ユーザー：各ユーザーのロール、AI ツールのアカウント、最終アクティビティと、各ロールでできること。">
<img class="dark:sl-hidden" src="/console/identity-light.png" alt="ユーザー：各ユーザーのロール、AI ツールのアカウント、最終アクティビティと、各ロールでできること。">

どのエディションでも、組織の ID プロバイダーでのサインインの接続状態を `/v1/m/identity/sso` で提供します。そのプロバイダーの設定は Olivares AI Business です。ワークロード ID フェデレーション（WIF）、外部キーのポスチャ、ワークスペースの所在地（residency）には Olivares AI Business が必要です。Olivares AI Business 未満では、これらのルート（`/v1/m/identity/wif`、`/v1/m/identity/external-keys`、`/v1/m/identity/residency`）は Olivares AI Business を示して `403 edition_required` を返し、コンソールはそれらのビューを表示しません。ガバナンスが提供する管理対象 ID のライフサイクルも Olivares AI Business です。このページの末尾を参照してください。`identity` を選択しても、Olivares AI Community ビルドに Olivares AI Business の機能は加わりません。

Olivares AI Business では、ライブのソースが使える場合、WIF グラフは宣言された設定と観測された
設定を区別します。証明書の有無は真偽値で返り、レスポンスには証明書の本文、プロバイダーキー、
ID トークンは含まれません。

これらは読み取り専用のビューです。プロバイダーのフェデレーションオブジェクトを作成も編集も
しません。未設定のポスチャプロバイダーは、利用可否とその理由を報告します。宣言されたグラフが
空であっても、ライブのフェデレーションが設定されている証拠にはなりません。ルートには
`governance:idposture:read` が必要です。

コンソールの **設定 > モジュール** か、CLI を使います。

```sh
olivares modules ls
olivares modules on identity
olivares modules off identity
```

管理対象 ID のライフサイクルとディレクトリ認可は、Olivares AI Business のガバナンス機能です。ポスチャの
コマンドは [CLI リファレンス](/ja/reference/cli/#command-olivares-identity)を参照してください。

Olivares AI Business では、`olivares identity wif` がフェデレーショングラフを読み取ります。
