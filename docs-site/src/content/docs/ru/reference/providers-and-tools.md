---
title: Провайдеры и инструменты
description: Какой ИИ-инструмент работает с конечной точкой какого вендора и пресет, который его настраивает. Таблица генерируется из каталога провайдеров.
---

Выберите вендора в таблице, используйте его пресет и вставьте ключ. Olivares AI сам подставит тип
провайдера, конечную точку и имя, поэтому вам не нужно искать адрес вендора и выяснять, какие
инструменты могут его использовать.

DeepSeek с Claude Code, из CLI:

```sh
# The key is read from stdin, never from a flag.
olivares provider add --preset deepseek-anthropic < key.txt
```

Команда регистрирует ключ, проверяет его одним вызовом списка моделей (ничего не расходуется) и
выводит результат. В консоли откройте **Инструменты**, найдите **API-ключи**, выберите
**Добавить API-ключ**, выберите вендора и вставьте ключ. Затем привяжите провайдера к профилю и
запустите сессию, как описано в разделе [Добавить провайдера](/ru/how-to/add-a-provider/).

## Пресеты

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

**Preset** (пресет) — это значение `olivares provider add --preset`; автодополнение по клавише Tab
показывает те же ссылки. **Runs in** (запускается в) перечисляет инструменты, которые Olivares AI запускает на этой
конечной точке. Столбец строится по правилу, которое движок применяет при привязке провайдера к
инструменту, поэтому строка никогда не обещает сочетание, которое движок отклонит при запуске.
Codex указан только там, где вендор предоставляет Responses API — единственный API, на котором
работает Codex. **Auth** — это то, в каком виде вендор хочет получить ключ; Olivares AI отправляет
его именно так. Ссылки ведут на собственную документацию вендора и страницу ключей.

Конечная точка DeepSeek в стиле OpenAI (пресет `deepseek`) предназначена для управляемого
инференса и не запускает сессию инструмента, поэтому в таблицу не включена.

Вендор, которого нет в таблице, всё равно работает с `--kind` и `--base-url`; какие инструменты
читают каждый тип, описано в разделе [Добавить провайдера](/ru/how-to/add-a-provider/). Что умеет
каждый инструмент после запуска, описано в разделе
[Поддерживаемые инструменты и глубина интеграции](/ru/reference/supported-tools/).
