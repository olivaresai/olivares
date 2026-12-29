---
title: Identité
description: Posture d’identité en lecture seule et fédération d’identité de charge de travail, sélectionnables séparément de la gouvernance.
---

**Édition :** toutes les éditions, à partir d’Olivares AI Community.

`identity` est le module de posture d’identité en lecture seule. Il est **sélectionné par défaut**
sur une installation neuve et nécessite la [gouvernance](/fr/reference/modules/vi-governance/). Son
descripteur est `olivares.identity-console` ; son nom sélectionnable et son espace de noms d’API
sont `identity`. Partager le paquet de gouvernance n’en fait pas le même module que la
gouvernance.

La page **Personnes** de la console montre chaque personne, son rôle et sa dernière activité :

<img class="light:sl-hidden" src="/console/identity-dark.png" alt="Personnes : chaque personne avec son rôle, ses comptes des outils d’IA et sa dernière activité, à côté de ce que chaque rôle peut faire.">
<img class="dark:sl-hidden" src="/console/identity-light.png" alt="Personnes : chaque personne avec son rôle, ses comptes des outils d’IA et sa dernière activité, à côté de ce que chaque rôle peut faire.">

Toutes les éditions servent l’état de connexion de l’authentification avec le fournisseur d’identité d’une organisation sur `/v1/m/identity/sso` ; configurer ce fournisseur relève d’Olivares AI Business. La fédération d’identité de charge de travail (WIF), la posture des clés externes et la résidence de l’espace de travail nécessitent Olivares AI Business : en dessous de Olivares AI Business, leurs routes (`/v1/m/identity/wif`, `/v1/m/identity/external-keys` et `/v1/m/identity/residency`) répondent `403 edition_required` en nommant Olivares AI Business, et la console masque leurs vues. Le cycle de vie des identités gérées, que sert la gouvernance, relève lui aussi de Olivares AI Business ; voir la fin de cette page. Sélectionner `identity` n’ajoute aucune capacité de Olivares AI Business à une version Olivares AI Community.

Dans Olivares AI Business, le graphe WIF distingue la configuration déclarée de la configuration
observée lorsqu’une source en direct est disponible. La présence d’un certificat est un booléen ;
la réponse n’expose ni le contenu des certificats, ni les clés du fournisseur, ni les jetons
d’identité.

Ce sont des vues en lecture seule. Elles ne créent ni ne modifient d’objets de fédération du
fournisseur. Les fournisseurs de posture non configurés indiquent leur disponibilité et la raison ;
un graphe déclaré vide ne prouve pas qu’une fédération en direct soit configurée. Les routes
exigent `governance:idposture:read`.

Utilisez **Paramètres > Modules** dans la console, ou la CLI :

```sh
olivares modules ls
olivares modules on identity
olivares modules off identity
```

Le cycle de vie des identités gérées et l’autorisation d’annuaire sont des capacités de
gouvernance de Olivares AI Business. Voir la [référence de la CLI](/fr/reference/cli/#command-olivares-identity)
pour les commandes de posture.

Avec Olivares AI Business, `olivares identity wif` lit le graphe de fédération.
