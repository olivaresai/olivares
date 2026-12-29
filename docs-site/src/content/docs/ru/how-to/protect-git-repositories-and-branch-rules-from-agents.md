---
title: "Защита Git-репозиториев и правил веток от ИИ-агентов"
description: >-
  Не допускайте force-push, обхода защиты веток, подмены CI-воркфлоу и
  отравления .git/config и хуков автономными ИИ-агентами с помощью git guard,
  изолированных worktree и управляемой Git-публикации Olivares AI.
---

Чтобы защитить Git-репозитории и правила веток от автономных ИИ-агентов, объедините четыре механизма контроля движка Olivares AI: изолируйте правки агента в выделенных Git worktree (`olivares session start --worktree`) с ограниченными режимами монтирования рабочего пространства, держите активным встроенный `gitguard` против отравления `.git/config` и хуков Git, проверяйте недоверенные конфигурации агентов в репозитории (`olivares agent workspace project-config`) и направляйте все удаленные push, pull request и merge через модуль `gitpublish`, чтобы токены форджа оставались запечатанными на сервере, а force-push, запись в защищенные ветки, правка CI-воркфлоу и утечки секретов отклонялись до отправки.

## Возможности редакций для защиты репозиториев и веток

| Возможность | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| Режимы монтирования рабочего пространства (`rw`, `ro`, `write_no_delete`) и `--subpath` | Включено | Включено | Включено |
| Классификация содержимого рабочего пространства (`--dlp label`, `--dlp deny`) | Не включено | Включено | Включено |
| Изолированные Git worktree (`--worktree`, `--worktree-from`) и просмотр закоммиченного diff (`olivares session diff`) | Включено | Включено | Включено |
| Перехват `gitguard` (белый список `.git/config`, изоляция хуков, `olivares git trust`) | Включено | Включено | Включено |
| Проверка недоверенных конфигураций агентов репозитория (`project-config`, `approve-project-config`) | Включено | Включено | Включено |
| Управляемая Git-публикация (модуль `gitpublish`: push под префиксом, compare-and-swap lease, защита CI-путей, сканирование секретов, PR, merge) | Включено | Включено | Включено |
| Дрейф карты доступа и security findings по Git-коннекторам | Не включено | Включено | Включено |
| Внешние строго ограничивающие политики Cedar/OPA для действий `gitpublish`, настраиваемые уровни согласования и экспорт аудита в SIEM | Не включено | Не включено | Включено |

## 1. Изолируйте правки агентов в worktree и ограничьте чувствительные пути

Сначала ограничьте область диска, к которой агент вообще может прикасаться, еще до запуска первой команды.

### Зарегистрируйте рабочее пространство с минимальными правами монтирования

При регистрации каталога репозитория запретите удаление и сузьте файловый API до нечувствительных подпутей:

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

Значения `label` и `deny` параметра `--dlp` включают классификацию содержимого, которая входит в Olivares AI Engineer и Olivares AI Business. В Olivares AI Community папки регистрируются без неё, с `--dlp off`.

- `--mode write_no_delete` позволяет сессиям создавать и изменять файлы, но запрещает удаление, переименование и перемещение. Для анализа только на чтение используйте `--mode ro`.
- `--subpath` ограничивает файловый API рабочего пространства указанными относительными подпутями (можно повторять), оставляя чувствительные каталоги вне зоны доступа.
- `--dlp deny` блокирует чтение, сработавшее по правилам DLP рабочего пространства, и записывает каждую попытку в аудит.

### Запускайте изменяющие сессии в изолированных Git worktree

Всегда запускайте сессии с записью файлов с флагом `--worktree` (и при необходимости `--worktree-from <commit-or-branch>`):

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

Движок создает отдельный worktree на новой ветке, не затрагивая зарегистрированный чекаут рабочего пространства и целевую ветку. Перед публикацией проверьте закоммиченный diff worktree через CLI или API:

```bash
olivares session diff <session-ref>
```

## 2. Блокируйте отравленные `.git/config`, хуки и конфигурации агентов

Поскольку несколько сессий и пользователей на сервере могут работать под одной системной учетной записью, штатная проверка владения `safe.directory` в Git не мешает агенту записать вредоносный фильтр в `.git/config`, алиас, credential helper или хук, который выполнится при следующем вызове `git` человеком.

### Как `gitguard` защищает каждый вызов Git

