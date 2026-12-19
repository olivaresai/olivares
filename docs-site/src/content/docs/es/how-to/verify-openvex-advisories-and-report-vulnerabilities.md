---
title: "Verificar avisos OpenVEX, SBOM y notificar vulnerabilidades"
description: >-
  Guía integral para verificar firmas de publicación de Olivares AI, SBOM en
  SPDX y CycloneDX y declaraciones de alcanzabilidad OpenVEX en CI, y para
  divulgar vulnerabilidades de forma responsable mediante SECURITY.md.
---

Todas las ediciones comparten el mismo flujo de verificación criptográfica y divulgación coordinada: **Olivares AI Community** (la edición base gratuita bajo AGPL-3.0) publica sumas de comprobación firmadas, procedencia SLSA Build L3, SBOM en SPDX y declaraciones OpenVEX en sus lanzamientos públicos, mientras que **Olivares AI Engineer** añade el registro y lista de materiales de artefactos de agente, y **Olivares AI Business** añade APIs de evidencia de cumplimiento en el producto (incluidos AIBOM de modelos en CycloneDX 1.6 y el perfil de IA de SPDX 3.0.1) sobre la misma cadena de compilación verificada.

## 1. Artefactos de garantía de publicación

Cada publicación estándar de Olivares AI incluye los siguientes artefactos verificables:

| Artefacto | Propósito | Método de verificación |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | Manifiesto SHA-256 para archivos, paquetes e instaladores | `cosign verify-blob` (Sigstore sin clave) + `sha256sum --check` |
| `multiple.intoto.jsonl` | Procedencia SLSA Build L3 | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | Lista de materiales de software (SPDX JSON) | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | Declaración OpenVEX basada en alcanzabilidad | `cosign verify-attestation --type openvex` |
| Imagen de contenedor (`@sha256:…`) | Imagen OCI firmada en GHCR y Docker Hub | `cosign verify` fijada por digest |

Fije siempre las imágenes de contenedor y los comandos de verificación por digest inmutable (`@sha256:…`), nunca únicamente por etiqueta mutable.

## 2. Verificar firmas y sumas de comprobación en CI

En pipelines de CI, verifique la firma de `checksums.txt` frente a la identidad OIDC de GitHub Actions del proyecto antes de confiar en binarios o paquetes descargados:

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

Para despliegues con contenedores, resuelva el digest y verifique la firma de la imagen y su procedencia SLSA:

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

## 3. Verificar y consumir SBOM en SPDX y CycloneDX

Olivares AI adjunta `olivares.spdx.sbom.json` a cada publicación y lo atesta al digest de la imagen de contenedor. Verifique la atestación en CI y extraiga la carga útil:

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

Si su escáner de vulnerabilidades o flujo de compras requiere **CycloneDX 1.6** (`cyclonedx-json@1.6`) junto a SPDX, genere un SBOM CycloneDX directamente desde el digest verificado de la imagen con `syft`:

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. Consumir declaraciones de vulnerabilidad OpenVEX

Olivares AI genera `olivares.vex.openvex.json` mediante el análisis de alcanzabilidad en el grafo de llamadas de Go (`govulncheck -format openvex`). Cuando una CVE de una dependencia figura en `go.mod` o en la imagen pero no es alcanzable en el grafo compilado, el documento OpenVEX registra `status: "not_affected"` con la justificación `vulnerable_code_not_in_execute_path`.

### Verificar la atestación OpenVEX

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### Filtrar hallazgos del escáner con OpenVEX

Pase el documento OpenVEX verificado a su escáner en CI para suprimir CVE transitivos no alcanzables con una justificación auditable:

```bash
# Ejemplo con Trivy: escanear el SBOM SPDX verificado aplicando OpenVEX
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# Inspeccionar declaraciones cuyo estado sea distinto de not_affected
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. Notificar vulnerabilidades mediante SECURITY.md

Si descubre una vulnerabilidad de seguridad en Olivares AI, siga el proceso de divulgación coordinada publicado en `SECURITY.md` y anunciado de forma legible por máquinas en [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt) (RFC 9116):

- **Canal privado**: envíe los informes a **`security@olivares.ai`**. **No** abra un issue público, pull request ni discusión en GitHub ante una posible vulnerabilidad.
- **Cifrado**: si desea cifrar su informe, solicite la clave PGP en `security@olivares.ai` antes de enviar detalles sensibles.
- **Información a incluir**:
  - Descripción clara del fallo y su impacto de seguridad.
  - Componente(s) afectado(s) y versión o commit exactos (`olivares version`).
  - Pasos mínimos para reproducirlo, prueba de concepto y configuración relevante.
  - Cualquier remediación sugerida.
- **Versiones soportadas**: las correcciones de seguridad se aplican a `main` y se publican en la siguiente versión firmada `1.x`. Las versiones anteriores no reciben parches; actualice a la última publicación.
- **Objetivos de divulgación coordinada** (objetivos de un proyecto con un único mantenedor, no un SLA contractual):
  - **Acuse de recibo**: en un plazo de 3 días laborables.
  - **Evaluación inicial / triaje**: en un plazo de 10 días laborables.
  - **Ventana de divulgación**: hasta 90 días desde el acuse de recibo (acortada si la corrección se publica antes, o ampliada de mutuo acuerdo en casos complejos).
- **Puerto seguro (safe harbor)**: `SECURITY.md` establece un puerto seguro de buena fe para investigadores que actúen dentro del alcance, prueben únicamente sistemas propios o autorizados y concedan un margen razonable para corregir el fallo antes de hacerlo público.

## Guías relacionadas

- [Verificar lo descargado](/es/how-to/verify-a-release/)
- [Endurecimiento de seguridad](/es/how-to/security-hardening/)
- [Confianza y adquisición](/es/explanation/security/trust-and-procurement/)
