---
title: Install in an air-gapped environment
description: >-
  Carry a signed release bundle across the gap, verify every image and the Helm
  chart fully offline, mirror them into a private registry by digest, and install,
  with no outbound calls on the disconnected side.
---

Air-gapped installation is available under an Olivares AI Enterprise contract. [License scope](/explanation/open-core-and-licensing/).

## 1. Build the bundle (online, once)

### What the bundle contains

## 2. Verify and mirror inside the gap

### Verify every image offline (no transparency log)

### Verify the Helm chart offline

# If a Helm-native .prov is present, additionally: helm verify chart/*.tgz

# (needs the signer's GPG public key in your keyring)

### Mirror into your private registry by digest

### Install by digest, never by tag

## Nothing calls out inside the gap

Leave `OLIVARES_TOOL_RELEASE_CHECK` unset (it is off by default): turned on, a served engine
asks each installed AI tool's vendor release channel for its newest version every 6 hours.

## FIPS / STIG variants

## See also
