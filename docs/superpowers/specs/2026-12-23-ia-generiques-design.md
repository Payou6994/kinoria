# IA des génériques de séries

Date : 23/12/2026 · Version : aucune pour l'instant, choisie une fois le travail fini (décision de l'utilisateur) · Ticket #297 (étape 1)

## Intention

Kinoria propose de passer le générique de début et affiche la carte « épisode suivant » au générique de fin. Les repères viennent aujourd'hui de cinq méthodes empilées, réglées à la main au fil des ratés. L'utilisateur veut une règle simple :

1. le fichier a des **chapitres nommés** (intro, générique…) : on les utilise, comme aujourd'hui ;
2. sinon, une **IA** trouve les génériques de début et de fin.

L'objectif à terme est « le modèle d'IA le plus complet » : son, puis image, puis apprentissage par toutes les instances.

## Ce qui a déjà été tenté

- **11/12/2026, #274** (branche `credits-bench-274`) : une régression logistique sur 7 mesures d'une image isolée (`signalstats`). Elle ne battait pas les seuils réglés à la main (28 à 30 épisodes justes sur 48, contre 32). Défauts : pas de son, aucune notion de temps (une scène de nuit ressemble à une page de crédits).
- **18/12/2026**, plan « IA collaborative » : arrêté, jugé pas assez mûr. Trois points étaient sans réponse : lieu d'entraînement, origine des exemples étiquetés, données du premier modèle. Ce document y répond.

## Objectifs

- Garder les chapitres nommés comme première source (`chapterMarkers`, `internal/api/intro.go`), sans changement.
- Pour un épisode sans chapitres nommés, trouver les génériques **pendant la lecture**, sur les octets que Kinoria relaie déjà au lecteur.
- Une première IA fondée sur le **son**, jugé sur une fenêtre de temps et non seconde par seconde.
- Ajouter ensuite l'**image** au même modèle.
- Apprendre à partir des épisodes du catalogue de l'utilisateur qui ont des chapitres nommés.
- Prouver sur un jeu de contrôle fixe que l'IA fait mieux que les méthodes actuelles avant de les retirer.

## Non-objectifs (pour cette première étape)

- L'apprentissage collaboratif entre instances (collecteur, envoi d'exemples, modèle signé reçu hors version) : **étape suivante**, décidée par l'utilisateur, une fois l'IA concluante chez lui.
- L'analyse à l'avance en tâche de fond par l'IA : seulement si la détection pendant la lecture n'est pas concluante.
- Les films (pas de générique de début à passer, pas d'épisode suivant).
- Un grand modèle de vision ou un service extérieur.

## Anti-objectifs

- **Passer seul à l'épisode suivant sur une erreur** : une scène sombre ou musicale prise pour le générique de fin ne doit jamais lancer le compte à rebours.
- **Perdre des boutons justes** : les méthodes actuelles restent en service tant que l'IA n'a pas fait mieux sur le jeu de contrôle.
- **Gêner la lecture** : l'écoute ne retient jamais le flux ; si le décodage ne suit pas, elle lâche (l'image avant le son).
- **Prendre la connexion du fournisseur** sur l'instance : une seule connexion simultanée, la détection n'en ouvre aucune.
- **Faire sortir quoi que ce soit** de chez l'utilisateur dans cette étape.

## Contraintes

- NAS DS918+ (Celeron, sans carte graphique) : le modèle s'exécute en Go pur, sans dépendance ajoutée à l'image.
- Une seule connexion chez le fournisseur.
- Applications natives (TV Fire OS, iOS) : elles lisent le fichier d'origine relayé par Kinoria ; l'écoute se fait donc côté serveur pour les trois lecteurs.
- PC de l'utilisateur avec GTX 1070 Ti disponible pour l'entraînement.
- Mesures identiques à l'entraînement et sur le NAS : même code Go et même version de ffmpeg, sinon le modèle se trompe.

## Approches

| | Approche | Pour | Contre |
|---|---|---|---|
| A | **Son d'abord, image ensuite** | Le son est déjà décodé pendant la lecture : presque aucune charge, même en 4K ; résultat mesurable vite. | Un générique de fin dont la musique commence sur la dernière scène est mal placé tant que l'image n'est pas là. |
| B | Son et image dès le départ | Plus juste sur la fin dès la première version. | Décoder des images 4K pendant le relais : risque de charge à mesurer d'abord ; deux fois plus de travail avant un premier résultat. |
| C | Grand modèle de vision sur des captures | Aucune mesure à concevoir. | Trop lourd pour le NAS ; par un service extérieur, des images sortent et chaque épisode coûte. |

**Choisie par l'utilisateur : A**, son puis image, avec pour but le modèle le plus complet.

## Décisions de l'utilisateur

| Sujet | Décision |
|---|---|
| Ordre des sources | Chapitres nommés d'abord, IA sinon. |
| Moment de l'analyse | Pendant la lecture. À l'avance seulement si ce n'est pas concluant. |
| Périmètre de l'apprentissage | Son instance seule d'abord, collaboratif ensuite. |
| Entrées de l'IA | Son d'abord, puis image. |

