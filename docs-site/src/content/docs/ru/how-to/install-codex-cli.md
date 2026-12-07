---
title: Установка Codex CLI
description: >-
  Установите или проверьте официальный OpenAI Codex CLI с помощью Olivares AI, запишите результат
  зондирования, создайте управляемую конфигурацию и запустите или остановите управляемую сессию.
---

Olivares AI устанавливает **официальный Codex CLI**. Он не включает собственную копию Codex и не
заменяет `codex`.

## 1. Установка или проверка

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI берёт Codex из релизов официального репозитория `openai/codex` на GitHub. Для `latest`
и `stable` он читает релиз, который GitHub называет последним. Он загружает архив для платформы и
перед размещением чего-либо сравнивает его SHA-256 с хешем из файла контрольных сумм самого релиза
(`codex-package_SHA256SUMS`). Установочный скрипт вендора он никогда не запускает. Версия, которую
официальные релизы не называют стабильным релизом, отклоняется с ошибкой `version_unknown`.

В квитанции записываются версия, хеш полученного объекта, зондирование `--version` и класс
проверки `github-release-sha256`. Зондирование не является аутентификацией. Наличие
`~/.codex/auth.json` сообщается только как наличие файла.

**Класс проверки.** Сравнение SHA-256 показывает, что архив — тот, который указан в официальном
релизе. Это не подпись издателя, и квитанция так её не называет. Бинарный файл Codex, уже
имеющийся на хосте, устанавливать не нужно: `detect` находит его, зондирует `--version`, и
Olivares AI им управляет.

Предлагается Linux на amd64 и arm64. macOS и Windows на этом этапе не предлагаются.

## 2. Управляемая конфигурация

Управление файлами политик (`olivares codex managed-config`) требует **Olivares AI
Engineer** (в Olivares AI Community команда завершается с кодом `9`):

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` — слой, который нельзя переопределить. `managed_config.toml` содержит
значения по умолчанию. Таблицу того, что можно принудительно применить и что можно только
наблюдать, см. в разделе [Интеграция Codex](/ru/how-to/integrations/codex/).

## 3. Запуск и остановка

Движок может использовать управляемую установку или свой `PATH`. Чтобы явно выбрать официальный
бинарный файл:

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

Если эта переменная не задана, среда выполнения сессий использует самую новую проверенную
управляемую установку, затем `codex` из `PATH` движка. Программа определяется в момент запуска.

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

Создание и остановка проходят через API сессий и оставляют запись управляемого запуска. CLI сам не
запускает Codex.

Остальные правила эксплуатации: [Управлять сессией провайдера](/ru/how-to/operate-provider-sessions/).
