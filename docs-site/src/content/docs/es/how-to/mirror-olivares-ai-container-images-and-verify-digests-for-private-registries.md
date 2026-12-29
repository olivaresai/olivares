---
title: Replicar imágenes de contenedor de Olivares AI y verificar digests para registros privados
description: >-
  Resuelve el digest SHA-256 inmutable de una imagen de Olivares AI, verifica su
  firma Cosign sin clave, SBOM SPDX, OpenVEX y procedencia SLSA, replica la
  imagen y sus atestaciones en un registro privado y despliega por digest.
---

Para replicar imágenes de contenedor de Olivares AI en un registro privado sin romper la verificación de cadena de suministro, resuelve la etiqueta de versión a su `@sha256:<digest>` inmutable en Docker Hub o GHCR, verifica la firma Sigstore sin clave, el SBOM `spdxjson`, `openvex` y la procedencia SLSA sobre ese digest, copia la imagen junto con sus firmas y atestaciones mediante `cosign copy`, confirma que el digest replicado es idéntico byte a byte y despliega estrictamente por `@sha256:<digest>`.

> La replicación estándar con conectividad desde Docker Hub o GHCR funciona para cualquier lanzamiento de Olivares AI. Los archivos de contenedor endurecidos FIPS 140-3 y STIG (distribuidos mediante `licenses.olivares.ai` para `docker load`, solo `linux/amd64`) son artefactos de Olivares AI Business. La instalación completamente desconectada (air-gapped) mediante un paquete offline firmado con una clave cosign controlada por el operador requiere Olivares AI Enterprise (consulta [Instalar en un entorno aislado](/es/how-to/air-gap-install/)).

## Requisitos previos

- `curl`, `crane`, `cosign` y `slsa-verifier` instalados en una estación de trabajo de confianza o runner de CI con acceso saliente a GitHub, Sigstore Rekor y el registro de origen.
- Credenciales de escritura (`docker login` o `crane auth login`) para tu registro OCI privado (por ejemplo, `registry.internal.example/platform/olivares`).
- Un registro privado compatible con OCI 1.1 (como Harbor, GitLab Container Registry, AWS ECR, Artifact Registry o Azure Container Registry) que admita almacenar firmas y atestaciones de Cosign junto a manifiestos multiarquitectura.

## Registros de origen y coordenadas de imagen

Olivares AI publica imágenes multiarquitectura idénticas (`linux/amd64` con requisito `x86-64-v2` y `linux/arm64`) en dos registros públicos:

| Registro | Coordenada | Notas |
|---|---|---|
| Docker Hub (principal) | `docker.io/olivaresai/olivares:<version>` | Coordenada oficial de descarga; las descargas anónimas están sujetas a límites de tasa de Docker Hub. |
| GHCR (respaldo / compilación) | `ghcr.io/olivaresai/olivares:<version>` | Mismo digest SHA-256, firmas y atestaciones (copiadas mediante `cosign copy`); sin límite de tasa para descargas anónimas de imágenes públicas. |
| Variantes endurecidas (Business) | `licenses.olivares.ai` (archivos `docker load`) | Solo `linux/amd64`; archivos firmados de contenedor FIPS 140-3 y STIG distribuidos en Olivares AI Business en lugar de etiquetas en registros públicos. |

Las etiquetas de versión **no llevan prefijo `v`** (por ejemplo, `<MAJOR.MINOR.PATCH>`, no `v<version>`).

## 1. Resolver la etiqueta de versión y el digest SHA-256 inmutable

Nunca verifiques una etiqueta mutable y la repliques por separado. Resuelve primero la etiqueta al digest inmutable del índice multiarquitectura:

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# Alternativa con digest idéntico si Docker Hub aplica límites de tasa:
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. Verificar firma, SBOM, OpenVEX y procedencia SLSA

Verifica el digest resuelto contra la identidad del flujo de lanzamiento de GitHub Actions antes de copiar nada a tu registro privado:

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

Cada comando debe finalizar con código `0`. Las atestaciones `spdxjson` y `openvex` corresponden al SBOM (`olivares.spdx.sbom.json`) y al OpenVEX (`olivares.vex.openvex.json`) vinculados al digest de la imagen.

## 3. Replicar imagen, firmas y atestaciones por digest