## Conception (choix du rédacteur, à corriger si besoin)

### 1. Écoute en direct

Aujourd'hui l'écoute (`internal/play/tap.go`) décode le son en 8 kHz mono, ne suit qu'une lecture commencée au premier octet, s'arrête au premier saut en avant, et ne rend son résultat qu'une fois la lecture finie (`OnAudio`).

À faire :
- produire **un vecteur de mesures par seconde, au fil de la lecture** ;
- suivre une lecture **reprise au milieu** ou après un saut ;
- garder les mesures de l'épisode en base, pour qu'une relecture ou un nouveau modèle puisse rejuger sans réécouter.

Mesures de son (détail laissé au constructeur) : énergie par bandes de fréquence, de quoi distinguer musique, parole et silence. La fréquence d'échantillonnage peut monter si 8 kHz ne suffit pas.

### 2. La répétition entre épisodes devient une entrée

La comparaison du son entre épisodes (`internal/play/fingerprint.go`, `compareEpisodes`) n'est plus une méthode à part. Son résultat, « ce passage a déjà été entendu dans un autre épisode de la série », est une mesure de plus donnée au modèle. C'est l'indice le plus fort pour un générique de début ; il vaut zéro tant qu'un seul épisode de la série a été écouté.

### 3. Le modèle

- Entrée : une **fenêtre** de vecteurs par seconde (une à deux minutes), plus la position dans l'épisode.
- Sortie, pour chaque seconde : scène, générique de début, générique de fin, avec une confiance.
- Petit modèle de séquence, exécuté en Go pur à partir d'un fichier de modèle versionné (version, schéma de mesures, poids), intégré à l'image Kinoria.
- Les secondes sont lissées et regroupées en tronçons ; un tronçon donne un repère avec sa confiance et la version du modèle.

Type exact du modèle et outil d'entraînement : laissés au constructeur. L'entraînement se fait sur le PC, hors de l'image ; il peut utiliser d'autres outils que Go tant que le calcul des mesures reste le code Go de Kinoria.

### 4. Exemples d'apprentissage

