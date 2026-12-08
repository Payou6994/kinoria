/**
 * English dictionary: French text (key, as written in t()) → English text. One file per area of
 * the interface, gathered here. To add an area: create the file, import it below.
 */
import { account } from "./account";
import { admin } from "./admin";
import { browse } from "./browse";
import { common } from "./common";
import { genres } from "./genres";
import { player } from "./player";
import { profiles } from "./profiles";
import { sources } from "./sources";

export const en: Record<string, string> = { ...genres, ...common, ...profiles, ...account, ...browse, ...player, ...admin, ...sources };
