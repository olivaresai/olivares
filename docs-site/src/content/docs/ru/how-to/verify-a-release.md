---
title: Проверка того, что вы скачали
description: >-
  Проверьте подпись релиза, происхождение SLSA, SBOM и аттестации OpenVEX, прежде
  чем запускать его. Никогда не направляйте установщик напрямую в shell.
---

> Пакеты развёртывания предоставляются через канал Olivares AI Business; их публикация здесь не подтверждена. Перед использованием локального чарта проверьте пакет и издателя по инструкции канала. Пример манифеста использует файл Olivares AI Business `business-install.yaml`. Изолированная установка требует Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

Проверяйте каждый архив, пакет и контейнерный образ релиза Olivares AI по подписанному манифесту `checksums.txt`, SBOM, OpenVEX и SLSA provenance перед использованием.

Olivares AI работает на ваших хостах, поэтому первое, что вам следует сделать с
релизом, — это **доказать, что это именно тот релиз, который опубликовал проект**.
Релизы Olivares AI поставляются со всем необходимым для криптографической проверки:
подпись над контрольными суммами, аттестация происхождения SLSA, а также один SBOM (SPDX)
и один документ OpenVEX, оба аттестованные к образу контейнера, — все ссылаются **по
дайджесту, никогда по тегу**.

:::danger[Никогда не используйте `curl | bash`]
Не направляйте установщик в shell. Скачайте артефакты, **проверьте их** и только
затем запускайте. Шаги ниже описывают, как это сделать.
:::

## Что поставляется с релизом

| Артефакт | Что это |
|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 архивов, пакетов, установщика, `release-commit.txt` и `release-build-context.json`, с подписью и сертификатом cosign |
| `*_<os>_<arch>.tar.gz` | архив(ы) релиза |
| `olivares.spdx.sbom.json` | SBOM (SPDX) релиза, созданный из образа контейнера и аттестованный к нему по дайджесту |
| `olivares.vex.openvex.json` | OpenVEX релиза, аттестованный к образу контейнера по дайджесту |
| `*.intoto.jsonl` | происхождение SLSA Build L3 |
| образ контейнера | опубликован в GHCR и Docker Hub, проверяется и закрепляется по digest |
| исходники Helm-чарта | устанавливать из `./business-chart`; публикация в OCI не подтверждена (`publication-unverified`: из этого репозитория не публиковался) |

## Путь в одну команду

Репозиторий поставляется со скриптом `scripts/verify-release.sh`, который выполняет
всю цепочку: проверяет подпись над `checksums.txt`, заново вычисляет SHA-256 каждого
артефакта и проверяет происхождение SLSA. Его шаги SBOM и OpenVEX для каждого архива
отмечаются как пропущенные: релиз удостоверяет оба документа на образе контейнера (см. ниже).

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# Run it from the directory that holds the downloaded files.

# Default: keyless (Sigstore). Needs Rekor and Sigstore trusted-root material.
/path/to/olivares/scripts/verify-release.sh

# Pin the SLSA provenance to the latest (or a specific) source tag.
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
/path/to/olivares/scripts/verify-release.sh --source-tag "$tag"

# Key-based: only for files signed with a private key you control.
# Releases are signed keyless and do not publish a public key.
/path/to/olivares/scripts/verify-release.sh --key /path/to/your-cosign.pub

