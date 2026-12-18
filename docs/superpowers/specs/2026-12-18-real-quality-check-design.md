# Qualité réelle vérifiée avant la lecture (#287)

Date : 18/12/2026 · Version 1.7.0 « Films et séries » · Branche `feat/real-quality-check`

## Intention

Les titres des fournisseurs annoncent souvent plus que ce que contient le fichier : une « 4K » qui est une 1080p agrandie, un « HDR » sans HDR, un débit trop faible pour la résolution. Kinoria vise la haute fidélité de l'image et du son : il ne doit jamais lancer par défaut une version qui ment quand une version honnête existe, et la fiche technique doit dire ce que contient vraiment le fichier.

Aujourd'hui, la fiche n'est corrigée d'après le fichier que lorsque le lecteur web convertit (`fileSeen`, `internal/api/filetech.go`, branché sur `play.Player.OnFile`). La TV et l'iPhone, les principaux écrans, lisent le fichier d'origine (`?direct=1` dans `plan`, `internal/api/playback.go`) : Kinoria ne voit jamais ces fichiers et leurs fiches restent celles du fournisseur. Le débit utilisé par le classement (`better`, `internal/api/sources.go`) est celui que déclare le fournisseur, jamais mesuré.

## Objectifs

- Sonder l'en-tête de chaque version de film et d'épisode : codec, définition, HDR10 / HLG / Dolby Vision et son profil, pistes son, durée, taille. En déduire le débit réel (taille × 8 ÷ durée).
- Porter un verdict par version : **HDR absent**, **débit faible**, **fausse 4K**, ou vérifiée.
- Classer les versions d'après la fiche corrigée et le débit mesuré.
- Le montrer : badges « 4K vérifiée » / « HDR vérifié », mentions « 4K douteuse » / « HDR absent » / « débit faible », ligne « Débit mesuré » dans le panneau ⋯.

- Retirer du filtre Qualité et des badges d'affiche une qualité qu'aucune version ne porte vraiment.

## Non-objectifs

- TV en direct (le classement des chaînes par nom reste tel quel).
- Analyse des images pour détecter un agrandissement : trop lourde (des dizaines de Mo par version) sur une seule connexion.
- Cacher ou supprimer une version : elle est déclassée, toujours choisissable.

## Anti-objectifs (échec même si ça marche)

- Lire un flux en tâche de fond pendant que quelqu'un regarde : une seule connexion chez le fournisseur. Le sondage de fond cède sa place à toute lecture, comme l'apprentissage des génériques.
- Retarder le démarrage de plus de 3 s : le sondage au lancement abandonne et la lecture part quand même.
- Déclasser une version honnête faute d'information : sans sondage (taille ou durée inconnues), aucun verdict, le classement actuel s'applique.

## Contraintes

