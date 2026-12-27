<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI — один ИИ-сервер для нескольких человек: семьи, небольшой команды или компании.** Установите его один раз на машину с Linux, и каждый работает с Claude Code, Antigravity, OpenCode, Codex или локальной моделью из браузера.

У каждого свой вход, свои учётные записи и сессии. Работа продолжается, когда вы закрываете ноутбук, и вернуться к ней можно с телефона.

[![версия](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=%D0%B2%D0%B5%D1%80%D1%81%D0%B8%D1%8F)](https://github.com/olivaresai/olivares/releases/latest)
[![лицензия: AGPL-3.0](https://img.shields.io/badge/%D0%BB%D0%B8%D1%86%D0%B5%D0%BD%D0%B7%D0%B8%D1%8F-AGPL--3.0-28282B)](../../LICENSING.md)
[![вопросы: Discussions](https://img.shields.io/badge/%D0%B2%D0%BE%D0%BF%D1%80%D0%BE%D1%81%D1%8B-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · **Русский** · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Сессия Claude Code в консоли Olivares AI. Она исправила запоздалое предупреждение о сертификате, изменила два файла Go и запустила тесты. Справа показаны два её субагента, на боковой панели ещё три сессии.">
</picture>

<sub>Сессия Claude Code в Olivares AI. Инструмент, правки и тесты настоящие; слова модели написаны по сценарию.</sub>

</div>

## Установка

На сервере с Linux:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Первая команда устанавливает подписанный пакет и запускает службу. Вторая выводит одноразовый токен настройки.

1. Откройте `https://<сервер>:8443` на любом компьютере. Браузер один раз предупредит вас, потому что сервер сам подписывает свой сертификат: на странице `https://<сервер>:8443/trust` показано, как ему доверять. Если на сервере есть межсетевой экран, откройте порт 8443.
2. Вставьте токен и создайте администратора.
3. В разделе **Инструменты ИИ** установите инструмент и войдите в него. Ключ API или локальная модель добавляются в разделе **Провайдеры**.
4. В разделе **Сессии** выберите папку и начните.

Проверено на AlmaLinux, Rocky Linux и RHEL 10, Fedora 44 и 45, Debian 12 и 13, Ubuntu 24.04 и 26.04 и openSUSE Leap 16 (для неё есть [отдельные шаги](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**Другие способы:** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/ru/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [репозитории apt, dnf и apk](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [готовый образ сервера](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [из исходного кода](../INSTALL-OTHER-WAYS.md#from-source) · [все способы](../INSTALL-OTHER-WAYS.md)

## Чем он отличается от инструмента, запущенного через `npx`

- **Linux изолирует каждую сессию.** У каждой свои пространства имён пользователя, сети и процессов, а поверх них Landlock и seccomp. Если сервер не может это настроить, сессия не запускается.
- **Ваши ключи API никогда не попадают к агенту.** Ключ остаётся на сервере. Агент получает токен, который действует только для его собственной сессии.
- **Один сервер для нескольких человек и инструментов разных производителей.** Число людей не ограничено. Начните в Claude Code и продолжите в OpenCode или Codex: новая сессия начинается со сводки первой, и её можно отредактировать.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Мы устанавливаем каждый инструмент без изменений — от его издателя или из ACP Registry. GLM Agent — проект сообщества, а не продукт Z.ai. Локальные модели работают через Ollama, vLLM, llama.cpp или LM Studio. Рядом с агентом у вас есть терминалы на сервере, файлы, diff каждого изменения и Git вплоть до pull request. Вы отвечаете на его вопросы из браузера, один переключатель останавливает все сессии, а подписанный журнал хранит всё, что было выполнено. [Что умеет каждый инструмент](https://docs.olivares.ai/ru/reference/supported-tools/).

## Чего он не делает

- **У него нет собственного ИИ.** Вы используете свои подписки, ключи API или свои модели и платите их производителям напрямую.
- **На macOS и Windows он сам по себе не запускает сессии.** Там нужен Docker Desktop или WSL 2.
- **Это не межсетевой экран.** Сессия может обращаться туда, куда её пускает ваша сеть, кроме самого сервера.
- **Он не скрывает личный вход от самого инструмента.** Когда вы входите в Claude Code со своей подпиской, эти данные хранятся в вашей личной папке на сервере, как хранились бы на ноутбуке.
- **Это не самый быстрый путь для одного человека с одним ноутбуком.** Для этого используйте сам инструмент производителя.

## Редакции

- **Olivares AI Community**, бесплатная, с открытым кодом: всё, что описано на этой странице.
- **Olivares AI Engineer**, 19 долларов США в месяц: много сессий на одном экране, общие провайдеры и папки, правила, skills, знания и лимиты использования.
- **Olivares AI Business**, 99 долларов США в месяц: вход через корпоративную учётную запись, отделы, расходы по людям и материалы для аудита.

Цена указана за сервер, а не за человека. [Сравнить](https://olivares.ai/ru/pricing). Для нескольких организаций или площадки без интернета есть Olivares AI Enterprise, по договору.

## Спросите или расскажите, где всё остановилось

- Вопрос или застрявшая установка: [Discussions](https://github.com/olivaresai/olivares/discussions)
- Ошибка: [откройте issue](https://github.com/olivaresai/olivares/issues/new/choose)
- Уязвимость: сообщите приватно, как описано в [`SECURITY.md`](../../SECURITY.md)

## Ещё

[Быстрый старт](https://docs.olivares.ai/ru/start/quickstart/) · [Документация](https://docs.olivares.ai/ru/) · [Модель безопасности](https://docs.olivares.ai/ru/explanation/security/security-model/) · [Архитектура](../ARCHITECTURE.md) · [Планы](../ROADMAP.md) · [Изменения](../../CHANGELOG.md) · [Участвовать](../../.github/CONTRIBUTING.md) · [Поддержать](https://github.com/sponsors/olivaresai)

Olivares AI Community не требует лицензионного ключа и не отправляет телеметрию. Сервер и консоль — под AGPL-3.0; SDK, коннекторы и клиенты — под Apache-2.0 ([лицензии](../../LICENSING.md)). Поставляется без гарантий ([отказ от ответственности](../../DISCLAIMER.md)).
