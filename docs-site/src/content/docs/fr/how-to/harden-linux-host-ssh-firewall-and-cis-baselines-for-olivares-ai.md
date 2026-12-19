---
title: "Durcir un hôte Linux avec SSH, pare-feu et bases CIS"
description: >-
  Checklist de durcissement Linux pour serveurs Olivares AI : accès SSH
  par bastion, pare-feu default-deny nftables/ufw/firewalld, sysctl sûr et
  préparation aux référentiels CIS/DISA STIG (sans revendication de conformité formelle).
---

Olivares AI est livré avec une unité systemd durcie, TLS activé par défaut et le
confinement système pour chaque session. Ces protections applicatives reposent
toutefois sur un hôte Linux correctement durci. Ce guide détaille les contrôles
au niveau de l'hôte à appliquer sur les serveurs de production Ubuntu, Debian,
Rocky Linux, AlmaLinux ou RHEL exécutant Olivares AI sans casser le
confinement des sessions.

:::note[Portée par édition]
Le durcissement de l'hôte, le confinement des sessions par l'OS, les profils
AppArmor, `olivares doctor` et l'unité systemd durcie s'appliquent à **toutes
les éditions** (Community, Engineer et Business). Les **images de conteneur FIPS
et DISA STIG**, le collecteur périphérique en mTLS sur le port `8444` et les
listes d'autorisation réseau sont des fonctionnalités **Olivares AI Business**.
L'installation isolée (air-gap) et les paquets de mise à jour hors ligne
requièrent un contrat **Olivares AI Enterprise**. Voir
[open core et licences](/fr/explanation/open-core-and-licensing/).
:::

## 1. Verrouiller SSH derrière un bastion avec certificats ou clés

N'exposez jamais le port `22/tcp` sur Internet public et n'autorisez pas
l'authentification par mot de passe sur un hôte qui héberge `/var/lib/olivares`
(clé de signature d'audit, coffre scellé de secrets et matériel TLS).

Créez un fichier drop-in dans `/etc/ssh/sshd_config.d/90-olivares-hardening.conf` :

```text
# Exiger uniquement l'authentification par clé ou certificat SSH
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# Restreindre les transferts et les sessions inactives
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# Autoriser uniquement le groupe d'exploitation dédié
AllowGroups ops-admins
```

Si votre organisation exploite une autorité de certification (CA) SSH interne,
ajoutez `TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub` afin que les opérateurs
s'authentifient avec des certificats SSH signés à courte durée de vie émis via
un bastion plutôt qu'avec des clés statiques.

Validez la configuration avant de recharger le service :

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. Configurer un pare-feu hôte en refus par défaut

Les installations par paquets `.deb` et `.rpm` n'ouvrent **aucun** port dans le
pare-feu automatiquement. Par défaut, Olivares AI écoute sur `8443/tcp` (console
et API HTTP) et `8444/tcp` (écouteur gRPC pour les collecteurs Business). Les
navigateurs n'ont besoin que du port `8443/tcp`. Si vous utilisez un proxy
inverse sur le même hôte, liez Olivares AI sur loopback
(`--listen 127.0.0.1:8443`) et n'ouvrez que `443/tcp` à l'extérieur.

| Port | Protocole | Usage | Périmètre source recommandé |
|---|---|---|---|
| `22` | TCP | Administration SSH | Sous-réseau bastion ou administration uniquement |
| `8443` | TCP | Console et API HTTP (TLS) | Proxy inverse, VPN ou LAN d'entreprise |
| `8444` | TCP | Collecteur gRPC (mTLS, Business) | Sous-réseaux de collecteurs uniquement (fermé si inutilisé) |

### Option A : `nftables` (refus par défaut en entrée)

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # SSH uniquement depuis le sous-réseau bastion
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # Console/API Olivares AI depuis le LAN ou le VPN
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # Optionnel : collecteurs Business en mTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    icmp type { echo-request, destination-unreachable, time-exceeded } limit rate 10/second accept
    icmpv6 type { echo-request, nd-neighbor-solicit, nd-neighbor-advert, nd-router-advert } limit rate 10/second accept
  }

  chain forward {
    type filter hook forward priority 0; policy drop;
  }

  chain output {
    type filter hook output priority 0; policy accept;
  }
}
```

### Option B : `firewalld` (RHEL, AlmaLinux, Rocky Linux)

Les paquets `.deb` et `.rpm` fournissent `/usr/lib/firewalld/services/olivares.xml`
(`8443/tcp` et `8444/tcp`). Pour un refus par défaut avec filtrage par source,
utilisez des règles enrichies (rich rules) plutôt qu'une ouverture globale :

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### Option C : `ufw` (Ubuntu et Debian)

Le paquet `.deb` fournit le profil `/etc/ufw/applications.d/olivares`
(`Olivares AI`). Activez le refus par défaut en entrée et restreignez l'accès
par sous-réseau :

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

Vérifiez ensuite les règles avec `sudo olivares doctor`. Le contrôle
`host-firewall` indique si le pare-feu laisse passer les ports configurés sans
exposer de secrets.

## 3. Appliquer un durcissement noyau `sysctl` de base

De nombreux profils CIS Linux Benchmark et DISA STIG incluent des règles
`sysctl`. Créez `/etc/sysctl.d/90-olivares-hardening.conf` :

```ini
# Durcissement de la pile réseau
net.ipv4.conf.all.rp_filter = 1
net.ipv4.conf.default.rp_filter = 1
net.ipv4.tcp_syncookies = 1
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.default.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
net.ipv4.conf.default.send_redirects = 0
net.ipv4.conf.all.accept_source_route = 0
net.ipv4.conf.default.accept_source_route = 0
net.ipv6.conf.all.accept_redirects = 0
net.ipv6.conf.default.accept_redirects = 0

