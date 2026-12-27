---
title: オープンコアとライセンス
description: >-
  Olivares AI Community は AGPL-3.0-only の無料のオープンソースです。SDK、コネクタ、クライアントライブラリは
  Apache-2.0 です。Olivares AI Engineer、Business、Enterprise は商用です。
---

Olivares AI Community は無料のオープンソースで、何人でも使えます。Olivares AI Engineer、Olivares AI
Business、Olivares AI Enterprise は、ライセンスで有効になる機能を追加します。これらのコードは非公開で、
公開リポジトリにはありません。

## オープンソースの範囲

すべてのソースファイルは、先頭の行に自分のライセンスを記しています。

| フォルダー | ライセンス | 内容 |
|---|---|---|
| `cmd/`、`core/` | **AGPL-3.0-only** | サーバーとそのコマンドライン |
| `modules/` | **AGPL-3.0-only** | Community のモジュール。セッション、ファイル、承認、ドキュメント、Git での公開など |
| `web/` | **AGPL-3.0-only** | コンソール |
| `sdk/`、`connectors/`、`clients/` | **Apache-2.0** | SDK、コネクタ、クライアントライブラリ |
| リポジトリにないもの | **商用** | 有償エディション。署名付きのプログラムとパッケージで提供します |

## ライセンスで許されること

- **自分のサーバーで実行する。** Olivares AI Community を使用、調査、変更、共有できます。変更した版を
  ほかの人がネットワーク経由で使う場合、AGPL により、変更したソースをその人たちに提供する必要があります。
  変更せずに実行する場合、この義務はありません。
- **コネクタを書く。** SDK は Apache-2.0 なので、コネクタのライセンスは自分で選べます。非公開でもかまいません。
  コネクタは SDK を使い、サーバーのコードをインポートすることはありません。
- **AGPL の義務なしで製品を作る。** 商用ライセンスについては **enterprise@olivares.ai** に連絡してください。

## 各エディションの価格

| エディション | 価格 | 使えるもの |
|---|---|---|
| Olivares AI Community | 無料 | 公式の AI ツールとのセッション、ファイル、ターミナル、Git、自分の承認、署名付き記録、バックアップ。ライセンスは不要です。 |
| Olivares AI Engineer | 月額 19 米ドルまたは年額 190 米ドル | Community のすべてに加えて、組織の共有キー、スキル、ナレッジ、MCP サーバー、ルール、アクセスマップ、利用状況と上限。同時に有効なサーバーは 1 台です。 |
| Olivares AI Business | 月額 99 米ドルまたは年額 990 米ドル | Engineer のすべてに加えて、組織の ID でのサインイン、部門、予算、コンプライアンス、記録のエクスポート、高可用性、フリート。1 つの法人で、同時に有効なサーバーは 1 台です。 |
| Olivares AI Enterprise | 契約による | Business のすべてに加えて、契約で定めるもの。複数の組織、複数の有効なサーバー、インターネット接続なしのインストール、長期サポート版など。 |

価格はサーバー単位で、人数単位ではありません。どのエディションもユーザー数を制限しません。ライセンスが有効に
なるのは同時に 1 台のサーバーだけで、
[別のサーバーへ移す](/ja/how-to/install-a-license/#ライセンスを別のサーバーへ移す)ことができます。

Olivares AI Business には 4 つの機能ファミリーが含まれます: **Regulated Operations**、
**AI Runtime Security**、**Compliance Packs**、**Identity & Scale**。管理者がそれぞれをオンまたはオフに
します。個別の販売はありません。

Olivares AI Server は、マシンに Olivares AI Community を用意するインストールイメージです。

[`docs/editions.md`](https://github.com/olivaresai/olivares/blob/main/docs/editions.md) に、すべての機能と
そのエディションの一覧があります。現在の価格は[価格ページ](https://olivares.ai/pricing)にあります。

## ライセンスの役割

**Olivares AI Community にライセンスは不要で、当社に接続することもありません。** 有償エディションのコードは
含まれていません。有償の機能を求めると、応答がエディションの名前を示します。API は `403 edition_required`
または `501 business_required` を返し、コマンドラインは終了コード 9 で終わります。ライセンスがこのプログラムに
コードを追加することはありません。
[代わりに有償エディションのプログラムをインストールしてください](/ja/how-to/install-a-license/)。データは今の
場所に残ります。

**オンラインで購入したライセンスには、1 回のアクティベーションが必要です。** サーバーはライセンスを自分で検証し、
その後は約 12 時間ごとに `licenses.olivares.ai` で 72 時間のリースを更新します。このアドレスに接続できない
場合、有償の機能はリースが終わるまで動作します。

**Olivares AI Enterprise の契約には、オフラインライセンスを含めることができます。** そのライセンスを使う
サーバーは当社に接続しません。

**ライセンスが終わっても、データは残ります。** 有償の機能は新しい作業を拒否します。Community は動作を続け、
アカウントが制限されたり削除されたりすることはありません。保存したものは読み取り、エクスポート、削除ができます。

## このモデルを選んだ理由

AGPL は製品をオープンに保ちます。変更した版を提供する人は、その変更を共有しなければなりません。SDK とコネクタの
Apache-2.0 により、だれでも自分の条件でツールを接続できます。有償エディションの収入が開発を支えます。

## コントリビューション

各コミットに署名し（DCO）、最初の変更がマージされる前に、コントリビューター契約（CLA）に一度署名してください。
手順は[コントリビューションガイド](https://github.com/olivaresai/olivares/blob/main/.github/CONTRIBUTING.md)に
あります。

## 関連

- [ライセンスのインストール](/ja/how-to/install-a-license/): アクティベーション、有償プログラムへの切り替え、移動。
- [限界](/ja/start/honesty-and-limits/): Olivares AI が行わないこと。
- [セキュリティモデル](/ja/explanation/security/security-model/): サーバーが保存したものを守る方法。
