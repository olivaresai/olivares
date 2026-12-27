---
title: "Module XX — multi-tenancy et gestion des organisations"
description: >-
  À qui appartiennent les données d'un serveur, comment il les garde séparées et ce
  qui sépare les équipes d'une organisation, par édition.
---

Le module XX garde les données d'une organisation séparées de celles d'une autre. Cette séparation est
dans toutes les éditions. Un serveur a une organisation ; plusieurs organisations sur un même serveur
font partie d'Olivares AI Enterprise.

## L'organisation

La configuration initiale du serveur crée l'organisation. Les personnes, les espaces de travail, les
dossiers, les sessions, les fournisseurs et l'enregistrement signé lui appartiennent. Dans les autres
éditions, le serveur refuse une deuxième organisation et nomme Olivares AI Enterprise.

## Les équipes dans l'organisation

| Pour séparer | Utilisez | À partir de |
|---|---|---|
| Ce qu'une personne peut faire | Les rôles intégrés : Lecteur, Développeur, Administrateur et Propriétaire | Olivares AI Community |
| Les fichiers de chaque projet | Des espaces de travail et des dossiers, partagés par les personnes du serveur | Olivares AI Community |
| Un dossier pour une personne | Un dossier accordé à cette personne, pour lire ou pour travailler | Olivares AI Engineer |
| Une personne qui n'a besoin que de ses dossiers | Le rôle Membre : des sessions et l'explorateur de fichiers dans les dossiers qui lui sont confiés, sans terminal, sans Git et sans données de toute l'organisation | Olivares AI Business |
| Une équipe ou un département | Des groupes et des départements : leurs membres, leurs propres administrateurs, une limite de permissions, et les dossiers et fournisseurs qui leur sont accordés | Olivares AI Business |

[Identité, permissions et gouvernance](/fr/reference/modules/vi-governance/) décrit les rôles et les
permissions.

## Comment les données restent séparées

Chaque enregistrement porte l'identifiant de son organisation, `tenant_id`. Le serveur trouve
l'organisation d'après le compte ou le jeton de la requête, et un compte n'atteint que les
organisations dont il fait partie. La base de données le vérifie une seconde fois :

- **PostgreSQL** applique la sécurité au niveau des lignes à chaque table qui a un `tenant_id`, même
  pour le propriétaire de la table. Une requête sans organisation échoue ; elle ne renvoie pas un
  résultat vide.
- **SQLite** n'a pas de sécurité au niveau des lignes. Le serveur ajoute l'organisation à chaque
  requête, et un déclencheur arrête une écriture pour une autre organisation.

À chaque démarrage, le serveur vérifie que toutes ces tables ont leur protection. S'il en manque une,
le serveur ne démarre pas.

## Limites

- **Un seul rôle de base de données sur PostgreSQL.** Si un rôle fait tout, il est propriétaire des
  tables et peut retirer leur protection. `olivares db init --owner-role` rend un deuxième rôle
  propriétaire. Les étapes sont dans le
  [guide PostgreSQL](/fr/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
- **Le fichier sur SQLite.** Une personne qui peut lire le fichier de la base peut tout y lire.
  Protégez le répertoire de données avec les droits du système et un disque chiffré.
