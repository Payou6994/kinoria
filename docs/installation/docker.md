# Installer Kinoria avec Docker

Pour toute machine Linux qui fait tourner Docker : serveur, PC, mini-serveur, Raspberry Pi 4 ou 5 (64 bits).
L'image `ghcr.io/payou6994/kinoria` existe en **amd64** (Intel, AMD) et **arm64** (ARM 64 bits) : Docker prend
d'office celle de la machine.

## Ce qu'il faut

- Docker avec le module Compose (`docker compose version`).
- Un compte Xtream Codes (adresse, utilisateur, mot de passe).
- Facultatif : une clé TMDb gratuite ([themoviedb.org](https://www.themoviedb.org/settings/api)) pour les résumés,
  affiches, logos et bandes-annonces.

## 1. Préparer le dossier

```sh
mkdir -p ~/kinoria && cd ~/kinoria
curl -fsSLO https://raw.githubusercontent.com/Payou6994/kinoria/main/compose.example.yaml
curl -fsSL https://raw.githubusercontent.com/Payou6994/kinoria/main/.env.example -o .env
mkdir -p data  # dossier de la base, créé par vous : il vous appartient
id -u; id -g   # à reporter dans .env (PUID, PGID)
```

Dans `.env` :

| Variable       | Rôle                                                                  | Exemple  |
|----------------|-----------------------------------------------------------------------|----------|
| `PUID`, `PGID` | propriétaire des fichiers de données sur l'hôte                       | `1000`   |
| `KINORIA_DATA` | dossier de la base (`kinoria.db`), le seul à sauvegarder              | `./data` |

Rien d'autre : le compte Xtream, TMDb et les catégories se règlent dans l'interface.

## 2. Lancer

```sh
docker compose -f compose.example.yaml up -d
docker compose -f compose.example.yaml logs -f kinoria   # Ctrl+C pour quitter
```

Kinoria tourne avec votre utilisateur (`PUID:PGID`) : le dossier `data` doit lui appartenir (créé à l'étape 1, ou
`sudo chown 1000:1000 data`). Kinoria répond sur le port **8085** : ouvrez `http://<adresse-de-la-machine>:8085` et suivez l'assistant
(administrateur, fournisseur, TMDb, catégories). Faites-le aussitôt, avant d'exposer Kinoria à l'extérieur : tant
qu'aucun administrateur n'existe, le premier venu le crée.

Sans Compose, l'équivalent en une commande (dossier `./data` à créer avant, appartenant à `PUID:PGID`) :

```sh
docker run -d --name kinoria --restart unless-stopped --user 1000:1000 \
  -p 8085:8080 -v "$PWD/data:/data" -e TZ=Europe/Paris ghcr.io/payou6994/kinoria:latest
```

## 3. Transcodage matériel (Intel, facultatif)

Sur une machine **amd64 avec un processeur Intel** (Quick Sync), Kinoria convertit le HEVC en H.264 avec le GPU pour
les navigateurs qui ne lisent pas le HEVC. Ajoutez au service `kinoria` :

```yaml
    devices:
      - /dev/dri:/dev/dri
    group_add:
      - "105"   # GID de /dev/dri/renderD128 : ls -ln /dev/dri
```

`ls -ln /dev/dri` affiche le GID (4e colonne) de `renderD128`. Administration › Tableau de bord indique ensuite
« Transcodage matériel : disponible », ou la raison d'un échec.

Sans GPU Intel (AMD, ARM, Raspberry Pi), les conversions restent logicielles : elles marchent, mais un film 4K peut
dépasser ce que le processeur convertit en temps réel. Les applications Kinoria (TV, Android, iPhone) ne sont pas
concernées : elles lisent le fichier d'origine, sans conversion.

## 4. Mise à jour

```sh
docker compose -f compose.example.yaml pull kinoria
docker compose -f compose.example.yaml up -d kinoria
```

La base est migrée automatiquement au démarrage.

## 5. Accès depuis l'extérieur

Derrière un proxy inverse avec HTTPS (Caddy, Traefik, Nginx Proxy Manager…), vers le port 8085. Pas de WebSocket ;
prévoyez des délais de lecture longs (un film dure plusieurs heures). Le proxy doit transmettre
`X-Forwarded-Proto: https` (cookie de session marqué « Secure ») et `X-Forwarded-For` (limite des essais de connexion
par appareil) ; l'en-tête HSTS se règle sur le proxy. Caddy et Traefik le font d'office. Exemple Caddy :

```
kinoria.exemple.fr {
	reverse_proxy 127.0.0.1:8085
}
```

## Sauvegarde

Administration › Serveur › « Sauvegarde », ou conteneur arrêté, une copie du dossier `KINORIA_DATA`.
