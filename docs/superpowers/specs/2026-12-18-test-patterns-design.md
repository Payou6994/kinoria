# Mires de test dans les réglages (#288)

Date : 18/12/2026 · Version 1.7.0 « Films et séries » · Branche `feat/test-patterns`

## Intention

Kinoria vise la haute fidélité de l'image et du son. Quand un film ne s'affiche pas en HDR ou que l'ampli ne passe pas en Dolby, on ne sait pas qui est en cause : le fichier, le lecteur, la TV ou l'ampli. Des mires fournies avec Kinoria permettent de vérifier toute la chaîne (lecteur → TV → ampli) avec un contenu connu, sans flux du fournisseur.

## Objectifs

- Une section « Tester mon installation » dans la page « Mon compte » (`/compte`), sur le web, la TV et l'iPhone (qui affichent l'accueil web).
- Des mires lues comme une lecture normale : lecteur natif sur TV et iPhone (fichier d'origine), lecteur web sur navigateur (avec la conversion habituelle).
- Mires :
  1. **Son 5.1** : une voix annonce chaque canal tour à tour (avant gauche, centre, avant droit, arrière droit, arrière gauche, caisson de basses) pendant que l'écran montre le haut-parleur actif. Trois versions : **E-AC3** (Dolby Digital Plus), **AC3** (Dolby Digital), **TrueHD** (sans perte).
  2. **HDR10** : 4K HEVC 10 bits PQ, métadonnées HDR10 (mastering 1000 nits), dégradé de luminance jusqu'à 1000 nits avec repères gradués ; texte qui dit quoi observer (si la TV n'est pas en HDR, le haut du dégradé est écrasé).
  3. **Dolby Vision** : profil 8.1 (base HDR10, donc lisible partout) ; une TV compatible affiche son indicateur DV.
  4. **Fréquence d'image** : quatre clips, **23,976 / 25 / 50 / 60 i/s**, une barre qui défile à vitesse constante et la fréquence écrite à l'écran ; une saccade régulière dit que la TV n'a pas changé de fréquence.
- Chaque mire dure 10 à 30 s.

## Non-objectifs

- Atmos (non encodable) et DTS (encodeur expérimental).
- Mesure automatique (Kinoria ne voit pas ce que la TV affiche) : l'utilisateur observe, la page dit quoi regarder.
- Calibration de l'image (mires de calibration fines).

## Anti-objectifs

- Utiliser la connexion du fournisseur : les mires ne passent jamais par lui et ne prennent aucun bail de connexion ; elles peuvent donc tourner pendant que quelqu'un d'autre regarde.
- Alourdir sensiblement Kinoria : l'ensemble des mires reste sous **15 Mo** (images fixes ou à faible mouvement, qui se compressent très bien).
- Contenu sous droits : tout est fabriqué par Kinoria (images de synthèse, voix de synthèse ou enregistrée par nous).

## Contraintes

