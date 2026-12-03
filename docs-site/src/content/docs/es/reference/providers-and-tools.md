---
title: Proveedores y herramientas
description: Qué herramienta de IA funciona con el endpoint de qué fabricante, y el preajuste que la configura. La tabla se genera a partir del catálogo de proveedores.
---

Elige tu fabricante en la tabla, usa su preajuste y pega la clave. Olivares AI rellena el tipo de
proveedor, el endpoint y el nombre, de modo que no tienes que buscar la dirección del fabricante ni
averiguar qué herramientas pueden usarlo.

DeepSeek con Claude Code, desde el CLI:

```sh
# The key is read from stdin, never from a flag.
olivares provider add --preset deepseek-anthropic < key.txt
```

El comando registra la clave, la prueba con una sola llamada a la lista de modelos (no se gasta
nada) e imprime el resultado. En la consola, abre **Herramientas**, busca **Claves de API**,
selecciona **Añadir una clave de API**, elige el fabricante y pega la clave. Después vincula el
proveedor a un perfil e inicia una sesión como se describe en
[Añadir un proveedor](/es/how-to/add-a-provider/).

## Preajustes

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

**Preset** (preajuste) es el valor de `olivares provider add --preset`; el autocompletado con
tabulador lista las mismas referencias. **Runs in** (funciona en) enumera las herramientas que Olivares AI
inicia sobre ese endpoint. Procede de la regla que aplica el motor al vincular un proveedor a una
herramienta, de modo que una fila nunca promete un emparejamiento que el motor rechaza al lanzar.
Codex aparece solo donde el fabricante ofrece la API Responses, la única API que habla Codex.
**Auth** es cómo quiere el fabricante recibir la clave, y Olivares AI la envía así. Los enlaces
llevan a la documentación del propio fabricante y a su página de claves.

El endpoint de estilo OpenAI de DeepSeek (preajuste `deepseek`) sirve para inferencia gobernada y
no inicia ninguna sesión de herramienta, así que la tabla lo omite.

Un fabricante que no está en la tabla sigue funcionando con `--kind` y `--base-url`; consulta
[Añadir un proveedor](/es/how-to/add-a-provider/) para saber qué herramientas leen cada tipo. Para
saber qué puede hacer cada herramienta una vez en marcha, consulta
[Herramientas compatibles y profundidad de integración](/es/reference/supported-tools/).
