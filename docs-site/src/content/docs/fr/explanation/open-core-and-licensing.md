---
title: Open core et licences
description: >-
  Olivares AI Community est gratuit et open source sous AGPL-3.0-only. Le SDK, les connecteurs et les
  bibliothèques clientes sont sous Apache-2.0. Olivares AI Engineer, Business et Enterprise sont commerciaux.
---

Olivares AI Community est gratuit et open source, pour un nombre illimité de personnes. Olivares AI
Engineer, Olivares AI Business et Olivares AI Enterprise ajoutent des capacités qu'une licence active.
Leur code est privé et n'est pas dans le dépôt public.

## Ce qui est open source

Chaque fichier source indique sa licence dans ses premières lignes.

| Dossier | Licence | Ce qu'il contient |
|---|---|---|
| `cmd/`, `core/` | **AGPL-3.0-only** | Le serveur et sa ligne de commande |
| `modules/` | **AGPL-3.0-only** | Les modules de Community, comme les sessions, les fichiers, les approbations, les documents et la publication avec Git |
| `web/` | **AGPL-3.0-only** | La console |
| `sdk/`, `connectors/`, `clients/` | **Apache-2.0** | Le SDK, les connecteurs et les bibliothèques clientes |
| Hors du dépôt | **Commerciale** | Les éditions payantes, livrées sous forme de programmes et de paquets signés |

## Ce que les licences vous permettent

- **L'exécuter sur votre propre serveur.** Vous pouvez utiliser, étudier, modifier et partager Olivares AI
  Community. Si vous le modifiez et que d'autres personnes utilisent votre version à travers un réseau,
  l'AGPL dit que vous devez leur proposer votre code modifié. Si vous l'exécutez tel quel, cette
  obligation ne s'applique pas.
- **Écrire un connecteur.** Le SDK est sous Apache-2.0 : vous choisissez la licence de votre connecteur,
  même privée. Un connecteur utilise le SDK et n'importe jamais le code du serveur.
- **Construire un produit par-dessus sans les obligations de l'AGPL.** Écrivez à
  **enterprise@olivares.ai** pour obtenir une licence commerciale.

## Ce que coûte chaque édition

| Édition | Prix | Ce que vous obtenez |
|---|---|---|
| Olivares AI Community | Gratuit | Des sessions avec les outils d'IA officiels, les fichiers, le terminal, Git, vos propres approbations, le registre signé et les sauvegardes. Aucune licence. |
| Olivares AI Engineer | 19 USD par mois ou 190 USD par an | Tout Community, plus les clés partagées de l'organisation, les skills, la connaissance, les serveurs MCP, les règles, la carte des accès, et l'usage et les limites. Un serveur actif à la fois. |
| Olivares AI Business | 99 USD par mois ou 990 USD par an | Tout Engineer, plus la connexion avec l'identité de l'organisation, les départements, les budgets, la conformité, l'export du registre, la haute disponibilité et la flotte. Une entité légale et un serveur actif à la fois. |
| Olivares AI Enterprise | Par contrat | Tout Business, plus ce que le contrat précise, comme plusieurs organisations, plusieurs serveurs actifs, l'installation sans accès à internet et des versions à long terme. |

Le prix est par serveur, jamais par personne : aucune édition ne limite le nombre d'utilisateurs. Une
licence est active sur un serveur à la fois, et vous pouvez
[la déplacer vers un autre serveur](/fr/how-to/install-a-license/#déplacer-la-licence-vers-un-autre-serveur).

Olivares AI Business comprend quatre familles de capacités : **Regulated Operations**,
**AI Runtime Security**, **Compliance Packs** et **Identity & Scale**. Un administrateur active ou
désactive chacune d'elles. Aucune n'est vendue séparément.

Olivares AI Server est l'image d'installation qui prépare une machine avec Olivares AI Community.

[`docs/editions.md`](https://github.com/olivaresai/olivares/blob/main/docs/editions.md) énumère chaque
capacité avec son édition. La [page des tarifs](https://olivares.ai/pricing) donne les prix actuels.

## Ce que fait une licence

**Olivares AI Community n'a pas besoin de licence et ne nous contacte jamais.** Il ne contient pas le code
des éditions payantes. Si vous lui demandez une capacité payante, la réponse nomme l'édition : l'API répond
`403 edition_required` ou `501 business_required`, et la ligne de commande se termine avec le code 9. Une
licence n'ajoute pas de code à ce programme :
[installez à sa place le programme des éditions payantes](/fr/how-to/install-a-license/). Vos données
restent où elles sont.

**Une licence achetée en ligne demande une activation.** Votre serveur vérifie la licence lui-même, puis
renouvelle environ toutes les 12 heures un bail de 72 heures auprès de `licenses.olivares.ai`. S'il ne peut
pas joindre cette adresse, les capacités payantes fonctionnent jusqu'à la fin du bail.

**Un contrat Olivares AI Enterprise peut inclure une licence hors ligne.** Un serveur avec cette licence ne
nous contacte jamais.

**Quand une licence se termine, vous gardez vos données.** Les capacités payantes refusent tout nouveau
travail. Community continue de fonctionner, aucun compte n'est limité ni supprimé, et vous pouvez lire,
exporter et supprimer ce que vous avez enregistré.

## Pourquoi ce modèle

L'AGPL garde le produit ouvert : qui propose une version modifiée doit partager la modification.
Apache-2.0 sur le SDK et les connecteurs permet à chacun de connecter un outil à ses propres conditions.
Les éditions payantes financent le travail.

## Contribuer

Signez chaque commit (DCO), et signez une fois l'accord de contribution (CLA) avant l'intégration de votre
première modification. Le
[guide de contribution](https://github.com/olivaresai/olivares/blob/main/.github/CONTRIBUTING.md) donne les
étapes.

## Voir aussi

- [Installer une licence](/fr/how-to/install-a-license/) : l'activer, passer au programme payant et la déplacer.
- [Limites](/fr/start/honesty-and-limits/) : ce qu'Olivares AI ne fait pas.
- [Modèle de sécurité](/fr/explanation/security/security-model/) : comment le serveur protège ce qu'il enregistre.