Usa `cosign copy` para transferir juntos el índice multiarquitectura, las capas, las firmas Cosign y las atestaciones hacia tu registro privado conservando el digest exacto:

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

Confirma que el digest del manifiesto replicado coincide exactamente con el de origen y vuelve a verificar la firma Cosign directamente contra el registro privado:

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. Fijar y desplegar por digest

Configura tus manifiestos de despliegue para referenciar `$MIRROR_REF` (`@sha256:<digest>`), nunca una etiqueta flotante:

| Destino | Configuración |
|---|---|
| Docker Compose (`deploy/compose/.env`) | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` con `imagePullSecrets` |
| Chart Helm de Olivares AI Business | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

Deja `OLIVARES_TOOL_RELEASE_CHECK` sin definir (desactivado por defecto) para que el motor en ejecución no realice consultas salientes de versiones dentro de tu red privada.

## 5. Admisión de cadena de suministro frente a ejecución en runtime

Comprende cómo se combinan la replicación y el fijado por digest con el modelo de seguridad en ejecución de Olivares AI:

- **La admisión de imágenes es deny-closed:** Cuando tu controlador de admisión de Kubernetes valida firmas Cosign y `@sha256:<digest>` contra el registro privado, cualquier imagen sin firmar o alterada se bloquea antes de iniciar el pod.
- **Observación frente a aplicación en runtime:** En ejecución, la observación de Olivares AI (colectores e ingesta de auditoría) opera fuera de banda, mientras que los hooks de aplicación respaldados por el motor (como el hook de Claude Code) fallan en modo **deny-closed** si el motor queda inaccesible. Replicar imágenes verificadas en un registro interno de alta disponibilidad evita que reemplazos de nodos o reprogramaciones de pods se bloqueen por límites de Docker Hub o cortes externos.

## Resumen de verificación

| Paso | Comando | Resultado esperado |
|---|---|---|
| Igualdad de digest | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | Código de salida `0` (coincidencia SHA-256 exacta) |
| Firma replicada | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Firma sin clave verificada en el registro privado |
| SBOM replicado | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Atestación SPDX verificada en el registro privado |
| Lista de arquitecturas | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | Enumera `linux/amd64` y `linux/arm64` |

## Resolución de problemas

| Síntoma | Causa probable | Solución |
|---|---|---|
| `TOOMANYREQUESTS` desde Docker Hub | Límite de tasa anónimo alcanzado en `docker.io`. | Inicia sesión con `docker login` o cambia `SOURCE_REPO` a `ghcr.io/olivaresai/olivares` (digest idéntico). |
| `cosign verify` falla en el registro privado tras copiar | Se usó `docker pull`/`docker push` o `crane copy`, omitiendo firmas y atestaciones de Cosign. | Usa `cosign copy "$REF" "$PRIVATE_REPO:$tag"` para transferir firmas y atestaciones junto con la imagen. |
| El digest cambia al subir al registro privado | Docker recomprimió capas o convirtió el índice multiarquitectura en un manifiesto de una sola plataforma. | Evita `docker pull`/`docker push` para replicar; usa `cosign copy` para preservar el digest OCI multiarquitectura. |
| `cosign verify` falla por identidad de certificado | La etiqueta en `--certificate-identity` incluye un prefijo `v` o no coincide con `$tag`. | Comprueba que `$tag` no lleve prefijo `v` y coincida exactamente con la etiqueta de GitHub. |
| El registro privado rechaza artefactos OCI referrer | Registro antiguo sin soporte para etiquetas Cosign ni referrers OCI 1.1. | Actualiza el registro o habilita el soporte de artefactos OCI / Cosign en el repositorio destino. |

## Lista de verificación operativa

- Etiqueta de lanzamiento resuelta a `@sha256:<digest>` inmutable antes de verificar.
- Firma Cosign sin clave, SBOM `spdxjson`, `openvex` y `slsa-verifier` completados con código `0`.
- Imagen, firmas y atestaciones replicadas con `cosign copy` (nunca resubidas con `docker push`).
- Digest replicado verificado como idéntico al de origen y revalidado directamente contra el registro privado.
- Todos los despliegues de Docker Compose, Kubernetes y Helm referencian `@sha256:<digest>` con `OLIVARES_TOOL_RELEASE_CHECK` sin definir.
