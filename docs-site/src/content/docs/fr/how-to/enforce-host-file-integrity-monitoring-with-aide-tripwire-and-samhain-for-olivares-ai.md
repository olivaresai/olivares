---
title: "Appliquer la surveillance d'intégrité des fichiers hôtes (FIM) avec AIDE, Tripwire et Samhain pour Olivares AI"
description: >-
  Déployez une surveillance cryptographique d'intégrité des fichiers hôtes (FIM) avec AIDE,
  Tripwire Enterprise et Samhain sur les binaires Olivares AI, les unités systemd,
  /etc/olivares/, les modules SELinux et les magasins de confiance avec bases signées hors hôte.
---

Les déploiements auto-hébergés d'Olivares AI protègent les événements applicatifs grâce à
un journal d'audit en ajout seul, chaîné par hachage et signé avec Ed25519. La
**surveillance d'intégrité des fichiers hôtes (FIM)** ajoute un contrôle indépendant au
niveau du système d'exploitation : elle détecte toute altération non autorisée du binaire
Olivares AI, des unités systemd, des fichiers de configuration sous `/etc/olivares/`, des
modules de politique SELinux et des autorités de confiance du système, même si une
modification contourne le chemin d'exécution normal du moteur.

:::note[Frontière d'intégration honnête]
Olivares AI n'inclut **aucun** plugin natif, agent ou sous-commande CLI dédié à AIDE,
Tripwire Enterprise ou Samhain. La FIM hôte s'exécute au niveau du système d'exploitation
en complément de la [vérification des versions](/fr/how-to/verify-a-release/) et du
[durcissement d'un déploiement](/fr/how-to/security-hardening/).
:::

## 1. Définir ce qu'il faut surveiller et ce qu'il faut exclure

Une FIM efficace sur un hôte Olivares AI distingue clairement les artefacts immuables ou
soumis à gestion de changement des chemins d'exécution à forte écriture. Surveiller les
espaces de travail actifs ou les fichiers de base de données mutables provoque une fatigue
d'alertes et masque les altérations réelles.

| Chemin hôte | Politique FIM recommandée | Justification |
|---|---|---|
| `/usr/bin/olivares` ou `/usr/local/bin/olivares` | Hachage cryptographique strict (`SHA-256`/`SHA-512`), permissions, propriétaire, groupe, inode, contexte SELinux, xattrs | Détecte tout remplacement non autorisé du binaire entre deux mises à jour planifiées. |
| `/etc/systemd/system/olivares*.service`, `/usr/lib/systemd/system/olivares*.service` et répertoires drop-in | Hachage strict, permissions, propriétaire, contexte SELinux | Empêche toute modification silencieuse de `ExecStart`, des fichiers d'environnement ou du cloisonnement. |
| `/etc/olivares/` (y compris `/etc/olivares/olivares.env`) | Hachage strict, permissions (`0600`/`0640`), propriétaire, contexte SELinux | Protège les paramètres TLS, DSN de base de données, adresses d'écoute et réglages de gouvernance. |
| `/var/lib/selinux/targeted/active/modules/` et `/usr/share/selinux/packages/` | Hachage strict, permissions, propriétaire, contexte SELinux | Détecte tout affaiblissement non autorisé des politiques SELinux ou règles de transition non confinées. |
| `/etc/pki/ca-trust/source/anchors/`, `/usr/local/share/ca-certificates/` et `/etc/ssl/certs/` | Hachage strict, permissions, propriétaire | Détecte l'injection d'une autorité de certification non autorisée visant les API de modèles ou le mTLS des collecteurs. |
| `/var/lib/olivares/tls.crt` et fichiers statiques de CA collecteurs | Hachage strict, permissions, propriétaire (réinitialiser la référence lors des rotations planifiées) | Protège les certificats statiques sans surveiller l'état volatil de la base de données. |
| Espaces de travail actifs, fichiers mutables DB/WAL/SHM sous `/var/lib/olivares/`, `/var/lib/olivares/backups/`, `/var/log/olivares/` | **Exclure** de la FIM cryptographique | Les écritures légitimes fréquentes créent des tempêtes d'alertes ; protégez ces données via permissions OS, SELinux et [sauvegardes](/fr/how-to/backup-and-restore/). |

## 2. Option A : AIDE (Advanced Intrusion Detection Environment)

AIDE convient aux hôtes RHEL, Rocky Linux, Debian et Ubuntu exécutant Olivares AI lorsque
vous souhaitez une vérification cryptographique légère gérée par paquets, sans agent
commercial.

### Configurer des règles AIDE ciblées

Créez `/etc/aide/aide.conf.d/90-olivares-ai.conf` (ou incluez-le dans `/etc/aide.conf` sur
les systèmes RHEL) avec une règle stricte sans `MD5` obsolète et des exclusions explicites
pour les espaces de travail actifs et l'état mutable :

```text
# /etc/aide/aide.conf.d/90-olivares-ai.conf
# Règle stricte de cryptographie et métadonnées pour les artefacts hôtes Olivares AI
OLIVARES_STRICT = p+i+n+u+g+s+b+m+c+sha256+sha512+selinux+xattrs

# Binaires et unités systemd
/usr/bin/olivares$ OLIVARES_STRICT
/usr/local/bin/olivares$ OLIVARES_STRICT
/etc/systemd/system/olivares.* OLIVARES_STRICT
/usr/lib/systemd/system/olivares.* OLIVARES_STRICT

# Fichiers de configuration et d'environnement
/etc/olivares OLIVARES_STRICT

# Modules SELinux et magasins de confiance du système
/var/lib/selinux/targeted/active/modules OLIVARES_STRICT
/usr/share/selinux/packages OLIVARES_STRICT
/etc/pki/ca-trust/source/anchors OLIVARES_STRICT
/usr/local/share/ca-certificates OLIVARES_STRICT

# Certificats TLS statiques (mettre à jour la référence lors des rotations planifiées)
/var/lib/olivares/tls\.crt$ OLIVARES_STRICT

# Exclure l'état d'exécution mutable, sauvegardes, journaux et espaces de travail actifs
!/var/lib/olivares/backups
!/var/lib/olivares/.*\.(db|db-wal|db-shm|sqlite|sqlite-wal|sqlite-shm)$
!/var/log/olivares
!/srv/olivares-workspaces
```

### Initialiser, signer et archiver la référence hors hôte

Ne vous fiez jamais uniquement à une base AIDE non signée stockée sur l'hôte surveillé.
Signez la référence avec une clé GPG hors ligne ou adossée à un KMS, puis copiez la base
et sa signature détachée vers un stockage immuable hors hôte (par exemple un compartiment
S3 avec Object Lock ou un serveur de vérification en lecture seule) :

```bash
# 1. Construire la référence immédiatement après vérification de la version d'Olivares AI
sudo aide --config=/etc/aide/aide.conf --init
sudo mv /var/lib/aide/aide.db.new.gz /var/lib/aide/aide.db.gz
sudo chmod 0600 /var/lib/aide/aide.db.gz

# 2. Signer la référence hors hôte (poste de signature dédié ou pipeline HSM/KMS)
gpg --armor --detach-sign --output aide.db.gz.asc /var/lib/aide/aide.db.gz

# 3. Archiver aide.db.gz et aide.db.gz.asc dans un stockage immuable hors hôte
```

### Planifier les contrôles et transmettre les alertes au SIEM

Exécutez AIDE via un minuteur systemd (`olivares-aide-check.timer`) dont le service
vérifie d'abord la signature détachée avec votre clé publique épinglée avant de lancer
`aide --check`. Émettez un événement syslog structuré
(`logger -t olivares-fim -p authpriv.alert`) pour tout code de retour non nul (`1`-`7`
signalent ajouts, suppressions ou modifications) et transférez-le vers votre SIEM aux
côtés de l'export d'audit d'Olivares AI
(transférer l'audit vers Splunk (Olivares AI Business) ou
envoyer vers votre SIEM (Olivares AI Business)).

## 3. Option B : Tripwire Enterprise

Dans les environnements réglementés standardisés sur **Tripwire Enterprise**, la
centralisation des références sur la Tripwire Enterprise Console évite la gestion locale
de fichiers signés sur chaque hôte Olivares AI.

1. **Créer un groupe de règles Olivares AI.** Définissez des règles de système de fichiers
   pour `/usr/bin/olivares` (ou `/usr/local/bin/olivares`), `/etc/systemd/system/olivares*`,
   `/usr/lib/systemd/system/olivares*`, `/etc/olivares/`,
   `/var/lib/selinux/targeted/active/modules/` et les magasins CA avec hachage SHA-256,
   permissions, propriétaire et contexte SELinux.
2. **Appliquer des exclusions explicites.** Excluez les espaces de travail actifs,
   `/var/lib/olivares/backups/` et les fichiers SQLite/WAL afin d'éviter tout bruit.
3. **Maintenir des références faisant autorité hors hôte.** Les agents envoient les
   empreintes via TLS mutuel à la console centrale, hors d'atteinte d'un hôte compromis.
4. **Relier validations de changement et alertes SIEM.** Associez les tickets approuvés
   aux mises à jour planifiées d'Olivares AI et configurez l'envoi syslog/CEF vers votre
   SIEM pour toute dérive critique non approuvée.

## 4. Option C : Samhain (mode client-serveur)

**Samhain** fournit un démon FIM Linux léger doté d'une architecture client-serveur
(`yule`), de configurations signées et d'options de furtivité.

### Configurer `/etc/samhainrc`

```ini
# /etc/samhainrc (extrait pour un hôte Olivares AI)
[ReadOnly]
file = /usr/bin/olivares
file = /usr/local/bin/olivares
dir  = 2/etc/olivares
dir  = 2/etc/systemd/system
dir  = 2/usr/lib/systemd/system
dir  = 3/var/lib/selinux/targeted/active/modules
dir  = 2/etc/pki/ca-trust/source/anchors
dir  = 2/usr/local/share/ca-certificates

[IgnoreAll]
dir  = -1/var/lib/olivares/backups
dir  = -1/srv/olivares-workspaces
dir  = -1/var/log/olivares

[Misc]
Daemon = yes
SetCheckSum = SHA256
SetLoopTime = 3600

[Log]
SyslogSeverity = err
ExportSeverity = err
```

### Déployer avec le serveur central `yule` et des bases signées

En production, déployez Samhain en **mode client-serveur** afin que le serveur central
`yule` héberge la configuration et la base signées GPG et reçoive les rapports authentifiés.
Transférez les alertes `yule` via syslog ou CEF vers votre SIEM pour les corréler avec le
journal d'audit hors hôte d'Olivares AI.

## 5. Procédure de gestion de changement lors des mises à jour

Les mises à jour planifiées et rotations de certificats modifient légitimement les fichiers
surveillés. Suivez une séquence reproductible :

1. **Vérifier d'abord la version.** Contrôlez empreintes, signatures et provenance avant
   toute installation ([vérifier le téléchargement](/fr/how-to/verify-a-release/)).
2. **Appliquer la mise à jour dans une fenêtre suivie.** Suivez
   [mise à jour et retour arrière](/fr/how-to/upgrade-and-rollback/) ou
   [installation depuis les paquets](/fr/how-to/install-from-packages/).
3. **Examiner l'écart FIM.** Lancez un contrôle immédiat pour confirmer que seuls les
   binaires, unités ou modules attendus ont changé.
4. **Recréer et resigner la référence hors hôte.** Générez la nouvelle base FIM, signez-la
   hors hôte (ou approuvez-la dans Tripwire/Samhain `yule`) et conservez la référence
   antérieure dans le stockage immuable pour analyse forensique.

## 6. Liste de vérification

- [ ] Une modification contrôlée (par exemple un fichier de test dans `/etc/olivares/`) déclenche une alerte de dérive dans votre SIEM en un intervalle de contrôle.
- [ ] La création, modification et suppression de fichiers dans les espaces de travail actifs et `/var/lib/olivares/backups/` produisent **zéro** alerte FIM.
- [ ] Toute modification locale non signée de la base AIDE/Samhain fait échouer la vérification de signature avant l'analyse.
- [ ] Le stockage immuable hors hôte conserve la référence signée actuelle ainsi qu'au moins celle de la version précédente.
- [ ] L'administration de l'hôte pour mettre à jour les règles FIM s'effectue sans SSH public.

## 7. Dépannage

| Symptôme | Cause probable | Résolution |
|---|---|---|
| Centaines d'alertes par heure sous `/var/lib/olivares/` ou les espaces de travail | Fichiers SQLite/WAL mutables, sauvegardes ou espaces de travail inclus dans les règles récursives | Ajouter des exclusions explicites (`!` dans AIDE, `[IgnoreAll]` dans Samhain ou exclusions Tripwire) pour espaces de travail, sauvegardes et `*.db-wal`/`*.db-shm`. |
| Alertes inattendues juste après correctifs OS ou mise à jour d'Olivares AI | Référence FIM non renouvelée pendant la fenêtre de maintenance | Vérifier les fichiers modifiés via le gestionnaire de paquets (`rpm -V` / `debsums`) et les empreintes officielles, puis régénérer et resigner la référence. |
| AIDE signale des erreurs d'attributs `selinux` ou `xattrs` | Binaire AIDE compilé sans support SELinux/xattr ou système de fichiers sans xattrs | Vérifier `WITH_SELINUX` et `WITH_XATTR` via `aide --version` ; retirer les attributs non pris en charge uniquement sur distributions sans SELinux. |
| Échec de vérification de signature locale AIDE/Samhain avant l'analyse | Base locale corrompue, altérée ou mise à jour sans signature | Récupérer la dernière référence signée depuis le stockage immuable hors hôte, comparer les empreintes et enquêter sur une éventuelle compromission. |
| Dérive détectée localement mais aucune alerte reçue dans le SIEM | Facility syslog incorrecte, blocage SELinux ou perte UDP syslog | Envoyer les alertes FIM via syslog TLS ou suivi de fichier structuré et valider l'ingestion par un test canari. |

## Voir aussi

- [Durcir un déploiement](/fr/how-to/security-hardening/) : posture de sécurité de base pour Olivares AI.
- [Vérifier le téléchargement](/fr/how-to/verify-a-release/) : vérification cryptographique avant installation ou mise à jour.
- [Mise à jour et retour arrière](/fr/how-to/upgrade-and-rollback/) : procédure de maintenance avant renouvellement FIM.
- Transférer l'audit vers Splunk (Olivares AI Business) et envoyer vers votre SIEM (Olivares AI Business) : corréler l'audit applicatif et les alertes FIM.
- [Modèle de sécurité](/fr/explanation/security/security-model/) et [modèle de menaces](/fr/explanation/security/threat-model/) : frontières de confiance et hypothèses de compromission hôte.
