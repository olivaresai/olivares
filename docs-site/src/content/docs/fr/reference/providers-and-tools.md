---
title: Fournisseurs et outils
description: Quel outil d’IA fonctionne avec le point de terminaison de quel éditeur, et le préréglage qui le configure. Le tableau est généré à partir du catalogue des fournisseurs.
---

Choisissez votre éditeur dans le tableau, utilisez son préréglage et collez la clé. Olivares AI
renseigne le type de fournisseur, le point de terminaison et le nom, de sorte que vous n’avez ni à
chercher l’adresse de l’éditeur ni à déterminer quels outils peuvent l’utiliser.

DeepSeek avec Claude Code, depuis la CLI :

```sh
# The key is read from stdin, never from a flag.
olivares provider add --preset deepseek-anthropic < key.txt
```

La commande enregistre la clé, la teste avec un seul appel à la liste des modèles (rien n’est
dépensé) et affiche le résultat. Dans la console, ouvrez **Outils**, repérez **Clés d’API**,
sélectionnez **Ajouter une clé d’API**, choisissez l’éditeur et collez la clé. Liez ensuite le
fournisseur à un profil et démarrez une session comme décrit dans
[Ajouter un fournisseur](/fr/how-to/add-a-provider/).

## Préréglages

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

**Preset** (préréglage) est la valeur de `olivares provider add --preset` ; la complétion par
tabulation liste les mêmes références. **Runs in** (fonctionne dans) énumère les outils qu’Olivares AI démarre
sur ce point de terminaison. Cette colonne vient de la règle que le moteur applique lorsqu’il lie
un fournisseur à un outil, de sorte qu’une ligne ne promet jamais un appariement que le moteur
refuse au lancement. Codex n’apparaît que là où l’éditeur propose l’API Responses, la seule API que
parle Codex. **Auth** est la façon dont l’éditeur veut recevoir la clé, et Olivares AI l’envoie
ainsi. Les liens mènent à la documentation propre de l’éditeur et à sa page de clés.

Le point de terminaison de DeepSeek de style OpenAI (préréglage `deepseek`) sert à l’inférence
gouvernée et ne démarre aucune session d’outil ; le tableau l’omet donc.

Un éditeur absent du tableau fonctionne tout de même avec `--kind` et `--base-url` ; voir
[Ajouter un fournisseur](/fr/how-to/add-a-provider/) pour savoir quels outils lisent chaque type.
Pour ce que chaque outil peut faire une fois lancé, voir
[Outils pris en charge et profondeur d’intégration](/fr/reference/supported-tools/).