- **Étiquettes** : les épisodes à chapitres nommés. Leurs repères sont sûrs et personne n'étiquette à la main.
- **Collecte** : un outil lancé sur le PC lit ces épisodes par Kinoria et enregistre leurs mesures avec leurs étiquettes. Il utilise la connexion du fournisseur : il respecte le bail de connexion et s'arrête dès qu'une lecture démarre.
- **Première chose à mesurer** : combien d'épisodes et de séries du catalogue ont des chapitres nommés. Si c'est trop peu (ordre de grandeur : moins d'une trentaine de séries), on complète par les repères confirmés par l'usage (`internal/api/credits_usage.go`).
- Risque connu : les fichiers à chapitres nommés ne ressemblent pas forcément aux autres (origine, montage). Le jeu de contrôle doit donc contenir aussi des épisodes **sans** chapitres, vérifiés à la main.

### 5. Jeu de contrôle et règle de bascule

- Jeu fixe, jamais utilisé pour l'entraînement ; aucune série présente à la fois dans l'entraînement et dans le contrôle.
- Base de départ : les séries rassemblées en décembre (`credits-bench-274`), complétées d'épisodes sans chapitres vérifiés à la main.
- Mesuré séparément : générique de début, générique de fin, fausses alertes.
- Les méthodes actuelles (comparaison du son seule, seuils d'image `creditsPage`, apprentissage en tâche de fond, corrections par l'usage) sont notées sur le même jeu.
- **Bascule** : l'IA devient la source des épisodes sans chapitres seulement si elle fait mieux que les méthodes actuelles, sans plus de fausses alertes sur la fin. Les méthodes remplacées sont retirées après, dans un ticket à part.
- **Données dans un dépôt privé (décision de l'utilisateur, 23/12/2026)** : les mesures tirées des épisodes (jeu d'entraînement et jeu de contrôle) ne vont pas dans le dépôt public de Kinoria, qui ne reçoit que le code et le fichier de modèle. Elles vont dans un dépôt GitHub privé à part ; son ouverture sera revue plus tard, s'il y a un intérêt.
- Le score est rejoué avant chaque fusion qui touche aux mesures ou au modèle : une baisse bloque la fusion. Façon de le rejouer (sur le PC, ou par une CI qui lit le dépôt privé) laissée au constructeur ; la CI du dépôt public ne doit jamais publier ces données dans ses journaux ni ses artefacts.

### 6. Pendant la lecture, côté lecteurs

- Les repères sont décidés au fil de l'écoute et enregistrés aussitôt.
- Les trois lecteurs (web, TV, iOS) interrogent régulièrement un point d'API pour recevoir les repères de l'épisode en cours. Cela demande un nouvel APK et un nouvel IPA.
- Première lecture d'un épisode : le bouton du générique de début peut arriver quelques secondes après son commencement. Lectures suivantes : le repère est déjà en base, le bouton est à l'heure.
- Carte « épisode suivant » : compte à rebours seulement si la confiance est très haute (seuil réglé sur le jeu de contrôle) ; sinon la carte s'affiche sans passer seule.

### 7. Image (seconde étape)

- Mesurer d'abord la charge du NAS quand il décode des images-clés réduites pendant une lecture 4K HEVC ; repli possible sur Quick Sync.
- Ajouter au vecteur par seconde des mesures d'image : niveaux, couleur, présence de texte, défilement, changement de plan.
- Nouveau schéma de mesures, nouveau modèle, même jeu de contrôle : l'image n'entre que si elle améliore le score.

### 8. Administration › Génériques

La page existante (#269) affiche en plus : le modèle en service (version, score sur le jeu de contrôle) et, pour chaque repère, sa source (chapitres, IA, ancienne méthode) et sa confiance.

### 9. Précisions après relecture (choix du rédacteur)

- **Jeu de contrôle : à refaire.** La branche `credits-bench-274` ne contient que des mesures d'image autour du générique de fin de 49 épisodes : ni son, ni repère de début, ni identifiant d'épisode. Le jeu de contrôle est donc construit de zéro : des épisodes du catalogue, avec et sans chapitres, dont les repères de début et de fin sont relevés puis vérifiés sur des captures et à l'écoute.
- **Note des méthodes actuelles : une photo figée.** L'apprentissage en tâche de fond et les corrections par l'usage ne se rejouent pas hors ligne. Leur note est donc calculée une fois, sur les repères présents dans la base de production pour les épisodes du jeu de contrôle, puis gardée comme référence.
- **« Mieux » veut dire** : au moins aussi bien sur le début **et** sur la fin, strictement mieux sur l'un des deux, et pas plus de fausses alertes sur la fin.
- **Avant la bascule**, l'IA n'est montrée que là où les méthodes actuelles n'ont aucun repère, et jamais avec le compte à rebours. Partout ailleurs elle est enregistrée sans être affichée, pour être comparée.
- **Ordre des sources** (`SetEpisodeMarkers`, `internal/store/markers.go`) : corrections par l'usage, puis chapitres nommés, puis IA, puis anciennes méthodes. Une IA plus récente remplace un repère d'une IA plus ancienne.
- **Les corrections par l'usage restent** au-dessus de l'IA après la bascule : le geste du spectateur a toujours le dernier mot, et les événements envoyés par les lecteurs ne changent pas. Seules la comparaison du son comme méthode à part, les seuils d'image et l'apprentissage en tâche de fond sont candidats au retrait.
- **Reprise au milieu : MKV seulement.** L'écoute envoie les octets relayés à ffmpeg. Un MKV repris au milieu se décode si l'en-tête du fichier est rejoué ; un MP4 non, son index étant ailleurs dans le fichier. Pour un MP4, l'écoute ne suit donc que les lectures commencées au début. La part des MP4 dans le catalogue est comptée à l'étape 1 ; si elle est forte, c'est un argument pour l'analyse à l'avance.
- **Outil de collecte** : il tourne dans l'image Kinoria (même ffmpeg), dans un conteneur sur le PC. Il ne lit que le début et la fin de chaque épisode plus quelques passages du milieu, et il est soumis au budget quotidien existant (`creditsSettings.budget`).

## Ordre de travail proposé

1. Compter les épisodes à chapitres nommés ; écoute en direct avec mesures de son par seconde, reprise comprise.
2. Outil de collecte, jeu d'entraînement, jeu de contrôle, notes des méthodes actuelles.
3. Modèle son, moteur Go, décision à la volée.
4. Repères en direct pour les trois lecteurs, carte et compte à rebours selon la confiance.
5. Bascule si le score le permet, puis retrait des méthodes remplacées.
6. Image : mesure de charge, mesures, nouveau modèle.

Suites possibles, hors de ce document : analyse à l'avance par l'IA ; apprentissage collaboratif.

## Laissé au constructeur

- Mesures de son exactes et fréquence d'échantillonnage.
- Type et taille du modèle, outil d'entraînement, format du fichier de modèle.
- Schéma de la base pour les mesures par seconde et leur durée de conservation.
- Règle de justesse d'un repère (tolérance en secondes), reprise du banc de décembre si elle convient.
- Fréquence d'interrogation du point d'API par les lecteurs.

## Vérification

- Tests Go du moteur et de la décision à la volée sur des vecteurs enregistrés.
- Score sur le jeu de contrôle (dépôt privé) avant chaque fusion concernée.
- Instance d'essai : un épisode sans chapitres jamais vu, lancé du début puis repris au milieu, sur le web, la TV (adb) et l'iPhone ; boutons, carte et compte à rebours vérifiés.
- Charge du processeur du NAS pendant une lecture 4K, avec le son seul puis avec l'image.