В Olivares AI Community и старших редакциях каждая команда `git` в терминале пользователя и в собственных Git-операциях движка проходит через бинарный файл `gitguard` (расположенный первым в `PATH` и смонтированный поверх настоящего `git` и exec-пути Git в пространстве имен монтирования).

| Категория | Поведение `gitguard` |
| --- | --- |
| **Разрешено без подтверждения** | Стандартные ключи формата репозитория, идентичность коммита (`user.name`, `user.email`), отслеживание веток, `core.worktree` внутри зарегистрированного каталога, точные записи фильтра `git lfs install --local` и удаленные репозитории по `http`, `https`, `ssh`, `git` или обычным локальным путям. |
| **Запрещено до подтверждения человеком** | Пользовательские фильтры, алиасы, хуки, транспортные хелперы `file://` или `ext::`, URL/хосты/пути, начинающиеся с `-`, перезаписи URL или нечитаемые файлы конфигурации. |
| **Заблокировано навсегда** | Любой `.git/config`, включающий другой файл (`include.path` / `includeIf.*`). Никакое подтверждение не может его разрешить (`409 git_repository_cannot_be_accepted`). |
| **Закреплено на уровне команды (`GIT_CONFIG_COUNT`)** | `core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper`, `http.proxy`, `http.extraHeader` и `protocol.ext.allow=never` принудительно задаются из собственной конфигурации человека. В общих записываемых каталогах `core.hooksPath` фиксируется в `/dev/null`. |

Когда `gitguard` отклоняет репозиторий, проверьте указанные ключи или хуки и подтвердите точный SHA-256-дайджест только из авторизованной человеческой учетной записи:

```bash
olivares git trust /srv/projects/app/.git
# При необходимости отозвать подтверждение позже:
olivares git trust /srv/projects/app/.git --undo
```

API-токены, учетные данные сессии, делегированные учетные данные и идентификаторы агентов отклоняются с ошибкой `403 git_trust_person_only`. Любая последующая правка `.git/config` или хуков меняет дайджест и мгновенно аннулирует доверие (`409 git_repository_changed`), с записью `sessions.git_trust.accept` и `sessions.git_trust.undo` в журнал аудита.

### Проверяйте недоверенные конфигурации агентов репозитория

Перед стартом сессии движок проверяет конфигурации агентов в репозитории (`settings.json` в папке `.claude`, `.mcp.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/`, `opencode.json`, `.opencode/`) на ключи, способные запускать программы или перенаправлять трафик. При обнаружении таких ключей запуск возвращает `409`, пока человек не проверит и не утвердит точный хеш:

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

Утверждение отклоняет идентификаторы агентов и записывает `sessions.workspace.approve-project-config` в журнал аудита.

## 3. Предотвращайте force-push и обход защиты веток через `gitpublish`

Не размещайте токены отправки форджа внутри сессий агентов или окружения раннеров. Используйте модуль `gitpublish` (входит в Olivares AI Community и включен по умолчанию при свежей установке; если выключен, включите командой `olivares modules on gitpublish`).

### Запечатайте учетные данные форджа на сервере

Привяжите remote к рабочему пространству, чтобы токен хранился запечатанным в движке и никогда не попадал ни в одну сессию:

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

Поддерживаемые значения `--kind`: `github`, `gitlab`, `gitea`, `forgejo` и `git` (только push).

### Серверные гарантии защиты веток и истории в `gitpublish`

Перед отправкой любого удаленного изменения `gitpublish` проверяет полномочия вызывающего, правила цели и preflight-проверки хоста в режиме fail-closed:

