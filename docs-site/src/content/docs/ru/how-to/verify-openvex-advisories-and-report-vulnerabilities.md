---
title: "Проверка уведомлений OpenVEX, SBOM и сообщение об уязвимостях"
description: >-
  Полное руководство по проверке подписей релизов Olivares AI, SBOM в форматах
  SPDX и CycloneDX и заявлений о достижимости OpenVEX в CI, а также по
  ответственному раскрытию уязвимостей согласно SECURITY.md.
---

Все редакции используют единый процесс криптографической проверки и координированного раскрытия уязвимостей: **Olivares AI Community** (бесплатная базовая редакция под AGPL-3.0) публикует подписанные контрольные суммы, аттестацию SLSA Build L3, SBOM в формате SPDX и документы OpenVEX в публичных релизах, тогда как **Olivares AI Engineer** добавляет реестр и перечень артефактов агентов, а **Olivares AI Business** добавляет встроенные API доказательств соответствия (включая AIBOM моделей в CycloneDX 1.6 и ИИ-профиле SPDX 3.0.1) поверх того же проверяемого конвейера сборки.

## 1. Артефакты обеспечения безопасности релиза

Каждый стандартный релиз Olivares AI публикует следующие проверяемые артефакты:

| Артефакт | Назначение | Способ проверки |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | Манифест SHA-256 для архивов, пакетов и установщиков | `cosign verify-blob` (Sigstore без ключа) + `sha256sum --check` |
| `multiple.intoto.jsonl` | Происхождение сборки SLSA Build L3 | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | Перечень компонентов ПО (SPDX JSON) | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | Заявление OpenVEX на основе анализа достижимости | `cosign verify-attestation --type openvex` |
| Контейнерный образ (`@sha256:…`) | Подписанный OCI-образ в GHCR и Docker Hub | `cosign verify` с фиксацией по дайджесту |

Всегда фиксируйте контейнерные образы и команды проверки по неизменяемому дайджесту (`@sha256:…`), а не только по изменяемому тегу.

## 2. Проверка подписей и контрольных сумм в CI

В конвейерах CI проверяйте подпись `checksums.txt` по OIDC-идентификатору GitHub Actions проекта до использования любых загруженных бинарных файлов или пакетов:

```bash
set -euo pipefail

cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt

sha256sum --check --ignore-missing checksums.txt
```

Для контейнерных развёртываний определите дайджест и проверьте подпись образа и происхождение SLSA:

```bash
IMAGE="docker.io/olivaresai/olivares"
TAG="<release-tag>"
DIGEST="$(crane digest "${IMAGE}:${TAG}")"
REF="${IMAGE}@${DIGEST}"

cosign verify "${REF}" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

slsa-verifier verify-image "${REF}" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "${TAG}"
```

## 3. Проверка и использование SBOM в форматах SPDX и CycloneDX

Olivares AI прикладывает `olivares.spdx.sbom.json` к каждому релизу и аттестует его к дайджесту контейнерного образа. Проверьте аттестацию в CI и извлеките полезную нагрузку:

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

Если вашему сканеру уязвимостей или процессу закупок наряду с SPDX требуется **CycloneDX 1.6** (`cyclonedx-json@1.6`), сформируйте CycloneDX SBOM напрямую из проверенного дайджеста образа с помощью `syft`:

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. Использование заявлений об уязвимостях OpenVEX

Olivares AI формирует `olivares.vex.openvex.json` с помощью анализа достижимости по графу вызовов Go (`govulncheck -format openvex`). Если CVE зависимости присутствует в `go.mod` или образе, но недостижима в скомпилированном графе вызовов, документ OpenVEX фиксирует `status: "not_affected"` с обоснованием `vulnerable_code_not_in_execute_path`.

### Проверка аттестации OpenVEX

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### Фильтрация результатов сканера с помощью OpenVEX

Передайте проверенный документ OpenVEX сканеру в CI, чтобы подавить недостижимые транзитивные CVE с проверяемым обоснованием:

```bash
# Пример с Trivy: сканирование проверенного SPDX SBOM с применением OpenVEX
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# Просмотр заявлений, где status != not_affected
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. Сообщение об уязвимостях согласно SECURITY.md

Если вы обнаружили уязвимость безопасности в Olivares AI, следуйте процедуре координированного раскрытия, опубликованной в `SECURITY.md` и машиночитаемо объявленной по адресу [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt) (RFC 9116):

- **Закрытый канал**: направляйте отчёты на адрес **`security@olivares.ai`**. **Не** открывайте публичные issue, pull request или обсуждения на GitHub при подозрении на уязвимость.
- **Шифрование**: если вы хотите зашифровать сообщение, запросите PGP-ключ по адресу `security@olivares.ai` до отправки конфиденциальных деталей.
- **Что указать в отчёте**:
  - Чёткое описание проблемы и её влияния на безопасность.
  - Затронутые компоненты и точную версию или коммит (`olivares version`).
  - Минимальные шаги воспроизведения, proof of concept и соответствующую конфигурацию.
  - Предлагаемые меры устранения (если есть).
- **Поддерживаемые версии**: исправления безопасности вносятся в `main` и выходят в следующем подписанном релизе `1.x`. Предыдущие релизы не получают патчей; обновляйтесь до актуального релиза.
- **Целевые сроки координированного раскрытия** (ориентиры проекта с одним сопровождающим, не договорной SLA):
  - **Подтверждение получения**: в течение 3 рабочих дней.
  - **Первичная оценка / триаж**: в течение 10 рабочих дней.
  - **Окно раскрытия**: до 90 дней с момента подтверждения (сокращается при более раннем выходе исправления или продлевается по взаимному согласию для сложных случаев).
- **Safe harbor**: `SECURITY.md` закрепляет добросовестный safe harbor для исследователей, которые действуют в рамках области проверки, тестируют только собственные или авторизованные системы и предоставляют разумный срок на исправление до публичного раскрытия.

## Связанные руководства

- [Проверка загруженных файлов](/ru/how-to/verify-a-release/)
- [Усиление безопасности](/ru/how-to/security-hardening/)
- [Доверие и закупки](/ru/explanation/security/trust-and-procurement/)