# Skip the SLSA provenance on purpose. The script says provenance was NOT verified.
/path/to/olivares/scripts/verify-release.sh --no-provenance
```

Шаг происхождения завершается отказом по умолчанию (fail closed) при любой версии релиза. Если [slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) не установлен, если `multiple.intoto.jsonl` релиза нет в каталоге или нет архива `.tar.gz` или `.zip`, по которому его можно проверить, скрипт завершается с ошибкой. Она сообщает (по-английски: `provenance was NOT verified`), что происхождение **не проверено**, и что делать. Единственный способ пропустить происхождение — `--no-provenance`; тогда скрипт пишет, что provenance NOT verified, и последняя строка говорит то же вместо строки об успехе. Не используйте флаг для релиза, который вы собираетесь запускать. Шаги SBOM и OpenVEX устроены иначе: они отмечаются как пропущенные, и запуск всё равно завершается успешно, потому что релиз удостоверяет оба документа на образе контейнера (см. ниже).

`--key` проверяет подписи по публичному ключу вместо идентичности workflow релиза и игнорирует
журнал прозрачности. Это доказывает, что файлы подписаны соответствующим закрытым ключом, но не
то, что их опубликовал проект. Получите этот публичный ключ у его владельца по каналу, отдельному
от проверяемых файлов.

`--offline` убирает из вызовов cosign только обращение к Rekor и не превращает проверку в работу
без сети. Проверке без ключа по-прежнему нужен корневой материал доверия Sigstore, который cosign
загружает, если он ещё не в кэше, а у скрипта нет опции `--trusted-root`. Шаг SLSA запускает
`slsa-verifier` без офлайн-опции.

## Что он проверяет, шаг за шагом

Если вы предпочитаете выполнять проверки самостоятельно, вот что делает скрипт:

1. **Подпись над контрольными суммами** — без ключа, проверяется против
   идентичности GitHub Actions проекта и эмитента OIDC:

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **Целостность артефактов** — каждый скачанный артефакт должен совпадать с
   `checksums.txt`:

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM (SPDX) и OpenVEX** (заявление проекта об уязвимостях на основе достижимости) — релиз
   аттестует по одному документу каждого вида к образу контейнера; см. «Проверка образа контейнера» ниже.

4. **Происхождение SLSA** (сначала установите [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation)):

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path <artifact>.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## Проверка образа контейнера

Для опубликованного образа разрешите дайджест и проверьте против идентичности
GitHub Actions (этот путь без ключа и требует сети). Аттестации `spdxjson` и `openvex` — это
SBOM (`olivares.spdx.sbom.json`) и OpenVEX (`olivares.vex.openvex.json`) релиза,
аттестованные к образу по дайджесту:

```bash
IMAGE=docker.io/olivaresai/olivares
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares --source-tag "$tag"
```

Всегда развёртывайте образ **по дайджесту** (`@sha256:…`), никогда по изменяемому тегу.

## Проверка образа Server

Скачайте ISO, а также `SHA256SUMS-server`, `SHA256SUMS-server.sig` и
`SHA256SUMS-server.pem` **одного и того же релиза** с [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
и поместите их в один каталог. Файл релиза GitHub не может быть больше 2 ГиБ, поэтому образы
раздаются оттуда. Страница релиза среди [релизов Olivares AI Server](https://github.com/olivaresai/olivares-server/releases)
содержит те же файлы контрольных сумм, примечания к выпуску и ссылку на каждый образ. Для образов Server используется отдельный рабочий процесс
подписи, отличный от архивов Olivares AI Community. Сначала проверьте таблицу контрольных
сумм, и только затем — сам образ:

```bash
set -euo pipefail
TAG='<tag>'   # тег релиза: последняя часть адреса, откуда скачивались файлы
cosign verify-blob \
  --certificate SHA256SUMS-server.pem \
  --signature SHA256SUMS-server.sig \
  --certificate-identity "https://github.com/olivaresai/olivares-enterprise/.github/workflows/fleet-appliance-image.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS-server

# Проверить именно скачанный ISO и потребовать его наличия в подписанной таблице.
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) exit 1 }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Продолжайте только в том случае, если проверка подписи прошла успешно и для ISO выведено
`OK`. Для настольного ISO укажите `ISO=olivares-appliance-server-gnome-amd64.iso`. Та же
процедура проверяет файл QCOW2 или OVA, перечисленный в таблице.

Указанная выше идентичность сертификата соответствует запуску рабочего процесса сборки
образов Server на этом теге релиза. Подпись, созданная запуском на ветке вроде
`refs/heads/main`, относится к ночной или кандидатской сборке и здесь проверку не пройдёт.
Подпись таблицы также покрывает документ происхождения набора Server, который включён в
неё отдельной строкой, а не подписывается отдельно. Не подставляйте идентичность
`release.yml` от Olivares AI Community для образов Server и не убирайте проверку
идентичности ради обхода неуспешной верификации.

## В изолированной среде (air-gapped)

**Air-gap бандл** собирает оператор с собственным ключом cosign, и бандл содержит
соответствующий `cosign.pub`. Скрипты бандла проверяют Helm-чарт и сохранённые образы по этому
ключу без Rekor; образ проходит проверку, только если несёт подпись, сделанную этим ключом. Ключ,
взятый из того же бандла, который им проверяется, не аутентифицирует этот бандл: прежде чем
доверять бандлу, сравните ключ с копией, полученной от владельца ключа по отдельному каналу. См.
[Установка в изолированной среде (air-gapped)](/how-to/air-gap-install/).

:::note[Честное замечание о доступности аттестаций]
Проверка настолько полна, насколько полны аттестации, которые данный релиз
фактически опубликовал. Верификатор сообщает о каждом выполняемом им шаге; если
релиз пропускает артефакт (например, сборка, которая не приложила SBOM),
соответствующему шагу нечего проверять. Рабочий процесс релиза прикладывает
артефакты SBOM, OpenVEX и SLSA, названные выше, для стандартной сборки.
:::
