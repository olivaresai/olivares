---
title: Claude エージェントの確認
description: 管理対象エージェントのスレッドイベントと、保留中のツール確認に対する人による承認または却下。
---

**エディション:** すべてのエディション（Olivares AI Community 以上）。

`claude-agents` は、管理対象エージェントのツール確認を扱うバックエンドです。新規インストールでは
**既定でオフ**で、[ガバナンス](/ja/reference/modules/vi-governance/)が必要です。ディスクリプターは
`olivares.claude-agents` で、API ルートは `/v1/m/claude-agents/` の下にあります。

このモジュールはセッションのスレッドイベントを読み取り、保留中のツール確認を人が承認または却下
できるようにします。ガバナンスの承認ステートマシンを使います。このモジュールをオンにしても、
エージェントは起動せず、そのツールも自動では承認されません。決定は、生のツールペイロードを決定
レコードに保存する代わりに、セッションとツール使用を伏せ字にしたフィンガープリントに対して監査
されます。

イベントの読み取りには `governance:approval:read` が必要です。確認には
`governance:approval:admin` と、安定した人のユーザー ID が必要です。システムトークンではツールを
確認できません。スレッドイベントのソースがない場合、イベント一覧は空です。接続済みのソースで
エラーが起きた場合は、上流（upstream）の障害として報告されます。

コンソールの **設定 > モジュール** か、CLI を使います。

```sh
olivares modules ls
olivares modules on claude-agents
olivares modules off claude-agents
```

承認モデルは[ガバナンス](/ja/reference/modules/vi-governance/)を、セッションのランタイムは
[ライブ運用とセッション](/ja/reference/modules/ii-sessions/)を参照してください。
