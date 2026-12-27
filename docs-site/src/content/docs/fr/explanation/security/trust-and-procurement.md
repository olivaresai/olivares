---
title: Confiance et approvisionnement
description: >-
  Ce que l'équipe sécurité d'un acheteur peut vérifier aujourd'hui : la préparation à la
  certification (sans affirmation), le périmètre d'un test d'intrusion, le support,
  l'accessibilité et des preuves de conformité lisibles par machine, ainsi que ce qui
  n'existe pas encore.
---

Cette page est le point d'entrée pour les équipes sécurité, conformité et
approvisionnement qui évaluent Olivares AI. Une règle s'applique dans le code comme dans
le texte : **énoncer ce qui est construit et vérifiable ; ne jamais revendiquer une
attestation qui n'existe pas.** Dans Olivares AI Business, le module de conformité signale
une exigence étayée uniquement par des preuves de conception comme `by_design`, jamais
`satisfied`, et chaque framework du catalogue porte un avertissement qui dit ce que la
correspondance ne prouve pas.

:::note[État actuel, sans surprises]
Olivares AI ne détient **aucun rapport SOC 2, aucun certificat ISO/IEC 27001 ou
42001**, n'a **pas encore fait l'objet d'un test d'intrusion par un tiers**, et
**ne figure pas** dans le CSA STAR Registry. Aucune date n'est fixée. Ce qui existe est un
package de préparation que vous pouvez vérifier : il relie des exigences aux capacités du
produit et à des preuves. FedRAMP/ATO est explicitement hors périmètre pour le produit
auto-hébergé.
:::

## Le package de confiance

Le package complet destiné aux acheteurs réside dans le dépôt sous
`docs/trust/` :

- **Préparation à la certification** — des exigences de SOC 2 Type II,
  ISO/IEC 27001:2022 et ISO/IEC 42001:2023, chacune avec la capacité du produit et la
  preuve qui l'étaye. On y trouve ce qu'un auditeur demande sur l'IA : journaux des
  prompts et des interactions, versions des modèles, lignage et liste des fournisseurs de
  LLM. Les documents disent quelles preuves nécessitent une édition payante.
- **Banque de réponses aux questionnaires** — des réponses fournisseur pour les domaines
  du Shared Assessments SIG 2026, avec la date de leur dernière révision. Le package
  contient aussi des auto-évaluations sur les questionnaires CSA CAIQ v4 et AI-CAIQ.
- **Tests d'intrusion** — aucun test par un tiers n'a été réalisé et aucun n'est
  commandé ; il n'y a donc pas de date. Le document dit ce qu'un test couvrira et ce que
  les clients recevront. Les constats suivront les objectifs de remédiation de CVE publiés
  dans `SECURITY.md`.
- **Architecture de référence** — topologies de déploiement (nœud unique, HA
  actif-passif, multi-région, air-gapped), zones de confiance, mesures datées de
  dimensionnement avec leurs limites de charge, estimations de planification,
  objectifs RPO/RTO et surface d'intégration IdP/SIEM/ITSM/KMS.
- **Artefacts d'approvisionnement UE** — un modèle pour la documentation technique de
  l'Annexe IV de l'EU AI Act, qui dit quelles preuves le serveur fournit et ce que vous
  rédigez vous-même, et une table de correspondance clause par clause vers les clauses
  contractuelles types MCC-AI de la Commission (variantes High-Risk et Light).
- **Dossier de sûreté des agents** — un modèle d'argumentation structurée de
  type CAE, prospectif, avec des colonnes de risque résiduel.
- **Risque mono-fournisseur** — ce qui se passe si le fournisseur disparaît. Olivares AI
  Community, le build AGPL, continue de fonctionner : il n'a besoin d'aucune clé de
  licence, n'appelle jamais le fournisseur, et vous pouvez le reconstruire à partir du
  code source public. Olivares AI Engineer et Olivares AI Business sont construits
  séparément et distribués en privé. Une licence achetée en ligne renouvelle un bail de 72
  heures auprès de notre service de licences. Sans ce service, les fonctions payantes
  s'arrêtent à la fin du bail ; le serveur, les fonctions de Community et vos données
  restent.