- Une connexion simultanée chez le fournisseur ; les appels au catalogue ne comptent pas, la lecture de l'en-tête si.
- La TV et l'iPhone affichent l'accueil web ; les lecteurs sont natifs.
- La maquette « Avant-première » est la référence : badges et mentions y sont ajoutés (section « Fiche d'un titre », artifact + `docs/maquette-avant-premiere.html`) avant d'être codés.
- Validation locale (serveur d'essai, faux fournisseur) ; pas de déploiement NAS avant la fin de la 1.7.0.

## Approches envisagées

| | Quand | Pour | Contre |
|---|---|---|---|
| A | Au lancement seulement | Simple, toujours à jour | +1–2 s au démarrage ; une seule version sondée, le classement ne profite pas des autres |
| B | En tâche de fond seulement | Classement juste dès le premier clic, aucun délai | Le catalogue entier prend du temps ; une version jamais vue reste non vérifiée |
| **C** | **B, plus A en secours** | Le meilleur des deux | Un peu plus de code |

**Choisie : C** (décision de l'utilisateur).

## Conception

### 1. Sondage d'une version

- Réutiliser le relais et ffprobe (`ProbeFile`, `internal/play/listen.go`), étendu aux flux : `-show_entries format=duration,size:stream=codec_type,codec_name,width,height,color_transfer,side_data_list:…` (ou `-show_streams` en JSON). Seuls l'en-tête et l'index sont lus.
- La taille vient de `format.size` ; à défaut, de `Content-Length` vu par le relais.
- Résultat : un `play.FileInfo` (déjà utilisé par `mergeFileTech`) plus `Size` (octets). Le HDR se lit comme `parseFile` : `smpte2084` → HDR10, `arib-std-b67` → HLG, enregistrement DOVI → Dolby Vision + profil.
- Le résultat passe par le même chemin que la correction web : `fileSeen` (film) / `episodeFileSeen` (épisode), via `mergeFileTech`, qui gagne : débit mesuré, et un marqueur « vérifié ».

### 2. Ce qui est enregistré

Dans `source.Tech` (JSON déjà stocké par version) :
- `Checked int64` : date du sondage (unix). Non nul = la fiche vient du fichier.
- `MeasuredBitrate int` (kb/s) : taille × 8 ÷ durée ÷ 1000. Le `Bitrate` déclaré reste, pour comparaison.
- Le HDR déclaré par le fournisseur est conservé à part (`ClaimedHDR`) quand le fichier le contredit, pour afficher « HDR absent ».

La correction faite par la conversion web pose aussi `Checked` (et le débit mesuré si la taille est connue).

**Épisodes (choix de conception)** : la fiche d'un épisode ne vit que dans la liste d'épisodes en cache, refaite chez le fournisseur après `episodesTTL` ; une correction y serait perdue et le sondage recommencerait sans fin. Les résultats de sondage des épisodes sont donc gardés dans une table à eux (clé : identifiant de l'épisode chez le fournisseur), et fusionnés dans la liste à chaque fois qu'elle est refaite. Les films gardent leur fiche par version (`SetStreamTech`), qui ne s'efface pas.

### 3. Verdicts (dans `describe`, `internal/api/sources.go`)

Quand `Checked` est posé :
- **Le nom ne décide plus** : la résolution et le HDR viennent de la fiche seule. Aujourd'hui `describe` reprend « HDR » / « DV » du nom quand la fiche n'a pas de HDR : avec `Checked`, ce repli est sauté.
- **HDR absent** : nom ou catégorie annoncent HDR / DV / HDR10+, fichier SDR. Classé SDR.
- **Débit faible** : débit mesuré sous le seuil de sa définition et de son codec :

  | Définition | HEVC / AV1 | H.264 / autres |
  |---|---|---|
  | 2160p | 8 Mb/s | 12 Mb/s |
  | 1080p | 2,5 Mb/s | 4 Mb/s |

- **Fausse 4K** : 2160p sous le seuil 2160p. Classée comme 1080p (`res = 30`) : derrière une 1080p de bon débit, à égalité de rang de résolution sinon.
- **Vérifiée** : sondée et aucun des cas ci-dessus. « 4K vérifiée » si 2160p, « HDR vérifié » si HDR10 / HDR10+ / HLG / DV lu dans le fichier.

**Versions d'une série (choix de conception)** : une version de série est aujourd'hui décrite par le premier épisode de sa liste qui a une fiche (`cachedEpisodeTech`). Elle le sera désormais par un épisode sondé en priorité (celui de la saison regardée, sinon le plus récent sondé) : les puces, le badge et le choix par défaut suivent son verdict.

`sourceView` gagne `Verdict []string` (`"4k-ok"`, `"hdr-ok"`, `"fake-4k"`, `"no-hdr"`, `"low-bitrate"`) et `MeasuredBitrate`. `better` compare le débit mesuré quand les deux versions en ont un, sinon le déclaré, comme aujourd'hui.

### 3 bis. Filtre Qualité et badges du catalogue (décision de l'utilisateur)

Les qualités d'un titre (filtre 4K / HDR / DV, badges des affiches) sont aujourd'hui déduites du nom et de la catégorie de ses versions (`catalog.StreamQuality`), même quand la fiche dit le contraire. Désormais, pour une version sondée (`Checked`), seule la fiche compte : une fausse 4K n'apporte pas « 4K », une version sans HDR n'apporte pas « HDR » / « DV ». Un titre garde une qualité si au moins une de ses versions la porte vraiment (ou, non sondée, l'annonce). `RefreshQuality` est relancé après chaque sondage.

### 4. Sondage de fond

- Nouvelle boucle sur le modèle de `credits_learn.go` : même `withLearnLease` (connexion libre seulement), même `yield` appelé par toute lecture, même attente quand la connexion est prise. Les deux boucles ne doivent jamais occuper la connexion en même temps : une seule file de travail de fond partagée, ou un verrou commun.
- Candidats : films et séries qui ont plusieurs versions, ou dont une version annonce 4K / HDR / DV. Ordre : « Reprendre », Ma liste, séries suivies, nouveautés.
- Pour une série : les épisodes en cours / suivants d'abord, puis un épisode par saison et par version (les versions d'une saison viennent en général du même encodage ; le verdict d'un épisode éclaire la saison, mais seul l'épisode sondé est corrigé).
- Une version n'est sondée qu'une fois (`Checked` posé) ; un échec est retenté après un délai.
- Réglages (choix de conception, à confirmer par l'utilisateur) : le sondage suit le marche/arrêt et la plage horaire de l'apprentissage des génériques (`creditsSettings`) ; il ne lit que l'en-tête et n'a pas de budget de données propre. Le sondage au lancement reste toujours actif.

### 5. Sondage au lancement

- Dans `plan`, branche `?direct=1` (lecteurs natifs) : si la version choisie n'a pas `Checked`, la sonder avec un délai maximal de 3 s, puis rendre la lecture. Au-delà, ou en cas d'erreur, lecture sans attendre ; le sondage ne continue pas en arrière-plan (la lecture prend la connexion).
- Le choix de version n'est pas refait après ce sondage : il sert aux lectures suivantes et à la fiche.
- Le web ne sonde pas au lancement : sa conversion corrige déjà.

### 6. Affichage

- Puces de version (`web/src/components/Sources.tsx`) : badge « 4K vérifiée » / « HDR vérifié » ; mention discrète « 4K douteuse », « HDR absent », « débit faible ».
- Panneau ⋯ (`TechInfo.tsx`) : « Débit mesuré » à côté de « Débit », une ligne « Vérifiée le … » ou « Non vérifiée ».
- Textes en français dans le code, traductions anglaises dans `web/src/i18n/en/`.
- Maquette mise à jour d'abord.

## Laissé au constructeur

- Format exact de la sortie ffprobe (compact ou JSON) et son analyse.
- Partage de la connexion entre les deux boucles de fond (file commune ou verrou).
- Délai avant de retenter un sondage en échec.
- Emplacement du tableau de bord d'administration, s'il est utile (version sondée en cours, comme pour l'apprentissage).
