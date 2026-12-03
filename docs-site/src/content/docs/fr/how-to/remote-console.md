---
title: Accéder à la console hors de votre réseau local
description: Vérifier les informations d’exposition locale de la console et utiliser un tailnet privé ou un tunnel nommé pour l’accès à distance.
---

Ouvrez **Paramètres → Connexion et sécurité → Accès à la console** en tant qu’administrateur
système. La carte indique les listeners HTTP/HTTPS et gRPC, les adresses locales, le transport,
l’URL publique et la politique d’authentification renforcée administrative. `olivares doctor`
ajoute un contrôle `console-exposure` à partir de l’enregistrement de démarrage sauvegardé. Avec une
connexion CLI enregistrée pour ce moteur local, il lit aussi la politique en vigueur ; sinon, il
indique la politique comme `not read`. L’API authentifiée est `GET /v1/console/exposure`.

**L’accessibilité depuis l’extérieur n’est pas vérifiée.** Un listener ou une URL déclarée ne prouve
pas qu’un téléphone hors de votre réseau peut joindre le service. Comparez les adresses de listener
indiquées avec les sockets actuels de l’hôte :

```sh
ss -ltn
```

Avant d’enregistrer une URL publique gérée, activez un code
d’authentificateur ou une passkey sous **Authentification renforcée administrative**. Une politique
`none` est refusée. L’authentification renforcée ne peut pas être abaissée à `none` tant qu’une
exposition publique gérée reste enregistrée. Le démarrage initial et son parcours de configuration
protégé continuent de fonctionner.

Choisissez le nom d’hôte HTTPS définitif avant d’enregistrer des passkeys : les passkeys sont liées
au nom d’hôte de la partie de confiance (relying party) et peuvent cesser de fonctionner si ce nom
d’hôte change. Utilisez un code d’authentificateur pour l’authentification renforcée administrative
pendant que vous configurez une nouvelle adresse, puis enregistrez une passkey depuis l’adresse
définitive.

## Accès privé via un tailnet

1. Installez un client Tailscale sur le serveur et sur le téléphone et connectez-vous avec votre
   propre compte de tailnet.
2. Configurez [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve) pour
   relayer le listener local du moteur. Utilisez une origine HTTPS de confiance et validez son
   certificat ; le nom d’hôte HTTPS de Serve est l’adresse que le téléphone ouvre. Serve est privé
   pour votre tailnet ; Funnel rend un service public.
3. Vérifiez la route avec `tailscale serve status`. Enregistrez l’adresse HTTPS dans
   **Accès à la console → URL publique** si vous voulez qu’Olivares AI annonce cette adresse. Son
   enregistrement mémorise l’adresse ; redémarrez le moteur pour l’appliquer. L’enregistrer ne
   configure pas Tailscale. Un `--public-url` explicite ou `OLIVARES_PUBLIC_URL` l’emporte sur
   l’adresse enregistrée.
4. Sur le téléphone, désactivez le Wi-Fi, gardez Tailscale connecté et ouvrez cette adresse.
   Connectez-vous et démarrez une session pour vérifier que l’activité en direct continue d’arriver
   en flux.

Le navigateur doit faire confiance au certificat HTTPS. Sur un navigateur mobile pris en charge,
utilisez **Installer l’application** ou **Ajouter à l’écran d’accueil** pour installer la PWA de la
console.

## Accès public via un tunnel Cloudflare nommé

Créez dans votre compte Cloudflare un tunnel nommé géré à distance, avec un nom d’hôte HTTPS stable
acheminé vers le listener local réel du moteur. Configurez dans Cloudflare la confiance envers le
certificat d’origine pour ce listener. Utilisez un tunnel nommé : les
[Quick Tunnels de Cloudflare ne prennent pas en charge les Server-Sent Events](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/),
que la console utilise pour l’activité en direct.

Sur un Olivares AI Server, exécutez le connecteur avec Docker Compose. Les images du serveur
contiennent Docker et son plugin Compose ; Olivares AI n’installe, ne démarre ni ne surveille le
conteneur. Le fichier Compose ci-dessous est `docs/compose/cloudflared/compose.yaml` dans les sources
d’Olivares AI.

1. Dans une session d’hôte protégée, créez le répertoire `/var/lib/olivares-apps/cloudflared`,
   appartenant à root avec le mode `0700`, et enregistrez-y le fichier Compose ci-dessous sous le nom
   `compose.yaml`.
