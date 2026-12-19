---
title: プロバイダーとツール
description: どの AI ツールがどのベンダーのエンドポイントで動くか、またそれを設定するプリセット。この表はプロバイダーカタログから生成されます。
---

表からベンダーを選び、そのプリセットを使って、キーを貼り付けます。Olivares AI がプロバイダーの
種類、エンドポイント、名前を入力するので、ベンダーのアドレスを調べたり、どのツールが使えるかを
自分で突き止めたりする必要はありません。

DeepSeek と Claude Code を、CLI から設定する例です。

```sh
# The key is read from stdin, never from a flag.
olivares provider add --preset deepseek-anthropic < key.txt
```

このコマンドはキーを登録し、モデル一覧の呼び出し 1 回でテストして（何も消費しません）、結果を
表示します。コンソールでは、**ツール**を開き、**APIキー**を見つけて、**APIキーを追加**を選び、
ベンダーを選んでキーを貼り付けます。その後、プロバイダーをプロファイルに紐づけて、
[プロバイダーを追加して Claude Code・Codex・Antigravity・OpenCode を起動する](/ja/how-to/add-a-provider/)に
あるとおりにセッションを起動します。

## プリセット

<!-- BEGIN GENERATED olivares-providers-tools: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

| Vendor | Preset | Runs in | Endpoint | Auth | Links |
|---|---|---|---|---|---|
| `DS` DeepSeek | `deepseek` | OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.deepseek.com` | Bearer token | [Docs](https://api-docs.deepseek.com/), [Get a key](https://platform.deepseek.com/api_keys) |
| `DS` DeepSeek (Claude Code) | `deepseek-anthropic` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.deepseek.com/anthropic` | Bearer token | [Docs](https://api-docs.deepseek.com/quick_start/agent_integrations/claude_code), [Get a key](https://platform.deepseek.com/api_keys) |
| `Z` Z.ai | `zai` | OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.z.ai/api/paas/v4` | Bearer token | [Docs](https://docs.z.ai/), [Get a key](https://z.ai/manage-apikey/apikey-list) |
| `Z` Z.ai (Claude Code) | `zai-anthropic` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.z.ai/api/anthropic` | Bearer token | [Docs](https://docs.z.ai/devpack/tool/claude), [Get a key](https://z.ai/manage-apikey/apikey-list) |
| `KI` Kimi Code | `kimi-code` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.kimi.ai/coding` | `x-api-key` header | [Docs](https://www.kimi.com/code/docs/en/) |
| `MO` Moonshot | `moonshot` | Codex (`codex`), OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.moonshot.ai/v1` | Bearer token | [Docs](https://platform.kimi.ai/docs/guide/agent-support) |
| `MO` Moonshot (Claude Code) | `moonshot-anthropic` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.moonshot.ai/anthropic` | Bearer token | [Docs](https://platform.kimi.ai/docs/guide/claude-code-kimi) |
| `OR` OpenRouter | `openrouter` | Codex (`codex`), OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://openrouter.ai/api/v1` | Bearer token | [Docs](https://openrouter.ai/docs/quickstart), [Get a key](https://openrouter.ai/settings/keys) |
| `OR` OpenRouter (Claude Code) | `openrouter-anthropic` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://openrouter.ai/api` | Bearer token | [Docs](https://openrouter.ai/docs/guides/guides/claude-code-integration), [Get a key](https://openrouter.ai/settings/keys) |
| `MI` Mistral | `mistral` | Codex (`codex`), OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://api.mistral.ai/v1` | Bearer token | [Docs](https://docs.mistral.ai/), [Get a key](https://console.mistral.ai/api-keys) |
| `OC` OpenCode Zen (Claude Code) | `opencode-zen` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://opencode.ai/inference/anthropic` | Bearer token | [Docs](https://opencode.ai/v2/docs/console/harnesses/claude-code/) |
| `OC` OpenCode Go (Claude Code) | `opencode-go` | Claude Code (`claude`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `https://opencode.ai/inference/go/anthropic` | Bearer token | [Docs](https://opencode.ai/v2/docs/console/harnesses/claude-code/) |
| `VL` vLLM | `vllm` | Codex (`codex`), OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `http://127.0.0.1:8000/v1` | Bearer token | [Docs](https://docs.vllm.ai/en/latest/serving/openai_compatible_server/) |
| `LC` llama.cpp | `llamacpp` | Codex (`codex`), OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `http://127.0.0.1:8080/v1` | Bearer token | [Docs](https://github.com/ggml-org/llama.cpp/tree/master/tools/server) |
| `LM` LM Studio | `lmstudio` | Codex (`codex`), OpenCode (`opencode`), Qwen Code (`qwen-code`), Mistral Vibe (`mistral-vibe`), Kimi Code (`kimi-code`), GLM Agent (`glm-agent`) | `http://127.0.0.1:1234/v1` | Bearer token | [Docs](https://lmstudio.ai/docs/developer/openai-compat) |

<!-- END GENERATED olivares-providers-tools -->

**Preset** は `olivares provider add --preset` の値で、タブ補完でも同じ参照が一覧に出ます。
**Runs in** は、Olivares AI がそのエンドポイントで起動するツールを示します。この列は、エンジンが
プロバイダーをツールに紐づけるときに適用する規則から作られているため、起動時にエンジンが拒否する
組み合わせが行に載ることはありません。Codex が載るのは、ベンダーが Responses API を提供している
場合だけです。Codex が話せる API は Responses API のみだからです。**Auth** は、ベンダーがキーを
どの形で受け取りたいかを示し、Olivares AI はその形で送ります。リンクは、ベンダー自身の
ドキュメントとキーのページに移動します。

DeepSeek の OpenAI 形式のエンドポイント（プリセット `deepseek`）は、統治された推論に使うもので、
ツールのセッションは起動しません。そのため、表には載せていません。

表にないベンダーでも、`--kind` と `--base-url` で動作します。各種類をどのツールが読み取るかは、
[プロバイダーを追加して Claude Code・Codex・Antigravity・OpenCode を起動する](/ja/how-to/add-a-provider/)を
参照してください。ツールが動いた後に何ができるかは、
[対応ツールと統合の深さ](/ja/reference/supported-tools/)を参照してください。
