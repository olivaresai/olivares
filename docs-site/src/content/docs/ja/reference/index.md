---
title: "リファレンス"
description: "コマンド、設定、権限、ツール、ネットワークアドレス、モジュール、API の仕様。"
---

ここでは仕様を確認できます。作業の手順は [ハウツーガイド](/ja/how-to/)、仕組みの理解には [解説](/ja/explanation/) を参照してください。

## サーバーを使う

| ページ | 内容 |
|---|---|
| [対応ツール](/ja/reference/supported-tools/) | 各 AI ツールが Olivares AI でできること |
| [プロバイダーとツール](/ja/reference/providers-and-tools/) | 各ツールが受け付けるキーとサインイン |
| [セッションの権限](/ja/reference/permission-modes/) | セッションが確認なしでできること |
| [コンソール画面](/ja/reference/console/) | すべての画面と必要な権限 |
| [モジュール](/ja/reference/modules/overview/) | すべてのモジュール、その機能とエディション |
| [用語集](/ja/reference/glossary/) | このドキュメントで使う用語 |

## サーバーを運用する

| ページ | 内容 |
|---|---|
| [CLI](/ja/reference/cli/) | すべてのコマンドとオプション |
| [設定](/ja/reference/configuration/) | すべての設定と既定値 |
| [ネットワーク接続先](/ja/reference/network-destinations/) | 各ツールが接続するアドレス |
| [コネクター](/ja/reference/connectors/) | すべてのコネクターと、それが見られる範囲 |

## サーバー上で開発する

| ページ | 内容 |
|---|---|
| [REST API](/reference/api/) | 安定 API。コアパスは {{core-paths}} 個 |
| [モジュールルート（ベータ）](/reference/api-beta/) | モジュールのその他のルート。どのリリースでも変わる可能性があります |
| [API の安定性](/ja/reference/api-stability/) | 1.x の間に変わらないものと、変更の告知方法 |
| [API エラー](/ja/reference/api-errors/) | すべてのエラーコードと対処 |
| [セッションランタイム API](/ja/reference/session-runtime-api/) | 自分のプログラムからセッションを開始、追跡、停止 |
| [gRPC](/ja/reference/grpc/) | gRPC のサービスとメソッド |
| [検証済みコネクター](/ja/reference/verified-connectors/) | 他社のコネクターを検証する方法 |

サーバー自身も API ドキュメントを提供します。安定 API は `/openapi.json`、ベータのルートは `/openapi.beta.json` です。Go、Java、Python、TypeScript のクライアントライブラリは [クライアント SDK を使う](/ja/how-to/use-the-client-sdks/) を参照してください。
