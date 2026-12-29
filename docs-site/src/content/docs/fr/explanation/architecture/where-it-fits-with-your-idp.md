---
title: Où Olivares AI s'insère par rapport à votre IdP
description: >-
  Olivares AI n'est pas un fournisseur d'identité. Chaque édition a ses propres
  comptes. Olivares AI Business connecte aussi les personnes avec votre fournisseur
  d'identité et lit les identités de vos personnes et de vos agents.
sidebar:
  order: 3
---

Olivares AI n'est pas un fournisseur d'identité (IdP) et ne remplace pas le vôtre. Cette page
explique comment les personnes se connectent dans chaque édition et ce que le serveur lit dans votre
annuaire.

## Les personnes

- **Chaque édition a ses propres comptes.** Une personne se connecte avec un mot de passe ou une clé
  d'accès (passkey), et le serveur conserve le compte. Le nombre de comptes n'est pas limité.
- **Olivares AI Business connecte votre fournisseur d'identité.** Les personnes se connectent avec un
  fournisseur OIDC ou SAML, par exemple Keycloak, Okta ou Microsoft Entra ID.
- **Identity & Scale, une famille d'Olivares AI Business, connecte votre annuaire.** Elle ajoute LDAP
  et Active Directory, plusieurs fournisseurs à la fois, des groupes qui donnent un rôle, et SCIM :
  une personne qui quitte votre annuaire perd aussi l'accès à Olivares AI.

Dans Olivares AI Community et Olivares AI Engineer, les personnes se connectent avec les comptes du
serveur. Si vous essayez d'ajouter un fournisseur d'identité, le serveur refuse et nomme l'édition
qui le propose.

<img class="light:sl-hidden" src="/overview/06-identity-dark.webp" alt="Personnes dans Olivares AI Business : chaque personne avec son rôle, ses comptes et sa dernière activité, à côté de ce que chaque rôle peut faire.">
<img class="dark:sl-hidden" src="/overview/06-identity-light.webp" alt="Personnes dans Olivares AI Business : chaque personne avec son rôle, ses comptes et sa dernière activité, à côté de ce que chaque rôle peut faire.">

## Les agents

Les plateformes cloud donnent désormais à chaque agent sa propre identité. Avec Identity & Scale,
Olivares AI Business lit ces identités :

| Registre | Ce que le serveur lit |
|---|---|
| Microsoft Entra Agent ID | Les agents et leurs blueprints, propriétaires et sponsors. Un blueprint qui se connecte avec un secret est signalé comme constat |
| AWS AgentCore Identity | Les agents et leurs identités de charge de travail |
| Google Agent Identity | Les agents et leur SPIFFE ID |
| SPIRE | Les charges de travail enregistrées dans votre serveur SPIRE, à partir d'un export que vous fournissez |

Cela ne change rien dans le registre. Sans identifiants, le serveur ne lit rien.

La [carte des accès](/fr/reference/glossary/#carte-des-accès), à partir d'Olivares AI Engineer, montre quelle identité se trouve
derrière chaque accès et [avec quelle certitude](/fr/reference/glossary/#attribution) le serveur le sait.

## Ce qui ne change pas

Vous gardez votre fournisseur d'identité, votre annuaire et votre registre d'agents. Rien n'en sort :
le serveur fonctionne sur votre propre infrastructure et les lit directement.

Il n'y a pas de télémétrie obligatoire. Olivares AI Community n'appelle jamais Olivares AI. Olivares
AI Engineer et Olivares AI Business achetés en ligne renouvellent leur licence auprès de
`licenses.olivares.ai`, et un contrat Olivares AI Enterprise peut inclure une licence qui ne demande
aucun appel.
[Ce qui quitte votre réseau](/fr/explanation/security/security-model/#auto-hébergé--le-client-décide-de-ce-qui-franchit-son-périmètre)
donne tous les cas.