# Durcissement des pointeurs noyau, dmesg, ptrace et liens système
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

Rechargez les paramètres :

```bash
sudo sysctl --system
```

:::caution[Préservez le confinement par espaces de noms Linux]
Olivares AI confine chaque session via les namespaces Linux `user`, `net` et
`mnt` (ainsi que `pid`, `ipc` et `uts` sur les hôtes multi-utilisateurs et
`/dev/net/tun` pour le routage). Ne définissez **pas**
`kernel.unprivileged_userns_clone=0` ni `user.max_user_namespaces=0`, et
n'ajoutez **pas** `ProtectKernelTunables=true` ni `ProtectKernelLogs=true` à un
override de l'unité systemd `olivares`. Masquer des entrées `/proc` empêche les
sessions de monter un `/proc` privé sur les serveurs multi-utilisateurs. Voir
[installer depuis les paquets](/fr/how-to/install-from-packages/).
:::

## 4. Activer les mises à jour de sécurité automatiques et protéger le répertoire de données

Maintenez le système d'exploitation à jour sans saut de version majeure non
planifié :

- **Debian / Ubuntu** : Installez `unattended-upgrades`, activez uniquement les
  sources de sécurité dans `/etc/apt/apt.conf.d/50unattended-upgrades` et
  planifiez des redémarrages maîtrisés.
- **RHEL / AlmaLinux / Rocky Linux** : Installez `dnf-automatic`, configurez
  `upgrade_type = security` et `apply_updates = yes` dans
  `/etc/dnf/automatic.conf` puis activez `dnf-automatic.timer`.

Vérifiez le propriétaire et les permissions de `/var/lib/olivares` afin que seul
l'utilisateur de service `olivares` puisse lire les clés et les secrets scellés :

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

Le répertoire doit appartenir à `olivares:olivares` en mode `0700` ou `0750`, et
les clés privées (`audit-signing.key`, `secret-store.key`, `tls.key`) doivent
rester en `0600`.

## 5. Responsabilités pour les référentiels CIS/DISA STIG

| Domaine de contrôle | Responsabilité de l'hôte (toutes éditions) | Couche Olivares AI |
|---|---|---|
| Contrôle d'accès et MFA | SSH par clé/certificat via bastion, `AllowGroups` | Passkeys, TOTP, politique step-up (toutes éditions) ; SSO, cartes PIV/CAC, listes d'autorisation réseau (Business) |
| Pare-feu hôte et TLS | Refus par défaut `nftables`/`firewalld`/`ufw`, terminaison TLS | TLS activé par défaut, option loopback, mTLS sur port `8444` (Business) |
| Contrôle d'accès obligatoire | SELinux en mode enforcing ou profils AppArmor chargés | Profils AppArmor de session fournis (toutes éditions) ; unité systemd durcie |
| Référentiels cryptographiques et STIG | Politiques FIPS de l'OS et `sysctl` CIS Niveau 1/2 | Images conteneur FIPS et DISA STIG (Business) ; journal d'audit signé Ed25519 (toutes éditions) |
| Intégrité et preuves d'audit | Transfert syslog/journal hors machine, règles `auditd` | `olivares audit verify` (toutes éditions) ; export SIEM et archive WORM (Business) |

Pour les environnements réglementés sur Kubernetes ou conteneurs, déployez les
images conteneur FIPS/STIG **Olivares AI Business** par digest et vérifiez les
signatures de version avant le déploiement. Voir
[vérifier une version](/fr/how-to/verify-a-release/) et
[installation air-gap](/fr/how-to/air-gap-install/) (Olivares AI Enterprise).

## 6. Vérification après durcissement

Exécutez ces commandes après avoir appliqué les réglages sur l'hôte :

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

Confirmez que `olivares doctor` retourne `pass` pour les vérifications requises,
que `olivares audit verify` valide le journal signé et que `/readyz` répond HTTP
`200` avec `"status":"ok"`.

## Voir aussi

- [Durcir un déploiement](/fr/how-to/security-hardening/) : réglages applicatifs par défaut, approbations et mTLS.
- [Installer depuis les paquets](/fr/how-to/install-from-packages/) : profils pare-feu empaquetés et unité systemd durcie.
- [Modèle de sécurité](/fr/explanation/security/security-model/) : frontières de confiance et garanties d'audit.
- [Auto-hébergement](/fr/how-to/self-hosting/) : topologies reverse proxy et TLS.
