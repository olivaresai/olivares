---
title: Instalar en un entorno air-gapped
description: >-
  Lleva un bundle de release firmado al otro lado de la brecha, verifica cada
  imagen y el chart de Helm por completo offline, refléjalos en un registro
  privado por digest e instala, sin llamadas salientes en el lado desconectado.
---

La instalación en redes aisladas está disponible mediante un contrato de Olivares AI Enterprise. [Alcance de la licencia](/es/explanation/open-core-and-licensing/).

## 1. Construir el bundle (online, una vez)

### Qué contiene el bundle

## 2. Verificar y reflejar dentro de la brecha

### Verificar cada imagen offline (sin transparency log)

### Verificar el chart de Helm offline

# If a Helm-native .prov is present, additionally: helm verify chart/*.tgz

# (needs the signer's GPG public key in your keyring)

### Reflejar en tu registro privado por digest

### Instalar por digest, nunca por tag

## Dentro de la brecha nada llama al exterior

Deja `OLIVARES_TOOL_RELEASE_CHECK` sin definir (está desactivada por defecto): si se activa, un motor
en servicio consulta cada 6 horas al canal de versiones del proveedor de cada herramienta de IA instalada cuál es su versión más reciente.

## Variantes FIPS / STIG

## Véase también