## Ce que vous pouvez vérifier sans nous faire confiance

Vous exploitez le serveur ; vous pouvez donc vérifier ces points vous-même :

- **Releases :** signatures cosign, SBOM, provenance SLSA Build L3 (SLSA v1.2), OpenVEX — voir
  [Vérifier une release](/fr/how-to/verify-a-release/).
- **Contact de sécurité et divulgation :** le canal de signalement, le délai de
  divulgation coordonnée et les objectifs de remédiation de CVE sont publiés dans `SECURITY.md` et
  annoncés de façon lisible par machine sur [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)
  (RFC 9116), de sorte qu'un scanner ou un chercheur trouve le canal sans avoir à demander.
- **Altérations détectables :** l'audit ledger en ajout seul, chaîné par hachage et signé
  par événement se vérifie hors ligne — voir le
  [modèle de sécurité](/fr/explanation/security/security-model/).
- **Preuves de conformité en direct (Olivares AI Business) :** le statut des frameworks,
  l'analyse des écarts, les packages de preuves scellés (JSON/CSV/OSCAL), les AIBOM des
  modèles (CycloneDX 1.6 / SPDX 3.0.1 AI profile) et le calendrier réglementaire sont des
  réponses d'API qu'un script peut lire. Le produit conserve les dates et les
  correspondances comme des données figées par version. Les model cards font partie
  d'Olivares AI Engineer.
- **Affirmations opérationnelles :** distinguez objectifs d'exploitation,
  mesures historiques à périmètre défini et engagements envers le client. Les
  objectifs SLO et RPO/RTO ne sont pas des références mesurées ; les observations
  de dimensionnement valent uniquement pour la charge et la plateforme consignées.
  Les temps de restauration SQLite mesurés ne qualifient ni la reprise PostgreSQL
  ni une reconstruction complète avec clés, autorisations et rapprochement des
  effets externes. Consultez `deploy/support-matrix.md`,
  `docs/17-PRODUCTION-READINESS-SLO.md` et `docs/SIZING-AND-CAPACITY.md` pour le
  statut de qualification, la provenance et les limites.

## Support et accessibilité

- Olivares AI Business inclut une assistance par e-mail pendant les heures ouvrées, au mieux
  des moyens disponibles et sans objectif de réponse. Olivares AI Enterprise ajoute des objectifs
  non contraignants de première réponse convenus dans le contrat. Le modèle de
  support et la procédure d'escalade sont publiés dans `SUPPORT.md` et dans
  l'[offre actuelle](https://olivares.ai/pricing) ; la chaîne d'escalade ne compte
  aujourd'hui qu'une seule personne.
- Le rapport de conformité en matière d'accessibilité est une auto-évaluation sur
  **VPAT 2.5Rev INT** (WCAG 2.1/2.2 AA + Revised Section 508 + EN 301 549 V3.2.1) dans
  `docs/accessibility/VPAT-olivares-admin.md`. Personne n'a encore testé la console avec un
  lecteur d'écran, et le rapport le dit.
- La console est disponible en 11 langues : anglais, espagnol, allemand, français,
  italien, japonais, coréen, russe, chinois, ukrainien et portugais. Le document sur les
  langues du package de confiance dit quelles traductions attendent encore la relecture
  d'un locuteur natif.

## Centre de confiance public

Le [Centre de confiance](https://olivares.ai/trust) du site web du produit explique les
mêmes preuves de release sur une page publique : provenance SLSA Build L3, signatures
cosign, SBOM, avis OpenVEX et script de vérification. Si vous détenez une licence
commerciale, le [portail client](https://licenses.olivares.ai/portal) affiche aussi les
étapes de vérification de la release actuelle.

## Où aller ensuite

- [Modèle de sécurité](/fr/explanation/security/security-model/) — comment la
  plateforme se défend.
- [Modèle de menaces](/fr/explanation/security/threat-model/) — adversaires et
  frontières de confiance.
- [Limites](/fr/start/honesty-and-limits/) — ce qui fonctionne
  aujourd'hui par rapport à ce qui est prévu, à l'échelle du produit.
- [Centre de confiance](https://olivares.ai/trust) — vérification publique de la chaîne d'approvisionnement et statut de conformité.
