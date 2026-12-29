---
title: Démarrage rapide
description: >-
  Installez Olivares AI sur un serveur Linux avec deux commandes, ouvrez-le depuis votre ordinateur et lancez la première session avec Claude Code ou un autre outil d'IA.
---

Il vous faut un serveur Linux où vous pouvez utiliser `sudo`, et un ordinateur avec un navigateur.

## 1. Installez-le sur le serveur

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

La première commande installe le paquet signé et démarre le service. La seconde affiche un jeton de configuration à usage unique.

Pour Docker, Windows, macOS ou une image de serveur prête à l’emploi, voir [les autres façons d’installer](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Pour toute une entreprise, voir [installer sur votre réseau](/fr/how-to/install-on-your-network/).

**Pour l’essayer sans root**, exécutez plutôt ces commandes et laissez le terminal ouvert :

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` affiche l’adresse et le jeton. Sur Ubuntu 24.04 et les versions suivantes, l’installateur propose à la place le paquet signé et demande avant d’exécuter `sudo`.

## 2. Ouvrez-le depuis votre ordinateur

1. Ouvrez `https://<server>:8443`. Le navigateur vous avertit, car le serveur signe son propre certificat. La page `https://<server>:8443/trust` montre comment lui faire confiance une fois pour toutes.
2. Collez le jeton, puis saisissez votre e-mail et un mot de passe. Vous êtes maintenant l’administrateur.
<!-- olv-act: first-admin -->

## 3. Connectez-vous à un outil

Ouvrez **Outils d’IA**, installez celui que vous voulez et connectez-vous avec votre propre compte. Pour une clé d’API ou un modèle local, choisissez **Fournisseurs** : voir [ajouter un fournisseur](/fr/how-to/add-a-provider/).

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="La boîte de dialogue de connexion à Claude Code : un bouton ouvre la page de connexion et un champ reçoit le code de cette page.">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="La boîte de dialogue de connexion à Claude Code : un bouton ouvre la page de connexion et un champ reçoit le code de cette page.">

## 4. Lancez une session

1. Ouvrez **Sessions** et choisissez **Nouvelle session**.
2. Choisissez l’outil et un dossier du serveur.
3. Appuyez sur **Démarrer** et écrivez ce que vous voulez faire.

L’agent travaille sur le serveur : vous pouvez fermer le navigateur et revenir plus tard. Dans la session, **Ouvrir un terminal** donne un terminal dans le même dossier, et **Modifications** montre le diff.

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="Une session : la conversation, chaque commande et chaque modification, et les fichiers modifiés.">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="Une session : la conversation, chaque commande et chaque modification, et les fichiers modifiés.">

## Si quelque chose vous arrête

- **La page ne s’ouvre pas :** ouvrez le port TCP 8443 dans le pare-feu du serveur.
- **`this server cannot confine sessions` :** le serveur est un Mac, ou son Linux ne permet pas le confinement. Sur Mac ou Windows, exécutez-le dans [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
- **Autre chose :** exécutez `olivares doctor` sur le serveur et dites-nous dans [Discussions](https://github.com/olivaresai/olivares/discussions) où cela s’est arrêté.

## Ensuite

- [L’installer pour une équipe](/fr/how-to/install-on-your-network/) : le nom, le certificat et les premières personnes.
- [Vérifier l’enregistrement signé](/fr/tutorials/zero-to-graph/) de ce qui a été exécuté.
- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).
- [Ce que chaque outil peut faire](/fr/reference/supported-tools/), et [les limites](/fr/start/honesty-and-limits/).
