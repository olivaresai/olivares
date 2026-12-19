---
title: Integridad de la cadena de suministro y compilaciones verificables
description: >-
  Cómo Olivares AI compila, firma y atestigua sus lanzamientos: desde firmas
  Cosign sin clave y procedencia SLSA Build L3 hasta SBOM SPDX, OpenVEX y
  flujos de verificación por edición.
---

Olivares AI se ejecuta en infraestructura que usted controla, con acceso directo a sus repositorios, terminales y herramientas de IA. Confiar en un binario o en una imagen de contenedor no debe depender de una promesa del proveedor: cada lanzamiento incluye pruebas criptográficas de qué se compiló, desde qué commit y mediante qué flujo automatizado.

## La cadena de compilación verificable

Cada lanzamiento etiquetado (`MAJOR.MINOR.PATCH`) se genera con una cadena de herramientas fijada y se valida antes de publicarse:

1. **Fuentes y acciones fijadas:** Las GitHub Actions de terceros en el flujo de lanzamiento están fijadas mediante el SHA de commit completo de 40 caracteres, mientras que el flujo reutilizable `slsa-github-generator` se fija por etiqueta semver para que `slsa-verifier` pueda validar la identidad del constructor.
2. **Toolchain de Go fijada y binarios estáticos:** `core/go.mod` fija la versión de Go (`go 1.26.6`), y `CGO_ENABLED=0` junto con SQLite en Go puro (`modernc.org/sqlite`), `-trimpath`, `-buildid=` y `mod_timestamp` fijado al timestamp del commit producen binarios estáticos y deterministas para Linux y macOS (`amd64` y `arm64`). Recompilar desde el código fuente con `-tags release` y las dos claves públicas de verificación publicadas (`OLIVARES_LICENSE_PUBKEY` y `OLIVARES_OTA_PUBKEY`) reproduce el SHA-256 publicado.
3. **Controles de seguridad previos a la publicación:** Antes de firmar o promover cualquier artefacto, la CI ejecuta `govulncheck` sobre cada módulo Go (bloqueando si existen vulnerabilidades alcanzables sin exención), escaneo de secretos con `gitleaks` y `scripts/sbom-check-cisa.sh` sobre el SBOM generado.

## Firma de artefactos, SBOM y OpenVEX

| Artefacto | Formato / Estándar | Cómo se verifica |
|---|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | Manifiesto SHA-256 firmado con Cosign sin clave (Fulcio + Rekor) | `cosign verify-blob` frente a la identidad OIDC de GitHub del flujo de lanzamiento y después `sha256sum --check` |
| Binarios, `.tar.gz`, `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, `.exe` de Windows | Paquetes nativos y archivos | Cubiertos por `checksums.txt` y `slsa-verifier verify-artifact` frente a `multiple.intoto.jsonl` |
| Imagen de contenedor (`docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares`) | Imagen OCI multiarquitectura (`amd64`, `arm64`), fijada por digest `@sha256:...` | `cosign verify` y `slsa-verifier verify-image` |
| `olivares.spdx.sbom.json` | SBOM único del lanzamiento en SPDX-JSON (`syft` sobre la imagen publicada) | `cosign verify-attestation --type spdxjson` sobre la imagen por digest |
| `olivares.vex.openvex.json` | Documento OpenVEX basado en alcanzabilidad (`govulncheck -format openvex`) | `cosign verify-attestation --type openvex` sobre la imagen por digest |
| Imágenes de Olivares AI Server (ISO, QCOW2, OVA) | Alojadas en `downloads.olivares.ai/server/` | `sha256sum --check` frente a `SHA256SUMS-server` (no se publica firma Cosign para las imágenes Server) |

Cada lanzamiento publica **un** SBOM en SPDX-JSON (`olivares.spdx.sbom.json`) atestiguado por digest sobre la imagen de contenedor, en lugar de un SBOM por cada archivo comprimido; el manifiesto firmado `checksums.txt` cubre todos los archivos, paquetes nativos y el instalador de Windows.

:::note[Nunca canalice un instalador directamente a una shell]
No ejecute `curl | bash` contra ninguna URL de lanzamiento. Descargue los artefactos, verifique primero la firma de Cosign y las sumas SHA-256 como se indica en [Verificar lo que descargó](/es/how-to/verify-a-release/), y solo entonces instale.
:::

## Cobertura entre ediciones

La verificación de la cadena de suministro forma parte de la base de confianza y nunca requiere una licencia de pago:

- **Olivares AI Community:** Gratuita, AGPL-3.0-only y sin límite de usuarios. Incluye todos los binarios firmados, paquetes nativos de Linux, el `.exe` de Windows, las imágenes de contenedor multiarquitectura, las imágenes de instalación de Olivares AI Server y `olivares upgrade --bundle ./release-bundle --check` para verificar un paquete de actualización sin conexión y sin licencia.
- **Olivares AI Engineer:** Añade el registro de artefactos de agentes y la lista de materiales sobre la misma base de lanzamientos firmados.
- **Olivares AI Business:** Añade charts de Helm, operadores de Kubernetes, módulos de Terraform, registros de gobernanza de modelos (incluidos AIBOM de modelos en el producto en formatos CycloneDX 1.6 y perfil de IA de SPDX 3.0.1) y variantes de contenedor FIPS 140-3 (`GOFIPS140=v1.0.0`, `GODEBUG=fips140=on`) y STIG distribuidas por el canal Business.
- **Olivares AI Enterprise:** Cubre la instalación completa en entornos aislados (`olivares upgrade --bundle` sin `--check`), paquetes air-gap firmados por el operador y verificados con una clave `cosign.pub` independiente, y acuerdos personalizados de LTS o réplicas.

Para ver los comandos paso a paso, consulte [Verificar lo que descargó](/es/how-to/verify-a-release/). Para los límites entre ediciones, consulte [Open core y licencias](/es/explanation/open-core-and-licensing/).
