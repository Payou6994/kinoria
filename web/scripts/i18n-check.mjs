// Contrôle de la traduction (npm run i18n) :
// 1. chaque texte passé à t() ou tn() a sa traduction anglaise (src/i18n/en) ;
// 2. aucun texte d'interface en dur : texte JSX, attributs lisibles (placeholder, title, aria-label, alt) et chaînes en
//    français hors de t() / tn(). Une ligne marquée « i18n-ignore » (en commentaire) est ignorée.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../src/", import.meta.url));
const files = [];
(function walk(dir) {
  for (const f of readdirSync(dir)) {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) {
      if (f !== "i18n") walk(p);
    } else if (/\.(tsx?|mts)$/.test(f) && !f.endsWith(".d.ts") && f !== "i18n.ts") files.push(p);
  }
})(root);

// Dictionnaire : clés des fichiers src/i18n/en/*.ts (« "français": "english", »).
const keys = new Set();
const enDir = join(root, "i18n", "en");
for (const f of readdirSync(enDir)) {
  const src = readFileSync(join(enDir, f), "utf8");
  for (const m of src.matchAll(/^\s*("(?:[^"\\]|\\.)*")\s*:/gm)) keys.add(JSON.parse(m[1]));
}

/** Fin d'une chaîne ouverte en i (guillemet c), en sautant les caractères échappés. */
function endOfString(s, i) {
  const c = s[i];
  let j = i + 1;
  while (j < s.length && s[j] !== c) j += s[j] === "\\" ? 2 : 1;
  return j;
}

/** Remplace les commentaires par des espaces (mêmes positions), en respectant les chaînes. */
function stripComments(s) {
  let out = "";
  for (let i = 0; i < s.length; ) {
    const c = s[i];
    if (c === '"' || c === "'" || c === "`") {
      const j = endOfString(s, i);
      out += s.slice(i, j + 1);
      i = j + 1;
    } else if (c === "/" && s[i + 1] === "/") {
      const j = s.indexOf("\n", i);
      const end = j < 0 ? s.length : j;
      out += " ".repeat(end - i);
      i = end;
    } else if (c === "/" && s[i + 1] === "*") {
      const j = s.indexOf("*/", i + 2);
      const end = j < 0 ? s.length : j + 2;
      out += s.slice(i, end).replace(/[^\n]/g, " ");
      i = end;
    } else {
      out += c;
      i++;
    }
  }
  return out;
}

/** Intervalles [début, fin[ des appels t( … ) et tn( … ). */
function callSpans(s) {
  const spans = [];
  for (const m of s.matchAll(/(?<![\w.$])(t|tn)\(/g)) {
    let depth = 0;
    let i = m.index + m[0].length - 1;
    for (; i < s.length; i++) {
      const c = s[i];
      if (c === '"' || c === "'" || c === "`") i = endOfString(s, i);
      else if (c === "(") depth++;
      else if (c === ")" && --depth === 0) break;
    }
    spans.push([m.index, i + 1]);
  }
  return spans;
}

const french =
  /[éèêàâçôûùîïëœÉÈÀÇ]|\b(le|la|les|des|du|une|un|de|et|pour|avec|sur|dans|pas|vous|votre|aucun|aucune|est|sont)\b/i;
const problems = [];
const missing = new Set();

for (const file of files) {
  const raw = readFileSync(file, "utf8");
  const s = stripComments(raw);
  const rawLines = raw.split("\n");
  const lineOf = (i) => s.slice(0, i).split("\n").length;
  const ignored = (i) => rawLines[lineOf(i) - 1].includes("i18n-ignore");
  const spans = callSpans(s);
  const inCall = (i) => spans.some(([a, b]) => i >= a && i < b);
  const rel = relative(root, file).replace(/\\/g, "/");
  const report = (i, what) => !ignored(i) && problems.push(`${rel}:${lineOf(i)}  ${what}`);

  // 1. Textes de t() / tn() sans traduction.
  for (const [a, b] of spans) {
    for (const m of s.slice(a, b).matchAll(/"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|`([^`$]*)`/g)) {
      const text = m[1] !== undefined ? JSON.parse(`"${m[1]}"`) : (m[2] ?? m[3]).replace(/\\'/g, "'");
      if (/[A-Za-zÀ-ÿ]/.test(text) && !keys.has(text) && !ignored(a + m.index)) {
        missing.add(`${rel}:${lineOf(a + m.index)}  ${JSON.stringify(text)}`);
      }
    }
  }

  if (file.endsWith(".tsx")) {
    // 2a. Texte JSX : après une balise « > », jusqu'à « < » ou « { ».
    for (const m of s.matchAll(/(?<![=\-])>([^<>{}]*[A-Za-zÀ-ÿ]{2,}[^<>{}]*)(?=[<{])/g)) {
      const text = m[1].trim();
      // (sauf les types génériques : useState<X>(…), et le code entre deux expressions JSX)
      if (text && !/^[();:]/.test(text) && !/^[\w$.]+\s*(=>|&&|\|\||\?)/.test(text) && !/[;=(,]\s*$/.test(text)) {
        report(m.index, `texte JSX : ${JSON.stringify(text)}`);
      }
    }
    // 2b. Attributs lus par l'utilisateur ou les lecteurs d'écran.
    for (const m of s.matchAll(/\b(placeholder|title|aria-label|alt|label)="([^"]*[A-Za-zÀ-ÿ][^"]*)"/g)) {
      report(m.index, `attribut ${m[1]} : ${JSON.stringify(m[2])}`);
    }
  }
  // 2c. Chaînes en français hors de t() / tn().
  for (const m of s.matchAll(/"((?:[^"\\\n]|\\.)*)"|'((?:[^'\\\n]|\\.)*)'|`((?:[^`\\]|\\.)*)`/g)) {
    const text = m[1] ?? m[2] ?? m[3];
    if (!text || (!/\s/.test(text.trim()) && !/[éèêàâçôûùîïëœ]/i.test(text))) continue;
    if (!french.test(text.replace(/\$\{[^}]*\}/g, ""))) continue;
    if (inCall(m.index)) continue;
    const before = s.slice(Math.max(0, m.index - 30), m.index);
    if (/(import|from|className=|console\.\w+\()\s*$/.test(before)) continue;
    report(m.index, `chaîne : ${JSON.stringify(text.length > 70 ? text.slice(0, 70) + "…" : text)}`);
  }
}

if (missing.size) console.error(`Traductions manquantes (${missing.size}) :\n  ${[...missing].join("\n  ")}`);
if (problems.length) console.error(`Textes en dur (${problems.length}) :\n  ${problems.join("\n  ")}`);
if (missing.size || problems.length) process.exit(1);
console.log(`Traduction complète : ${keys.size} textes, ${files.length} fichiers.`);
