/**
 * Dictionnaire anglais : texte français (clé, tel qu'écrit dans t()) → texte anglais. Un fichier par zone de
 * l'interface, réunis ici. Ajouter une zone : créer le fichier, l'importer ci-dessous.
 */
import { account } from "./account";
import { admin } from "./admin";
import { browse } from "./browse";
import { common } from "./common";
import { player } from "./player";
import { profiles } from "./profiles";
import { sources } from "./sources";

export const en: Record<string, string> = { ...common, ...profiles, ...account, ...browse, ...player, ...admin, ...sources };
