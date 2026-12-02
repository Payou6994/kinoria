# Installer Kinoria sur un NAS Synology

Avec **Container Manager** (DSM 7.2 ou plus récent), sans ligne de commande. Kinoria tourne sur les modèles
**Intel ou AMD** (amd64 : DS918+, DS920+, DS923+, DS1621+…) et **ARM 64 bits** (arm64 : DS223, DS124, DS423…).
Les modèles à processeur Intel Celeron (J4125, J4025, N5105…) transcodent en plus avec leur GPU.

## 1. Installer Container Manager

Centre de paquets › **Container Manager** › Installer. Il crée le dossier partagé `docker`.

## 2. Créer le dossier de Kinoria

File Station › `docker` › Créer un dossier **kinoria**, puis dedans un dossier **data** (la base de Kinoria, le seul
dossier à sauvegarder). Créez-le avec l'utilisateur DSM dont Kinoria prendra l'identité (étape 3) : il en sera
propriétaire, Kinoria pourra y écrire.

## 3. Trouver votre identifiant d'utilisateur

Kinoria ne tourne pas en administrateur : il lui faut l'UID et le GID d'un utilisateur du NAS. Sur la plupart des NAS,
le premier utilisateur créé a l'UID **1026** et le groupe `users` le GID **100**. Pour vérifier (SSH activé dans
Panneau de configuration › Terminal et SNMP) : `id` dans une session SSH.

## 4. Créer le projet

Container Manager › **Projet** › Créer :

- Nom du projet : `kinoria`
- Chemin : `/docker/kinoria`
- Source : « Créer un fichier docker-compose.yml », puis collez (remplacez `1026:100` si votre `id` diffère) :

```yaml
services:
  kinoria:
    image: ghcr.io/payou6994/kinoria:latest
    container_name: kinoria
    restart: unless-stopped
    user: "1026:100"
    ports:
      - "8085:8080"
    volumes:
      - /volume1/docker/kinoria/data:/data
    environment:
      TZ: Europe/Paris
```

Suivant, puis Terminé : Container Manager télécharge l'image et démarre le projet. Si le journal du conteneur
indique que la base ne peut pas être créée (« permission denied »), le dossier `data` n'appartient pas à l'utilisateur
`1026:100` : File Station › clic droit sur `data` › Propriétés › Permission, donnez-lui Lecture/Écriture.

> Si votre volume n'est pas `volume1`, adaptez les chemins (File Station › clic droit sur `docker` › Propriétés).

## 5. Premier démarrage

Ouvrez `http://<adresse-du-NAS>:8085` et suivez l'assistant : administrateur, fournisseur Xtream, clé TMDb
(facultative), catégories. Faites-le aussitôt : tant qu'aucun administrateur n'existe, le premier venu le crée.

## 6. Transcodage matériel (NAS Intel, facultatif)

Les navigateurs qui ne lisent pas le HEVC reçoivent du H.264 converti par le GPU du NAS. Il faut le GID du
périphérique GPU : en SSH, `ls -ln /dev/dri` ; le nombre de la 4e colonne sur la ligne `renderD128` (par exemple
`937`). Ajoutez au service `kinoria` du projet (Container Manager › Projet › kinoria › Modifier) :

```yaml
    devices:
      - /dev/dri:/dev/dri
    group_add:
      - "937"   # votre GID de renderD128
```

Puis Arrêter et Construire le projet. Administration › Tableau de bord indique « Transcodage matériel : disponible »,
ou la raison d'un échec. Les applications Kinoria (TV, Android, iPhone) n'en ont pas besoin : elles lisent le fichier
d'origine.

## 7. Mise à jour

Container Manager › Projet › kinoria › Action › **Construire** (ou Image › `ghcr.io/payou6994/kinoria` › Mettre à
jour, puis redémarrer le projet). La base est migrée automatiquement.

## 8. Accès depuis l'extérieur (facultatif)

Panneau de configuration › Portail de connexion › Avancé › **Proxy inversé** › Créer :

- Source : HTTPS, `kinoria.votre-domaine.fr`, port 443
- Destination : HTTP, `localhost`, port 8085

Ajoutez un certificat (Sécurité › Certificat, Let's Encrypt) pour ce nom. Pas de WebSocket nécessaire. Dans
l'onglet « En-tête personnalisé » de la règle, ajoutez `X-Forwarded-Proto` = `https` (cookie de session marqué
« Secure ») ; cochez HSTS dans Sécurité › Avancé si tout votre NAS passe en HTTPS.

## Sauvegarde

Administration › Serveur › « Sauvegarde » dans Kinoria, ou Hyper Backup sur le dossier `docker/kinoria/data`
(projet arrêté pour une copie de fichiers cohérente).
