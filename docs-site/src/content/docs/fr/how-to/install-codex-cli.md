---
title: Installer la CLI Codex
description: >-
  Installer ou vérifier la CLI officielle OpenAI Codex avec Olivares AI, consigner la sonde,
  rédiger la configuration gérée, puis lancer ou arrêter une session gouvernée.
---

Olivares AI installe la **CLI officielle de Codex**. Il n’embarque aucune copie de Codex et ne
remplace pas `codex`.

## 1. Installer ou vérifier

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI récupère Codex dans les versions publiées du dépôt officiel `openai/codex` sur
GitHub. Pour `latest` et `stable`, il lit la version que GitHub désigne comme la dernière. Il
télécharge l’archive de la plateforme et compare son SHA-256 au condensat du fichier de sommes de
contrôle de cette version (`codex-package_SHA256SUMS`) avant de placer quoi que ce soit. Il
n’exécute jamais le script d’installation de l’éditeur. Une version que les versions officielles
ne désignent pas comme stable est refusée avec `version_unknown`.

Le reçu consigne la version, le condensat de l’objet récupéré, la sonde `--version` et la classe de
vérification `github-release-sha256`. Une sonde n’est pas une authentification. La présence de
`~/.codex/auth.json` est signalée uniquement comme présence de fichier.

**Classe de vérification.** La comparaison SHA-256 montre que l’archive est bien celle que la
version officielle indique. Ce n’est pas une signature de l’éditeur, et le reçu ne la présente pas
comme telle. Un binaire Codex déjà présent sur l’hôte n’a pas besoin d’installation : `detect` le
trouve, le sonde avec `--version`, et Olivares AI le gouverne.

Linux sur amd64 et arm64 est proposé. macOS et Windows ne sont pas proposés dans cette étape.

## 2. Configuration gérée

La gestion des fichiers de politique (`olivares codex managed-config`) requiert
**Olivares AI Engineer** (sur Olivares AI Community, la commande renvoie le code `9`) :

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` est la couche qui ne peut pas être remplacée. `managed_config.toml` contient
les valeurs par défaut. Voir [Intégrer Codex](/fr/how-to/integrations/codex/) pour le tableau de
ce qui peut être imposé et de ce qui peut seulement être observé.

## 3. Lancer et arrêter

Le moteur peut utiliser une installation gérée ou son `PATH`. Pour choisir explicitement un binaire
officiel :

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

Si cette variable n’est pas définie, l’exécution de session utilise l’installation gérée vérifiée
la plus récente, puis `codex` dans le `PATH` du moteur. Elle résout le programme au lancement.

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

La création et l’arrêt passent par l’API des sessions et laissent un enregistrement d’exécution
gérée. La CLI ne lance pas Codex elle-même.

Autres règles d’exploitation : [Exploiter une session de fournisseur](/fr/how-to/operate-provider-sessions/).