| Защита | Поведение при проверке | Код отказа |
| --- | --- | --- |
| **Защита ветки по умолчанию** | Отклоняет push в ветку по умолчанию форджа. | `422 default_branch_refused` |
| **Проверка защищенной ветки** | Запрашивает статус защиты ветки у форджа; отклоняет защищенные ветки и закрывается по fail-closed при сбое запроса. | `422 protected_branch_refused` |
| **Ограничение префиксом ветки** | Push допустим только под `push_prefix` цели (например, `olivares/`) и никогда в настроенные `merge_bases`. | `422 ref_not_allowed` |
| **Lease против force-push** | Требует `--expected-old`, совпадающий с текущим SHA ветки (пустое значение бронирует только отсутствующую ветку), блокируя слепую перезапись истории. | `409 stale_lease` |
| **Защита путей CI-воркфлоу** | Отклоняет push или pull request, изменяющие защищенные пути CI (например, `.github/workflows/` или `.gitlab-ci.yml`). | `422 workflow_change_refused` |
| **Сканирование секретов в коммите** | Проверяет каждый коммит, который отправил бы push, а не только последний, на учетные данные (`secret.credential`) до того, как у кого-либо запросят одобрение. Отказ называет каждый файл и коммит. Исправьте или перепишите этот коммит: если убрать учетные данные в более позднем, они останутся в истории. Коммит, который уже есть в удаленном репозитории, не меняйте, а обновите ветку из удаленного репозитория. | `403 secret_detected` |
| **Закрепление SHA при merge и SoD** | `olivares gitpublish merge` требует `--expected-head`, равный проверенному SHA, право `gitpublish:merge:admin` с AAL3 и запрещает сливать PR, который собственная сессия вызывающего опубликовала после одобрения. | `409 head_mismatch`, `403 separation_of_duty` |

### Выполняйте push, создание PR и merge через управляемые intent

```bash
# 1. Отправить точный коммит и дерево в ветку с префиксом через compare-and-swap lease
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. Открыть pull request в разрешенную базовую ветку
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. После ревью вторым человеком слить точно проверенный head SHA
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

В Olivares AI Business можно добавить правила Cedar `forbid` или политики OPA поверх действий `publication:push`, `publication:open_pull_request` и `publication:merge`.

## 4. Проверьте защиту репозитория и веток

1. **Проверьте отказ `gitguard`:** добавьте неподтвержденный `core.fsmonitor` или тестовый хук в тестовый репозиторий внутри зарегистрированного каталога и выполните `git status` в терминале. Убедитесь, что `gitguard` блокирует выполнение и выводит подсказку `olivares git trust`. Убедитесь, что API-токен не может вызвать `POST /workspaces/{ref}/git-trust` (`403 git_trust_person_only`).
2. **Проверьте ограничения веток и lease в `gitpublish`:** попробуйте выполнить push в `refs/heads/main` и подтвердите отказ (`422 ref_not_allowed` / `default_branch_refused`). Попробуйте push с неверным `--expected-old` и подтвердите `409 stale_lease`.
3. **Проверьте intent публикации и целостность журнала:**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## Часто задаваемые вопросы

### Может ли агент выполнить `olivares git trust`, чтобы одобрить собственный хук?

Нет. `POST /workspaces/{ref}/git-trust` и `olivares git trust` требуют вошедшего в систему пользователя-человека. Идентификаторы агентов, API-токены, учетные данные сессий и делегированные учетные данные отклоняются с ошибкой `403 git_trust_person_only`.

### Заменяет ли `gitpublish` правила защиты веток в GitHub, GitLab, Gitea или Forgejo?

Нет. Сохраняйте защиту веток и обязательное ревью людьми включенными на стороне форджа. `gitpublish` добавляет эшелонированную защиту со стороны Olivares AI: ограничивает push небазовым префиксом (`olivares/`), изолирует учетные данные от агента, блокирует правку CI-воркфлоу и утечки секретов, а также обеспечивает разделение обязанностей при merge.

### Что происходит, если удаленный push завершился по таймауту и его итог неизвестен?

`gitpublish` раздельно хранит запросы, наблюдения и подтверждения и никогда не повторяет вслепую неопределенный intent. Используйте `olivares gitpublish intents get <intent-id>` и `olivares gitpublish intents reconcile <intent-id>`, чтобы повторно опросить удаленный хост перед дальнейшими действиями.

### Защищает ли `gitguard` ручные команды `git`, запущенные вне Olivares AI?

Нет. `gitguard` защищает команды `git`, запускаемые внутри терминалов, сессий и операций worktree движка Olivares AI. Ручные команды `git`, выполненные на хосте вне Olivares AI, через `gitguard` не проходят.

## Следующие шаги

- [Справочник по управляемой Git-публикации](/ru/reference/modules/gitpublish/)
- [API среды выполнения сессий (worktree, конфигурация проекта и git guard)](/ru/reference/session-runtime-api/)
- [Рецепт: согласования human-in-the-loop](/ru/how-to/cookbook/hitl-approvals/)
- [Рецепт: политики deny-closed (Cedar / OPA)](/ru/how-to/cookbook/deny-closed-policies/)
