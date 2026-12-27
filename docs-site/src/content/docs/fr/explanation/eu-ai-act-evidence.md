---
title: Preuves pour le règlement IA de l'UE à partir des données d'exécution
description: >-
  Ce que demande le règlement IA de l'UE, les enregistrements qu'un serveur
  Olivares AI conserve déjà, ce que vous rédigez vous-même et la date
  d'application des règles sur le haut risque.
---

Le règlement IA de l'UE (règlement (UE) 2024/1689) demande des enregistrements : ce qu'un système d'IA a
fait, qui l'a surveillé et qui pouvait l'arrêter. Un serveur qui démarre les outils et enregistre leur
travail en possède déjà beaucoup.

:::caution[Ceci n'est pas un avis juridique]
Aucun fichier d'Olivares AI n'est un certificat. Vos obligations dépendent de deux questions à poser à
votre conseil : votre système est-il à haut risque, et en êtes-vous le fournisseur ou le déployeur ?
:::

## Ce qu'Olivares AI vous donne

| Article | La loi demande | Olivares AI vous donne | Édition |
|---|---|---|---|
| 4 | Des mesures pour que votre personnel comprenne mieux l'IA | Un fichier avec vos conditions d'usage de l'IA, qui les a acceptées et quand, et les formations que vous avez enregistrées | Business |
| 9 | Un système de gestion des risques | Un niveau de risque suggéré pour chaque agent. Une personne décide | Business |
| 11 et annexe IV | Une documentation technique | Un fichier par système d'IA. Il marque les sections que vous devez rédiger | Business |
| 12 | Un enregistrement automatique des événements | Le [registre signé](/fr/reference/glossary/#registre-signé-ledger). `olivares audit verify` montre si quelqu'un l'a modifié | Toutes les éditions |
| 14 | Des personnes qui peuvent surveiller et arrêter le système | Des [approbations](/fr/how-to/cookbook/hitl-approvals/) avant une action, et le [coupe-circuit](/fr/how-to/cookbook/kill-switch-drill/) | Toutes les éditions |
| 15 | Exactitude, robustesse et sécurité | Les résultats des tests que vous faites sur les réponses d'un modèle (évaluations) | Engineer |
| 19 et 26 | Des journaux automatiques conservés au moins six mois | Le registre signé reste sur votre serveur, et aucune planification de conservation ne l'efface | Toutes les éditions |
| 72 | Un plan pour surveiller le système en service | Des constats de sécurité, des alertes et les accès que personne n'attendait | Engineer |

Chaque édition contient les précédentes : Community, Engineer, Business.

## Ce que vous rédigez vous-même

- La finalité du système, sa conception et les raisons de vos choix.
- Les données d'entraînement, leur qualité et leurs biais, et la puissance de calcul utilisée.
- L'avis qui dit aux personnes qu'elles parlent à une IA, et le marquage des contenus générés par IA
  (article 50).
- La déclaration UE de conformité (article 47).

## À partir de quelle date

Le règlement (UE) 2026/1744 a reporté les règles sur les systèmes à haut risque : au **2 décembre 2027**
pour ceux de l'annexe III et au **2 août 2028** pour ceux de l'annexe I. D'autres articles ont leurs propres
dates. Olivares AI Business les affiche, chacune avec sa source, dans
**Conformité > Calendrier réglementaire**, et `olivares compliance calendar --framework eu_ai_act` imprime
la même liste.

## Obtenir les fichiers

Il faut Olivares AI Business.

- **Dossier de preuves.** Dans **Conformité > Preuves**, choisissez le règlement IA de l'UE et exportez le
  dossier en JSON, CSV ou OSCAL. Le dossier est scellé : une modification ultérieure se voit.
- **Fichier de l'annexe IV.** Envoyez vos propres notes, en JSON, à
  `POST /v1/m/compliance/eu-ai-act/annex-iv?system_ref=<system>`. Les sections que le serveur ne peut pas
  remplir indiquent `operator_input_required`. Téléchargez le fichier depuis
  `GET /v1/m/compliance/eu-ai-act/annex-iv/{id}/export`.
- **Fichier sur la maîtrise de l'IA.** `GET /v1/m/compliance/eu-ai-act/literacy/export` le renvoie en JSON
  ou CSV.

La console n'a pas encore de page pour les deux derniers. Un serveur Olivares AI Business décrit ces routes
dans `/openapi.beta.json`.

## Où sont les enregistrements

Sur votre propre serveur, dans une base de données que vous gérez. Vous décidez où envoyer une copie. Ce que
les personnes demandent à un outil va à l'éditeur de son modèle : [Limites](/fr/start/honesty-and-limits/) dit lesquels.