2. Provisionnez le jeton du tunnel via cette session ou un gestionnaire de secrets dans
   `/var/lib/olivares-apps/cloudflared/tunnel-token` : un fichier ordinaire, non vide, appartenant à
   root, avec le mode `0600`. Gardez le jeton hors des commandes, des variables d’environnement, des
   captures d’écran et des journaux.
3. Provisionnez `/var/lib/olivares-apps/cloudflared/origin-ca.pem` dans la même session d’hôte
   protégée. Utilisez le `tls.crt` public du moteur pour son certificat auto-signé par défaut, ou le
   lot de l’AC émettrice pour un certificat signé par une AC. Ce doit aussi être un fichier
   ordinaire, non vide, appartenant à root, avec le mode `0600`, et non un lien symbolique. Ne copiez
   ni n’exposez jamais `tls.key`.
   Le conteneur monte ce lot de confiance public en lecture seule dans
   `/run/certs/origin-ca.pem`. Dans **Additional application settings → TLS** de la route du tunnel,
   définissez **CA Pool** sur ce chemin monté et **Origin Server Name** sur un nom DNS ou une adresse
   IP du certificat du moteur. Laissez **Disable TLS certificate verification** désactivé
   (`noTLSVerify=false`). Voir les
   [paramètres TLS d’origine](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/)
   de Cloudflare.
4. Activez l’authentification renforcée administrative, puis démarrez le connecteur avec
   `cd /var/lib/olivares-apps/cloudflared && sudo docker compose up -d`. Le conteneur lit le jeton
   dans le fichier en lecture seule `/run/secrets/tunnel-token` ; le jeton n’est pas transmis dans
   les arguments.
5. Enregistrez le nom d’hôte HTTPS du tunnel dans **Accès à la console → URL publique**. Redémarrez le
   moteur lorsque la réponse d’enregistrement l’exige.
6. Ouvrez le nom d’hôte depuis le téléphone en données mobiles, connectez-vous et confirmez
   l’activité de session en direct avant d’installer la PWA.

```yaml
name: olivares-cloudflared
services:
  app:
    image: docker.io/cloudflare/cloudflared@sha256:404528c1cd63c3eb882c257ae524919e4376115e6fe57befca8d603656a91a4c
    container_name: olivares-cloudflared
    restart: unless-stopped
    user: "0:0"
    network_mode: host
    command: ["tunnel", "--no-autoupdate", "--metrics", "127.0.0.1:20241", "run", "--token-file", "/run/secrets/tunnel-token"]
    volumes:
      - type: bind
        source: ./tunnel-token
        target: /run/secrets/tunnel-token
        read_only: true
        bind:
          selinux: z
      - type: bind
        source: ./origin-ca.pem
        target: /run/certs/origin-ca.pem
        read_only: true
        bind:
          selinux: z
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

Cloudflare Tunnel [établit des connexions sortantes](https://developers.cloudflare.com/tunnel/concepts/).
Le connecteur utilise le réseau de l’hôte et ne publie aucun port. firewalld est le pare-feu de
l’hôte ; vérifiez ses zones avant et après le démarrage :

```sh
sudo firewall-cmd --list-all
```

Aucune règle d’entrée n’est nécessaire pour le tunnel. `sudo docker compose down` arrête et supprime
le conteneur et conserve le jeton et le lot de confiance public ; supprimez-les vous-même lorsque vous
retirez le tunnel. Ni l’état du conteneur ni une URL enregistrée ne prouvent que la route externe
fonctionne.

Pour supprimer l’URL publique gérée, videz son champ, enregistrez et redémarrez. Une URL publique
explicite au démarrage reste en vigueur jusqu’à ce que vous changiez cette option de démarrage.
Supprimer l’adresse enregistrée n’arrête pas un tailnet, un tunnel ou un proxy inverse configuré
indépendamment ; désactivez aussi cette route par son propre cycle de vie.

Une fois qu’une URL publique a été enregistrée, l’authentification renforcée administrative reste
exigée, même après que l’adresse a été vidée ou remplacée. Les nœuds en cours d’exécution peuvent
encore utiliser l’adresse précédente jusqu’au redémarrage, et vider un champ n’atteste pas qu’une
route externe s’est arrêtée.
