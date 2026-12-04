---
title: Anbieter und Werkzeuge
description: Welches KI-Werkzeug an welchem Endpunkt eines Herstellers läuft, und die Voreinstellung, die es einrichtet. Die Tabelle wird aus dem Anbieterkatalog erzeugt.
---

Wählen Sie Ihren Hersteller in der Tabelle, verwenden Sie seine Voreinstellung und fügen Sie den
Schlüssel ein. Olivares AI trägt die Anbieterart, den Endpunkt und den Namen ein, sodass Sie die
Adresse des Herstellers nicht nachschlagen und nicht selbst herausfinden müssen, welche Werkzeuge
ihn nutzen können.

DeepSeek mit Claude Code, über die CLI:

```sh
# The key is read from stdin, never from a flag.
olivares provider add --preset deepseek-anthropic < key.txt
```

Der Befehl registriert den Schlüssel, testet ihn mit einem einzigen Aufruf der Modellliste (es wird
nichts verbraucht) und gibt das Ergebnis aus. Öffnen Sie in der Konsole **Werkzeuge**, suchen Sie
**API-Schlüssel**, wählen Sie **API-Schlüssel hinzufügen**, wählen Sie den Hersteller und fügen
Sie den Schlüssel ein. Binden Sie den Anbieter danach an ein Profil und starten Sie eine Sitzung,
wie in [Einen Anbieter hinzufügen](/de/how-to/add-a-provider/) beschrieben.

## Voreinstellungen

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

**Preset** (Voreinstellung) ist der Wert von `olivares provider add --preset`; die
Tab-Vervollständigung listet dieselben Referenzen. **Runs in** (läuft in) nennt die Werkzeuge, die
Olivares AI an diesem Endpunkt startet. Es stammt aus der Regel, die die Engine anwendet, wenn sie
einen Anbieter an ein Werkzeug bindet, sodass eine Zeile nie eine Paarung verspricht, die die
Engine beim Start ablehnt. Codex erscheint nur dort, wo der Hersteller die Responses-API anbietet,
die einzige API, die Codex spricht. **Auth** gibt an, wie der Hersteller den Schlüssel haben will,
und Olivares AI sendet ihn genau so. Die Links führen zur eigenen Dokumentation und zur
Schlüsselseite des Herstellers.

Der OpenAI-artige Endpunkt von DeepSeek (Voreinstellung `deepseek`) dient der gesteuerten Inferenz
und startet keine Werkzeugsitzung; die Tabelle lässt ihn deshalb aus.

Ein Hersteller, der nicht in der Tabelle steht, funktioniert trotzdem mit `--kind` und
`--base-url`; welche Werkzeuge jede Art lesen, steht unter
[Einen Anbieter hinzufügen](/de/how-to/add-a-provider/). Was jedes Werkzeug kann, sobald es läuft,
steht unter [Unterstützte Werkzeuge und Integrationstiefe](/de/reference/supported-tools/).
