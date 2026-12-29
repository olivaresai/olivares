---
title: Verifica lo que has descargado
description: >-
  Verifica la firma de una release, su procedencia SLSA, el SBOM y las
  atestaciones OpenVEX antes de ejecutarla.
---

> Los paquetes de despliegue se suministran por el canal Olivares AI Business. Verifica el paquete del chart y su editor con las instrucciones del canal antes de usar el chart local. El ejemplo de manifiesto usa un archivo Olivares AI Business llamado `business-install.yaml`. La instalación aislada requiere Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

Verifica cada archivo, paquete e imagen de contenedor de una release de Olivares AI frente a su manifiesto firmado `checksums.txt`, SBOM, OpenVEX y procedencia SLSA antes de usarlo.

Olivares AI corre en tus hosts, así que lo primero que deberías hacer con una
release es **demostrar que es la que el proyecto publicó**. Las releases de Olivares AI incluyen
todo lo necesario para verificarlas criptográficamente: una firma sobre los checksums, una
atestación de procedencia SLSA, y un SBOM (SPDX) y un documento OpenVEX, ambos atestados
a la imagen del contenedor — todo referenciado **por digest, nunca por etiqueta**.

:::caution[`curl | sh`, o descargar primero]
El comando de instalación `curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh` ejecuta un
script que comprueba lo que instala: la clave de firma del repositorio de paquetes, o la firma
de la release y el SHA-256 del archivo. Nada comprueba el propio script antes de ejecutarlo.
Si tu política exige esa comprobación, descarga los artefactos, **verifícalos** y solo entonces
ejecútalos. Los pasos de abajo explican cómo.
:::

## Qué incluye una release

| Artefacto | Qué es |
|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 de los archivos, paquetes, instalador, `release-commit.txt` y `release-build-context.json`, con una firma y certificado de cosign |
| `*_<os>_<arch>.tar.gz` | el/los archivo(s) de la release |
| `olivares.spdx.sbom.json` | el SBOM (SPDX) de la release, generado a partir de la imagen del contenedor y atestado a ella por digest |
| `olivares.vex.openvex.json` | el OpenVEX de la release, atestado a la imagen del contenedor por digest |
| `*.intoto.jsonl` | procedencia SLSA Build L3 |
| imagen del contenedor | publicada en GHCR y Docker Hub, verificada y fijada por digest |
| fuente del chart de Helm | instalar desde `./business-chart`; su publicación OCI no está verificada (`publication-unverified`: nunca publicado desde este repositorio) |

## La ruta de un solo comando

El repositorio incluye `scripts/verify-release.sh`, que ejecuta la cadena completa:
verifica la firma sobre `checksums.txt`, recalcula el SHA-256 de cada artefacto,
y verifica la procedencia SLSA. Sus pasos de SBOM y OpenVEX por archivo se informan
como omitidos: la release atesta ambos documentos a la imagen del contenedor (ver abajo).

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

El paso de procedencia falla en cerrado, sea cual sea la versión de la release. Si [slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) no está instalado, si el `multiple.intoto.jsonl` de la release no está en el directorio, o si no hay ningún archivo `.tar.gz` o `.zip` contra el que comprobarlo, el script termina con un error que dice (en inglés: `provenance was NOT verified`) que la procedencia **no se verificó** y qué hacer. La única forma de omitir la procedencia es `--no-provenance`; entonces el script dice que la procedencia NOT verified, y su última línea lo dice también en lugar de la línea de éxito. No uses la opción con una release que vayas a ejecutar. Los pasos de SBOM y OpenVEX son distintos: se informan como omitidos y la ejecución termina con éxito, porque la release atesta ambos documentos a la imagen del contenedor (ver abajo).

`--key` comprueba las firmas contra una clave pública en lugar de la identidad del workflow de
release e ignora el registro de transparencia. Demuestra que los archivos se firmaron con la
clave privada correspondiente, no que el proyecto los publicara. Obtén esa clave pública de su
propietario por un canal separado de los archivos que verificas.

