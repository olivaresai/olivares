---
title: Installer dans un environnement air-gapped
description: >-
  Transportez un bundle de release signé de l'autre côté de la coupure, vérifiez
  chaque image et le chart Helm entièrement hors ligne, mettez-les en miroir
  dans un registre privé par digest, et installez, sans appel sortant du côté déconnecté.
---

L’installation en réseau isolé est proposée dans le cadre d’un contrat Olivares AI Enterprise. [Périmètre de la licence](/fr/explanation/open-core-and-licensing/).

## 1. Construire le bundle (en ligne, une fois)

### Ce que contient le bundle

## 2. Vérifier et mettre en miroir à l'intérieur de la coupure

### Vérifier chaque image hors ligne (sans journal de transparence)

### Vérifier le chart Helm hors ligne

# If a Helm-native .prov is present, additionally: helm verify chart/*.tgz

# (needs the signer's GPG public key in your keyring)

### Mettre en miroir dans votre registre privé par digest

### Installer par digest, jamais par tag

## À l'intérieur de la coupure, rien n'appelle vers l'extérieur

Laissez `OLIVARES_TOOL_RELEASE_CHECK` non défini (il est désactivé par défaut) : une fois activé, un moteur servi
interroge toutes les 6 heures le canal de release du fournisseur de chaque outil d'IA installé pour connaître sa dernière version.

## Variantes FIPS / STIG

## Voir aussi
