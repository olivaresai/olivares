---
title: "Рецепт: политики deny-closed (Cedar / OPA)"
description: >-
  Подключите точку принятия решений (PDP), работающую только на ограничение:
  forbid-наложение Cedar или OPA-политику с permit-by-default, проверенную и
  прогнанную в dry-run перед публикацией: правила, которые только отнимают
  доступ.
sidebar:
  order: 1
---

**Редакция:** создание и изменение собственных политик Cedar, включая permit и forbid, требует Olivares AI Business. Olivares AI Community продолжает применять сохранённые политики, пользовательские роли и ограниченные права; чтение и отзыв остаются доступны. `DELETE /v1/m/governance/pdp/active?engine=cedar` отключает только авторскую политику Cedar и сохраняет историю, управляемые права и принятые политики. Встроенные роли, штатные правила запрета и аварийная остановка остаются в Olivares AI Community. Внешний PDP в этом рецепте только ограничивает доступ; авторские Cedar permit могут предоставлять доступ в пределах своей области. Выбор этого внешнего движка (`OLIVARES_PDP_ENGINE`, файл Cedar или OPA) требует Olivares AI Business: Olivares AI Community отказывается запускаться, если движок выбран.

**Цель:** добавить ограничения на основе атрибутов поверх RBAC с
deny-by-default, например, «никто не просматривает список ключей провайдеров,
что бы ни говорила его роль».

Один инвариант, который нужно держать в голове: PDP сервера **только
ограничивает**. Решение составляется как RBAC ∩ нативный ABAC ∩ внешний PDP: он
никогда не может выдать то, что отклоняет ролевая модель
([модель](/ru/how-to/govern-and-approve/#шов-политики-abacpdp-только-ограничивает)).
**Опубликованная** политика работает иначе: её правила `permit` выдают доступ,
поэтому пишите здесь только правила `forbid`.

## Cedar (встроенный, основной)

Выберите движок и укажите ему путь к файлу политики, затем перезапустите:

```bash
OLIVARES_PDP_ENGINE=cedar
OLIVARES_PDP_CEDAR_FILE=/etc/olivares/policy.cedar
```

Напишите **forbid-наложение**: RBAC уже принял решение, а ваши правила `forbid`
вычитают:

```cedar
// Никто не просматривает список ключей провайдеров, независимо от роли.
forbid(principal, action == Action::"models:keys:read", resource);

// Claude Code не запускает эти команды. Команда определяется по первому слову:
// это остановит и "terraform plan", но не "cd infra && terraform apply".
forbid(principal, action == Action::"claude.tool.use:use", resource)
  when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };
```

Два факта об авторинге:

- Правило `permit` не нужно: в файле политик сервера оно ничего не добавляет, а
  в опубликованной политике даёт своё действие всем, кого называет, независимо
  от роли. `permit(principal, action, resource);` дало бы всем все разрешения.
- `resource.kind` всегда присутствует во входных данных решения. Любой другой
  атрибут нужно защищать проверкой `has`, например `resource has tool`:
  `forbid`, который читает атрибут, отсутствующий в запросе, отклоняет этот
  запрос.

## OPA (по HTTP)

```bash
OLIVARES_PDP_ENGINE=opa
OLIVARES_PDP_OPA_URL=http://opa.internal:8181
OLIVARES_PDP_OPA_PATH=olivares/allow
OLIVARES_PDP_OPA_TOKEN=<bearer-reference>     # optional
```

`OLIVARES_PDP_OPA_PATH` называет пакет и правило: сервер запрашивает у OPA `/v1/data/olivares/allow`. Пишите Rego в режиме **permit-by-default**:

```rego
package olivares

default allow := true

allow := false if {
  input.permission == "models:keys:read"
}
```

`true` = нет ограничения. `false`, отсутствующий результат или **любая ошибка
транспорта либо ответ не-2xx срабатывают на закрытие (fail closed)** — запрос
отклоняется, а не остаётся молча неуправляемым.

## Проверка, dry-run, публикация

Модуль governance предоставляет жизненный цикл политики, чтобы плохая политика
никогда не попадала вслепую:

```bash
# policy.cedar is the Cedar policy above; jq 1.6 or newer builds the JSON bodies.
# Compile-check the source:
curl -ks -X POST "$BASE/v1/m/governance/pdp/validate" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar '{engine:"cedar",$source}')"

# Pre-flight a decision WITHOUT audit side effects:
curl -ks -X POST "$BASE/v1/m/governance/pdp/dry-run" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar --argjson request '{"principal":{"kind":"user","id":"u1"},"permission":"models:keys:read","resource":{"kind":"keys"}}' \
        '{engine:"cedar",$source,$request}')"

# Then publish (policy-admin permission):
curl -ks -X POST "$BASE/v1/m/governance/pdp/publish" …
```

`GET /v1/m/governance/pdp/versions` перечисляет то, что развёрнуто;
`POST /v1/m/governance/pdp/explain` объясняет решение.

## Проверьте свойства безопасности

- Перезапуститесь с **некорректным** файлом политики: сервер отказывается
  запускаться и пишет причину в журнал. Без настроенной политики он не
  работает никогда.
- Каждое ограничение, которое применяет PDP, **аудируется** — проверьте ledger
  после отклонённого запроса.

## Заметки

- Политики версионируются и публикуются, а не редактируются «на лету» в
  продакшене — относитесь к публикации как к изменению, прошедшему ревью.
- Для действий, требующих одобрения (а не отклонения), смотрите
  [одобрения HITL](/ru/how-to/cookbook/hitl-approvals/).