`--offline` quita solo la consulta a Rekor de las llamadas de cosign; no hace que la verificación
funcione sin red. La verificación sin clave sigue necesitando el material de raíz de confianza de
Sigstore, que cosign descarga salvo que ya esté en caché, y el script no tiene la opción
`--trusted-root`. El paso de SLSA ejecuta `slsa-verifier` sin ninguna opción offline.

## Qué comprueba, paso a paso

Si prefieres ejecutar las comprobaciones tú mismo, esto es lo que hace el script:

1. **Firma sobre los checksums** — sin clave, verificada contra la identidad de GitHub
   Actions del proyecto y el emisor OIDC:

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **Integridad de los artefactos** — cada artefacto descargado debe coincidir con `checksums.txt`:

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM (SPDX) y OpenVEX** (la declaración de vulnerabilidades del proyecto basada en alcanzabilidad) —
   la release atesta uno de cada a la imagen del contenedor; consulta *Verificar la imagen del contenedor* más abajo.

4. **Procedencia SLSA** (antes hay que instalar [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation)):

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path multiple.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## Verificar la imagen del contenedor

Instala antes [`crane`](https://github.com/google/go-containerregistry/blob/main/cmd/crane/README.md#installation), [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/) y [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation).

Para la imagen publicada, resuelve el digest y verifica contra la identidad de GitHub Actions
(esta ruta es sin clave y necesita red). Las atestaciones `spdxjson` y `openvex` son el SBOM
(`olivares.spdx.sbom.json`) y el OpenVEX (`olivares.vex.openvex.json`) de la release, atestados
a la imagen por digest:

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

Despliega siempre la imagen **por digest** (`@sha256:…`), nunca por una etiqueta mutable.

## Verificar una imagen Server

Descarga la ISO junto con `SHA256SUMS-server` de la **misma release** desde [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
y guarda ambos archivos en un mismo directorio. Un archivo de una release de GitHub no puede superar 2 GiB,
por eso las imágenes se sirven desde ahí. La página de la release en
[releases de Olivares AI Server](https://github.com/olivaresai/olivares-server/releases) contiene las notas de
la release y un enlace a cada imagen. Toma `SHA256SUMS-server` de downloads.olivares.ai: desde Server 1.0.5<!-- release-fixed -->, el
archivo con ese nombre de la release de GitHub solo recoge los dos paquetes de Server (`.rpm`), no las
imágenes. Comprueba la imagen descargada frente a
`SHA256SUMS-server`:

```bash
set -euo pipefail
# Comprueba exactamente la ISO descargada y exige que figure en la tabla de checksums.
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Continúa únicamente si la ISO informa `OK`. Para la ISO de escritorio, define
`ISO=olivares-appliance-server-gnome-amd64.iso`. El mismo procedimiento comprueba un archivo QCOW2
o OVA que figure en la tabla.

Esto muestra que tu imagen es la que figura en `SHA256SUMS-server`. No muestra quién publicó ese archivo: esta guía no incluye una verificación de firma para la imagen Server.

## En un entorno aislado de red

Un operador construye el **bundle aislado de red** con una clave cosign propia, y el bundle
incluye la `cosign.pub` correspondiente. Sus scripts comprueban el chart de Helm y las imágenes
guardadas contra esa clave sin Rekor; una imagen solo pasa si lleva una firma hecha con esa clave.
Una clave tomada del mismo bundle que verifica no autentica ese bundle: antes de confiar en el
bundle, compárala con una copia que el propietario de la clave te haya entregado por un canal
separado. Consulta [Instala en un entorno aislado de red](/how-to/air-gap-install/).

:::note[Nota honesta sobre la disponibilidad de atestaciones]
La verificación es solo tan completa como las atestaciones que una release concreta haya
publicado realmente. El verificador informa de cada paso que ejecuta; si una release omite un
artefacto (por ejemplo una build que no adjuntó un SBOM), el paso correspondiente no tiene nada
que comprobar. El workflow de release adjunta los artefactos de SBOM, OpenVEX y SLSA nombrados
arriba para la build estándar.
:::
