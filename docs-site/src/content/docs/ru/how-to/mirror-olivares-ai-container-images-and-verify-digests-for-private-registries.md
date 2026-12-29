---
title: Зеркалирование контейнерных образов Olivares AI и проверка digest для приватных реестров
description: >-
  Получите неизменяемый SHA-256 digest контейнерного образа Olivares AI, проверьте
  бесключевую подпись Cosign, SPDX SBOM, OpenVEX и SLSA-provenance, перенесите
  образ с аттестациями в приватный реестр и разворачивайте по digest.
---

Чтобы зеркалировать контейнерные образы Olivares AI в приватный реестр без нарушения проверки цепочки поставок, преобразуйте тег релиза в неизменяемый `@sha256:<digest>` в Docker Hub или GHCR, проверьте бесключевую подпись Sigstore, `spdxjson` SBOM, `openvex` и SLSA-provenance по этому digest, скопируйте образ вместе с подписями и аттестациями командой `cosign copy`, убедитесь в побайтовом совпадении digest в приватном реестре и разворачивайте строго по `@sha256:<digest>`.

> Стандартное зеркалирование из Docker Hub или GHCR доступно для любого релиза Olivares AI. Усиленные контейнерные архивы FIPS 140-3 и STIG (поставляются через `licenses.olivares.ai` для `docker load`, только `linux/amd64`) являются артефактами Olivares AI Business. Полностью изолированная (air-gapped) установка с подписанным офлайн-пакетом и ключом cosign, контролируемым оператором, требует Olivares AI Enterprise (см. [Установка в air-gapped окружении](/ru/how-to/air-gap-install/)).

## Предварительные требования

- Установленные `curl`, `crane`, `cosign` и `slsa-verifier` на доверенной станции подготовки или CI-раннере с исходящим доступом к GitHub, Sigstore Rekor и исходному реестру.
- Учётные данные для публикации (`docker login` или `crane auth login`) в вашем приватном OCI-реестре (например, `registry.internal.example/platform/olivares`).
- Совместимый с OCI 1.1 приватный реестр (например, Harbor, GitLab Container Registry, AWS ECR, Artifact Registry или Azure Container Registry), поддерживающий хранение подписей и аттестаций Cosign рядом с мультиархитектурными манифестами.

## Исходные реестры и координаты образов

Olivares AI публикует идентичные мультиархитектурные образы (`linux/amd64` с требованием `x86-64-v2` и `linux/arm64`) в двух публичных реестрах:

| Реестр | Координата | Примечания |
|---|---|---|
| Docker Hub (основной) | `docker.io/olivaresai/olivares:<version>` | Официальный адрес загрузки; на анонимные загрузки действуют лимиты Docker Hub. |
| GHCR (резервный / сборочный) | `ghcr.io/olivaresai/olivares:<version>` | Идентичный SHA-256 digest, подписи и аттестации (скопированы через `cosign copy`); без лимитов на анонимные загрузки публичных образов. |
| Усиленные варианты (Business) | `licenses.olivares.ai` (архивы `docker load`) | Только `linux/amd64`; подписанные контейнерные архивы FIPS 140-3 и STIG распространяются в составе Olivares AI Business вместо публичных тегов реестра. |

Теги релизов **не содержат префикса `v`** (например, `<MAJOR.MINOR.PATCH>`, а не `v<version>`).

## 1. Получите тег релиза и неизменяемый SHA-256 digest

Никогда не проверяйте изменяемый тег с последующим отдельным копированием по тегу. Сначала преобразуйте тег релиза в неизменяемый digest мультиархитектурного индекса:

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# Резервный источник с идентичным digest при лимитах Docker Hub:
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. Проверьте подпись, SBOM, OpenVEX и SLSA-provenance

Перед переносом в приватный реестр проверьте полученный digest по идентификатору релизного workflow GitHub Actions:

```bash
IDENTITY="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag"
ISSUER="https://token.actions.githubusercontent.com"

cosign verify "$REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "$tag"
```

Каждая команда должна завершиться с кодом `0`. Аттестации `spdxjson` и `openvex` соответствуют релизному SBOM (`olivares.spdx.sbom.json`) и OpenVEX (`olivares.vex.openvex.json`), привязанным к digest образа.

## 3. Зеркалируйте образ, подписи и аттестации по digest

