---
title: Integridad de la cadena de suministro y compilaciones verificables
description: >-
  Qué demuestra que una versión de Olivares AI es auténtica, qué comprueba por ti
  el comando de instalación y cómo se compila una versión.
---

Olivares AI trabaja con tus repositorios, tus terminales y tus herramientas de IA. Antes de
ejecutarlo, necesitas saber que el programa es el que ha compilado este proyecto. Cada versión de
Olivares AI Community trae esa prueba, y no necesitas licencia para comprobarla. Los comandos están en
[Verifica lo que has descargado](/es/how-to/verify-a-release/).

## Qué demuestra que una versión es auténtica

| Qué descargas | Qué lo demuestra |
|---|---|
| Archivos comprimidos, paquetes y el instalador de Windows | `checksums.txt` tiene el SHA-256 de cada archivo. El flujo de publicación firma esa lista con cosign, y la firma nombra el flujo y la versión |
| Los mismos archivos | `multiple.intoto.jsonl`, la procedencia SLSA Build L3: el commit y el flujo que los compilaron |
| Los paquetes de `packages.olivares.ai` | La firma del repositorio de paquetes |
| La imagen de contenedor | Su firma, su procedencia y su digest |
| Las imágenes de Olivares AI Server (ISO, QCOW2, OVA) | El SHA-256 de `SHA256SUMS-server` de la misma versión. Muestra que el archivo está completo y sin cambios, no quién lo compiló |

Cada versión dice también qué contiene. Los dos documentos están firmados y van unidos a la imagen de
contenedor:

- `olivares.spdx.sbom.json` es la lista de materiales del software (SBOM): todos los componentes, en
  formato SPDX.
- `olivares.vex.openvex.json` es el documento OpenVEX: qué vulnerabilidades conocidas afectan a la
  versión y dónde el programa nunca llama al código vulnerable.

El instalador de Windows no tiene certificado Authenticode, y Apple no ha notarizado los programas de
macOS. Por eso Windows avisa de un editor desconocido. En los dos casos, la prueba es la lista firmada
de sumas de comprobación.

## Qué comprueba el comando de instalación

El instalador de `https://olivares.ai/olivares/install.sh` comprueba todo lo que descarga y nunca se
salta ese paso:

- En un servidor Linux compatible, como root, comprueba la clave del repositorio de paquetes y después
  añade ese repositorio firmado.
- En los demás casos descarga el archivo comprimido y comprueba su firma con cosign. Si tu máquina no
  tiene cosign, descarga una versión fija y comprueba antes su SHA-256.

El instalador te llega por HTTPS. Para leerlo antes de ejecutarlo:

```sh
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sudo sh install.sh
```

## Actualizaciones

Una actualización pasa las mismas comprobaciones. Si instalaste un paquete, el gestor de paquetes
comprueba la firma del repositorio. Si instalaste solo el programa, `olivares upgrade` comprueba un
manifiesto firmado y el SHA-256 del programa nuevo antes de sustituir el anterior. El cambio a
Olivares AI Engineer o a Olivares AI Business funciona igual.

`olivares upgrade --bundle ./release-bundle --check` comprueba un paquete sin conexión en todas las
ediciones y no cambia nada. Instalar desde ese paquete forma parte de Olivares AI Enterprise.

## Cómo se compila una versión

- **Entradas fijas.** Las versiones de Go, de los módulos de Go y de los paquetes de JavaScript son
  fijas. Las imágenes base se fijan por digest, y los pasos de terceros del flujo de publicación, por
  commit. La única excepción es el generador SLSA: su verificador necesita una versión, no un commit.
- **Un solo programa estático.** No tiene código C ni rutas locales, y su fecha es la del commit.
- **Comprobaciones que detienen una versión.** La publicación se detiene si el código Go llama a una
  función con una vulnerabilidad conocida, si un paquete de JavaScript del producto tiene una alta o
  crítica, o si hay un secreto en los archivos. Cada excepción está escrita y tiene fecha de fin.

La compilación FIPS 140-3 y la imagen STIG forman parte de Olivares AI Business.
