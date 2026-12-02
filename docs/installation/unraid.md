# Installer Kinoria sur Unraid

Depuis l'onglet **Docker** d'Unraid (6.12 ou plus récent), avec le modèle fourni ou à la main.

## 1. Avec le modèle Kinoria

En terminal Unraid (icône `>_` en haut à droite) :

```sh
mkdir -p /boot/config/plugins/dockerMan/templates-user
curl -fsSL https://raw.githubusercontent.com/Payou6994/kinoria/main/docs/installation/unraid-kinoria.xml \
  -o /boot/config/plugins/dockerMan/templates-user/my-kinoria.xml
```

Puis Docker › **Add Container** › Template : `kinoria`. Les champs sont remplis ; vérifiez le dossier des données
(`/mnt/user/appdata/kinoria` par défaut) et le port (8085), puis **Apply**.

## 2. À la main

Docker › **Add Container** :

| Champ                     | Valeur                                                |
|---------------------------|-------------------------------------------------------|
| Name                      | `kinoria`                                             |
| Repository                | `ghcr.io/payou6994/kinoria:latest`                    |
| Network Type              | `bridge`                                              |
| Extra Parameters          | `--user 99:100`                                       |
| Port (Add… › Port)        | conteneur `8080`, hôte `8085`                         |
| Path (Add… › Path)        | conteneur `/data`, hôte `/mnt/user/appdata/kinoria`   |
| Variable (Add… › Variable)| `TZ` = `Europe/Paris`                                 |

`99:100` est l'utilisateur `nobody` et le groupe `users` d'Unraid, propriétaires habituels de `appdata`. Avant le
premier démarrage, donnez-leur le dossier : `mkdir -p /mnt/user/appdata/kinoria && chown 99:100 /mnt/user/appdata/kinoria`.

## 3. Premier démarrage

Docker › kinoria › **WebUI** (ou `http://<adresse-du-serveur>:8085`) et suivez l'assistant : administrateur,
fournisseur Xtream, clé TMDb (facultative), catégories. Faites-le aussitôt : tant qu'aucun administrateur n'existe, le
premier venu le crée.

## 4. Transcodage matériel (Intel, facultatif)

Sur un processeur Intel avec GPU intégré (Quick Sync), Kinoria convertit le HEVC en H.264 pour les navigateurs qui ne
le lisent pas. Dans le conteneur (Edit) :

- Add another Path, Port, Variable, Label or Device › **Device** : `/dev/dri`
- Extra Parameters : `--user 99:100 --group-add <GID>`, où `<GID>` est le groupe propriétaire du GPU : en terminal,
  `ls -ln /dev/dri`, 4e colonne de la ligne `renderD128`.

Le plugin **Intel GPU TOP** n'est pas nécessaire, mais le pilote i915 doit être chargé (`ls /dev/dri` affiche
`renderD128`). Administration › Tableau de bord indique ensuite « Transcodage matériel : disponible ».

## 5. Mise à jour

Docker › **Check for Updates**, puis **apply update** sur kinoria. La base est migrée automatiquement.

## 6. Accès depuis l'extérieur

Avec votre proxy inverse habituel (Nginx Proxy Manager, SWAG, Traefik…) en HTTPS vers `<serveur>:8085`. Pas de
WebSocket ; prévoyez des délais de lecture longs.

## Sauvegarde

Administration › Serveur › « Sauvegarde » dans Kinoria, ou le plugin Appdata Backup sur `appdata/kinoria`.