- Les mires sont des fichiers préparés une fois, versionnés dans le dépôt, intégrés au binaire (`go:embed`), avec le **script qui les refabrique** (ffmpeg, et pour le Dolby Vision l'outillage nécessaire pour produire le RPU du profil 8.1).
- La maquette « Avant-première » reçoit d'abord la section (artifact + `docs/maquette-avant-premiere.html`).
- Textes d'interface en français dans le code, anglais dans `web/src/i18n/en/`.
- Validation locale, pas de déploiement NAS avant la fin de la 1.7.0.

## Approches envisagées

| | Origine des mires | Pour | Contre |
|---|---|---|---|
| **A** | **Fichiers préparés et fournis avec Kinoria** | Seule façon d'avoir un vrai Dolby Vision ; mires identiques partout | Quelques Mo de plus dans le binaire |
| B | Fabriquées par le serveur avec ffmpeg à la demande | Pas de poids ajouté | Pas de Dolby Vision ; dépend de l'ffmpeg du serveur |
| C | Téléchargées à la demande | Binaire léger | Demande Internet ; un fichier de plus à héberger |

**Choisie : A** (décision de l'utilisateur, sur recommandation).

## Conception

### 1. Les mires côté serveur

- Dossier `internal/patterns/` : les fichiers (MKV ou MP4 selon le contenu, conteneur choisi pour que les lecteurs natifs les lisent en direct), un `catalog` qui les décrit (identifiant, titre, catégorie, ce qu'il faut observer, caractéristiques techniques) et le script de fabrication.
- Une **source** dédiée (implémentant `source.Stream` : `Open(ctx, rangeHeader)` sur le fichier intégré, avec prise en charge des plages) pour que les chemins de lecture existants (direct, remux, conversion) s'appliquent tels quels, sans cas particulier dans les lecteurs.
- Routes :
  - `GET /api/patterns` : la liste (catalogue) ;
  - lecture : mêmes formes que pour un film (`…/play`, `…/stream`, `direct=1` pour les natifs), sans bail fournisseur, sans progression enregistrée, sans « Reprendre », sans statistiques d'activité de visionnage.
- Accès : tout utilisateur connecté.

### 2. La page

- Section « Tester mon installation » dans « Mon compte », trois groupes : **Son**, **Image**, **Fluidité**. Chaque mire : un bouton (focusable, `data-nav-item` pour la télécommande) avec son titre, une ligne technique (« E-AC3 5.1 · 640 kb/s ») et une phrase « Ce que vous devez voir/entendre ».
- Lancement : sur TV et iPhone, par le pont natif existant (`nativePlayer()`), comme un film ; sur le web, le lecteur web.
- Section ajoutée à la maquette avant d'être codée.

### 3. Fabrication

- Script versionné (`internal/patterns/make.*`) qui reproduit chaque fichier à partir de rien : images de synthèse ffmpeg (dégradés, mires, texte), voix des canaux, encodages (x265 10 bits PQ + métadonnées HDR10 ; RPU Dolby Vision 8.1 ; AC3 / E-AC3 / TrueHD 5.1).
- Le script vérifie chaque sortie avec ffprobe (codec, HDR, profil DV, disposition des canaux, fréquence d'image).

## Choix de conception (après relecture)

- **Lecture côté serveur** : les mires ont leurs propres gestionnaires, qui rendent la même forme de réponse que pour un film (`mode`, pistes, HDR, fréquence…) et réutilisent seulement les briques de bas niveau de `play` (direct, remux, conversion). Pas de faux titre ni de faux fournisseur injectés dans `plan()`. Les caractéristiques viennent du catalogue des mires, pas d'un sondage.
- **Pont natif** : l'appel reste `{url, title, subtitle, quality, durationMs}` avec `direct=1`, sans `progressUrl` ni `eventsUrl`, donc sans « Reprendre » ni progression. Le serveur refuse aussi progression et événements pour une mire.
- **Fréquence d'image sur iPhone** : un écran d'iPhone ne change pas de fréquence. Les quatre mires de fluidité ne sont proposées que sur la TV et le web.
- **Conteneurs** : MKV pour les mires TrueHD, AC3 et E-AC3 ; MP4 pour la mire Dolby Vision 8.1 ; MP4 ou MKV pour le reste.
- **Poids** : 15 Mo est une cible, pas une limite stricte. Mires d'image de 10 s, mires de son de 20 s au plus (6 canaux × environ 3 s).
- **Fabrication** : les fichiers versionnés font foi. Le script (`make.ps1`, sur le PC de développement) n'est nécessaire que pour les refaire. Il demande ffmpeg avec x265 10 bits, l'encodeur TrueHD expérimental et l'outillage RPU Dolby Vision.
- **Recette** : le script contrôle chaque fichier avec ffprobe. Puis essai réel sur la TV Fire OS (par adb) et sur l'iPhone (serveur d'essai du PC).
- **Navigateur** (décision de l'utilisateur) : toutes les mires restent proposées, avec un avertissement en tête de section : « Sur navigateur, l'image et le son peuvent être convertis : ce test est fiable sur la TV et l'iPhone. » Si la conversion est impossible (pas de matériel pour le HEVC), le message d'erreur habituel s'affiche.
- **Voix des canaux** (choix de conception, à confirmer) : voix en français seulement ; nom du canal écrit à l'écran en français et en anglais.
- **Accès** : tout profil, y compris les profils enfants. Aucun réglage d'administration.

## Laissé au constructeur

- Conteneur exact par mire et débits.
- Voix des canaux : synthèse locale ou enregistrement maison (pas de contenu tiers sous droits).
- Mise en page fine de la section (conforme à la maquette).
- Nom exact des routes (cohérent avec l'OpenAPI existante).
