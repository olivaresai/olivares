---
title: Installer la CLI Grok
description: >-
  Installer ou vérifier la CLI officielle Grok Build avec Olivares AI, consigner la sonde, rédiger
  les exigences gérées, puis lancer ou arrêter une session gouvernée.
---

Olivares AI installe la **CLI officielle de Grok Build**. Il n’embarque aucune copie de Grok et ne
remplace pas `grok`.

## 1. Installer ou vérifier

```sh
olivares agent tool detect --driver grok --probe
olivares agent tool plan --driver grok --version stable
olivares agent tool install --driver grok --version stable --yes
olivares agent tool list -o json
```

**Demandez le canal que l’origine publie.** L’origine de Grok publie `stable`. Elle répond HTTP 404
pour `latest`, et Olivares AI refuse alors avec `version_unknown` et affiche l’URL et le statut.
Les noms de canal appartiennent à l’éditeur.

Le reçu consigne la version, le condensat mesuré, la sonde `--version` et la classe de
vérification. Une sonde n’est pas une authentification. La présence de `~/.grok/config.toml` est
signalée uniquement comme présence de fichier.

**Classe de vérification :** l’installation de Grok depuis l’origine est `none-origin-only`.
Olivares AI télécharge depuis l’origine HTTPS officielle, place `bin/grok` et sonde `--version`.
Ce n’est **pas** une signature de l’éditeur. Le reçu le dit.

Linux sur amd64 et arm64 est proposé. macOS et Windows ne sont pas proposés dans cette étape.

## 2. Configuration gérée

La gestion des fichiers de politique (`olivares grok managed-config`) requiert
**Olivares AI Engineer** (sur Olivares AI Community, la commande renvoie le code `9`) :

```sh
olivares grok managed-config --policy policy.json \
  --requirements-out /etc/grok/requirements.toml
```

Grok se **plie** à `/etc/grok/requirements.toml` comme couche la plus haute (profil de bac à sable
et liste d’autorisation MCP). Un utilisateur peut tout de même désactiver un hook en écrivant son
nom dans `~/.grok/disabled-hooks` ; ce fichier est **observable seulement**.

Voir [Intégrer Grok Build](/fr/how-to/integrations/grok/) pour le tableau de ce qui peut être
imposé et de ce qui peut seulement être observé.

## 3. Lancer et arrêter

Épinglez le binaire officiel, ou utilisez le reçu d’une installation gérée :

```sh
export OLIVARES_SESSION_RUNTIME_GROK_BIN=/var/lib/olivares/tools/grok/<version>-<platform>/bin/grok
```

Si cette variable n’est pas définie, l’exécution de session utilise l’installation gérée vérifiée
la plus récente, puis `grok` dans le `PATH` du moteur. Elle résout le programme au lancement.

```sh
olivares agent session create --name "grok-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

La création et l’arrêt passent par l’API des sessions et laissent un enregistrement d’exécution
gérée. La compatibilité avec un compte Grok officiel authentifié n’est **pas revendiquée** ici.

## 4. Exigences et limites

Chaque étape d’une session Grok Build, mesurée sur le moteur avec la CLI officielle (le contenu de
l’image de conteneur est lu dans son Dockerfile) :

| Étape | À savoir |
| --- | --- |
| Installation | `olivares tool install grok` prend le canal `stable` de l’origine officielle. La vérification porte sur l’origine seulement, comme ci-dessus. |
| Liaison | Grok Build ne fonctionne qu’avec sa propre connexion. Il ne peut pas fonctionner avec une clé de la section Fournisseurs : la clé reste dans le serveur, et les requêtes de Grok Build ne passent pas par le serveur. Utilisez OpenCode avec une clé `xai` à l’adresse propre de xAI, ou connectez Grok Build sous **Outils d’IA**. Dans cette version, aucun outil ne fonctionne avec une clé `xai` dotée d’une `base_url` personnalisée. |
| Démarrage | Sous Linux, les préréglages ask, read-only, edits-only et edits-and-commands lancent le bac à sable propre à Grok, qui nécessite bubblewrap (`bwrap`). Sans lui, le démarrage est refusé avant que quoi que ce soit ne s’exécute, et le message nomme le paquet. L’image de conteneur officielle n’embarque pas bubblewrap : installez-le sur l’hôte du moteur pour démarrer des sessions Grok Build. |
| Répondre, arrêter, reprendre | Une session reprise poursuit la même conversation. |

Autres règles d’exploitation : [Exploiter une session de fournisseur](/fr/how-to/operate-provider-sessions/).
