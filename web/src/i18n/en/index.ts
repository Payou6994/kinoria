/**
 * Dictionnaire anglais : texte français (clé, tel qu'écrit dans t()) → texte anglais. Un fichier par zone de
 * l'interface, réunis ici. Ajouter une zone : créer le fichier, l'importer ci-dessous.
 */
import { common } from "./common";
import { profiles } from "./profiles";

export const en: Record<string, string> = { ...common, ...profiles };