Используйте `cosign copy`, чтобы перенести мультиархитектурный индекс, слои, подписи Cosign и аттестации в приватный реестр единой операцией с сохранением точного digest:

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

Убедитесь, что digest зеркалированного манифеста полностью совпадает с исходным, и повторно проверьте подпись Cosign непосредственно по ссылке в приватном реестре:

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. Закрепите и разверните по digest

Указывайте во всех манифестах развёртывания `$MIRROR_REF` (`@sha256:<digest>`), никогда не используйте плавающие теги:

| Цель | Конфигурация |
|---|---|
| Docker Compose (`deploy/compose/.env`) | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` с `imagePullSecrets` |
| Helm-чарт Olivares AI Business | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

Оставьте переменную `OLIVARES_TOOL_RELEASE_CHECK` не заданной (по умолчанию отключена), чтобы работающий движок не выполнял исходящих проверок версий инструментов внутри вашей приватной сети.

## 5. Допуск цепочки поставок и принудительное применение во время работы

Учитывайте, как зеркалирование и закрепление по digest связаны с моделью безопасности Olivares AI:

- **Допуск образов работает deny-closed:** если контроллер допуска Kubernetes проверяет подписи Cosign и `@sha256:<digest>` в вашем приватном реестре, неподписанный или изменённый образ блокируется до запуска пода.
- **Наблюдение и принудительное применение во время работы:** после запуска наблюдение Olivares AI (коллекторы и приём событий аудита) выполняется вне критического пути, тогда как хуки принудительного применения через движок (например, хук Claude Code) при недоступности движка срабатывают **deny-closed**. Зеркалирование проверенных образов во внутренний отказоустойчивый реестр не позволяет лимитам Docker Hub или внешним сбоям сорвать замену узла или перезапуск пода.

## Сводка проверок

| Шаг | Команда | Ожидаемый результат |
|---|---|---|
| Равенство digest | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | Код возврата `0` (точное совпадение SHA-256) |
| Подпись в зеркале | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Бесключевая подпись подтверждена в приватном реестре |
| SBOM в зеркале | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Аттестация SPDX подтверждена в приватном реестре |
| Список архитектур | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | Выводит `linux/amd64` и `linux/arm64` |

## Устранение неполадок

| Симптом | Вероятная причина | Решение |
|---|---|---|
| `TOOMANYREQUESTS` от Docker Hub | Достигнут лимит анонимных загрузок на `docker.io`. | Выполните `docker login` или переключите `SOURCE_REPO` на `ghcr.io/olivaresai/olivares` (идентичный digest). |
| `cosign verify` не проходит в приватном реестре после копирования | Использовались `docker pull`/`docker push` или `crane copy`, которые не переносят теги подписей и аттестаций Cosign. | Используйте `cosign copy "$REF" "$PRIVATE_REPO:$tag"` для совместного переноса образа, подписей и аттестаций. |
| Digest изменяется после отправки в приватный реестр | Docker пережал слои или преобразовал мультиархитектурный индекс в одноплатформенный манифест. | Не используйте `docker pull`/`docker push` для зеркалирования; применяйте `cosign copy`, сохраняющий индексный OCI digest. |
| `cosign verify` сообщает о несовпадении идентификатора сертификата | Тег в `--certificate-identity` содержит лишний префикс `v` или не совпадает с `$tag`. | Убедитесь, что `$tag` без префикса `v` и точно соответствует тегу релиза на GitHub. |
| Приватный реестр отклоняет OCI referrer-артефакты | Устаревший реестр не поддерживает теги Cosign или OCI 1.1 referrers. | Обновите реестр или включите поддержку OCI-артефактов / Cosign для целевого репозитория. |

## Операционный чек-лист

- Тег исходного релиза преобразован в неизменяемый `@sha256:<digest>` до начала проверок.
- Бесключевая подпись Cosign, `spdxjson` SBOM, `openvex` и `slsa-verifier` завершились с кодом `0`.
- Образ, подписи и аттестации перенесены командой `cosign copy` (без повторной отправки через `docker push`).
- Digest в приватном реестре совпал с исходным и повторно прошёл проверку подписи напрямую в приватном реестре.
- Все конфигурации Docker Compose, Kubernetes и Helm ссылаются на `@sha256:<digest>`, а переменная `OLIVARES_TOOL_RELEASE_CHECK` не задана.
