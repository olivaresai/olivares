---
title: "Ingestion en direct"
description: >-
  La partie du serveur qui transmet à d'autres modules des faits sur les sessions en cours. Elle ne
  transmet jamais le contenu d'un prompt, d'une réponse ou d'un fichier.
---

**Édition :** toutes les éditions, à partir d'Olivares AI Community.

L'ingestion en direct transmet à d'autres modules des faits sur les sessions en cours. Elle n'a ni page
ni API à elle, et les sessions n'en ont pas besoin. Un administrateur l'active ou la désactive dans
**Paramètres > Modules**.

| Ce qu'elle transmet | Qui l'utilise | Quand |
|---|---|---|
| Les noms de ce qu'utilise une session : le chemin d'un fichier, une adresse web sans sa requête, le nom d'un programme, un outil MCP | Les garde-fous d'Olivares AI Engineer, qui cherchent des secrets et des données personnelles dans ces noms | Seulement quand vous l'activez |
| Le coût des appels de modèles que le serveur fait lui-même | Les chiffres de coût de la console | Toujours |

Elle ne transmet que des noms et des nombres. Le contenu des prompts, des réponses, des fichiers et des
commandes reste où il est.

## Chercher des secrets dans les noms

Avec Olivares AI Engineer installé depuis un paquet, définissez la variable sur le serveur et
redémarrez-le :

```bash
echo 'OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS=1' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

Les garde-fous peuvent alors trouver un secret dans le chemin d'un fichier. Ils ne trouvent pas un secret
à l'intérieur d'un fichier, d'un prompt ou d'une réponse, car l'ingestion en direct ne transmet pas ce
contenu.

## Pages liées

- [Tous les modules](/fr/reference/modules/overview/)
- [Variables d'environnement](/fr/reference/configuration/)
