---
title: Limites
description: >-
  Ce qu'Olivares AI ne fait pas aujourd'hui : l'IA dont il a besoin, les serveurs sur lesquels il
  fonctionne, ses limites de taille, ce qui n'est pas terminé et les certificats qu'il n'a pas.
---

Cette page dit ce qu'Olivares AI ne fait pas.
La version actuelle est **<!-- release -->1.0.6<!-- /release -->**.

## L'IA

- **Olivares AI n'a pas de modèle d'IA à lui.** Vous apportez un compte ou une clé pour chaque outil,
  ou vous exécutez un modèle local.
- **Claude, Gemini, GPT et Grok fonctionnent chez leurs éditeurs.** Ce que vous leur demandez quitte
  votre serveur. Seul un modèle que vous exécutez vous-même, par exemple avec Ollama ou vLLM, garde
  tout sur vos machines et fonctionne sans accès à internet.
- **Chaque personne utilise son propre compte ou sa propre clé.** Pour que plusieurs personnes utilisent
  la même clé, ajoutez-la comme clé de l'organisation avec Olivares AI Engineer.
- **Grok Build, Cursor CLI, GitHub Copilot et Muse Code n'utilisent pas les clés que vous enregistrez.**
  Ils fonctionnent avec leur propre connexion. [Outils pris en charge](/fr/reference/supported-tools/)
  montre ce que chaque outil peut faire.
- **Olivares AI n'entraîne pas de modèles et ne les ajuste pas.**

## Le serveur

- **Les sessions ont besoin de Linux.** Sous Windows, utilisez WSL 2 ou Docker Desktop. Sous macOS,
  utilisez Docker Desktop : un serveur qui s'exécute directement sur macOS ne démarre aucune session et
  répond HTTP 502.
- **Une session que Linux ne peut pas confiner ne démarre pas.** `olivares doctor` dit ce qu'il faut au
  serveur.
- **Olivares AI n'est pas un pare-feu.** Votre routeur, votre pare-feu et votre DNS décident de ce
  qu'une session atteint sur votre réseau.
- **Une installation est un serveur.** Un serveur de secours, les collecteurs distants et Kubernetes
  font partie d'Olivares AI Business.
- **Il n'y a pas de version hébergée.** C'est vous qui faites tourner le serveur.
- **Le serveur ne se met pas à jour tout seul.** Le gestionnaire de paquets de votre système peut
  [le faire pour vous](/fr/how-to/install-from-packages/#mises-à-jour-automatiques).
- **Une version plus ancienne n'ouvre pas une base de données modifiée par une version plus récente.**
  Faites une [sauvegarde](/fr/how-to/backup-and-restore/) avant chaque mise à jour.

## Tailles

| Quoi | Limite |
|---|---|
| Personnes | Aucune, dans aucune édition |
| Sessions en même temps | Aucune par défaut. `OLIVARES_SESSION_MAX_PER_USER` en fixe une par personne |
| Mémoire d'une session | La moitié de la mémoire du serveur par défaut, là où le serveur peut l'appliquer. `OLIVARES_SESSION_MEMORY_MAX` la change |
| Image dans un message | 3,75 Mio chacune, jusqu'à 100 dans un message |
| Document dans un message | 64 Mio |
| Fichier que vous ouvrez dans la console ou envoyez dans un dossier | 5 Mio par défaut. `olivares agent workspace add --max-read` fixe une autre limite pour un dossier |

## Pas encore terminé

- **La plupart des routes de modules de l'API sont en bêta.** Les {{core-paths}} chemins de
  l'[API stable](/reference/api/) ne cassent pas au sein de 1.x. Les
  [routes bêta](/reference/api-beta/) peuvent changer à chaque version.
- **Les bibliothèques clientes ne sont pas sur npm, PyPI ni Maven Central.**
  [Prenez-les dans le dépôt](/fr/how-to/use-the-client-sdks/).
- **La carte des accès (Olivares AI Engineer) ne devine pas.** Certains systèmes de stockage, comme Redis,
  SQLite et D1, n'enregistrent pas qui a lu ou écrit : la carte y indique `unknown`. Quand plusieurs
  agents partagent un compte, elle indique `approximate`.
- **Deploy (Olivares AI Business) ne change rien tant que vous n'avez pas connecté d'exécuteur.** Avant
  cela, il planifie chaque changement et demande une approbation.
- **Splunk (Olivares AI Business) reçoit le registre par HEC ou par un Universal Forwarder.** Il n'y a
  pas de sortie native de Splunk à Splunk.

## Certificats et assistance

- **Il n'y a ni rapport SOC 2, ni certificat ISO 27001, ni test d'intrusion par un tiers.**
  [Confiance et approvisionnement](/fr/explanation/security/trust-and-procurement/) dit ce que vous
  pouvez vérifier vous-même.
- **Olivares AI Community n'a pas de service d'assistance.** Posez vos questions dans les
  [GitHub Discussions](https://github.com/olivaresai/olivares/discussions). Olivares AI Business
  comprend une assistance par e-mail.

Si une commande ne fait pas ce que dit cette documentation,
[ouvrez un ticket](https://github.com/olivaresai/olivares/issues). Pour un problème de sécurité, écrivez
à **security@olivares.ai**.
