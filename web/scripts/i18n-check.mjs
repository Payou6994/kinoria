// Translation check (npm run i18n):
// 1. every text passed to t() or tn() has its English translation (src/i18n/en);
// 2. no hard-coded interface text: JSX text, readable attributes (placeholder, title, aria-label, alt, as "…" or
//    {"…"}) and French or English sentences outside t() / tn(). A line marked "i18n-ignore" (in a comment) is skipped.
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

// Dictionary: keys of the src/i18n/en/*.ts files (« "français": "english", »).
const keys = new Set();
const enDir = join(root, "i18n", "en");
for (const f of readdirSync(enDir)) {
  const src = readFileSync(join(enDir, f), "utf8");
  for (const m of src.matchAll(/^\s*("(?:[^"\\]|\\.)*")\s*:/gm)) keys.add(JSON.parse(m[1]));
}

/** End of a string opened at i (quote c), skipping escaped characters. */
function endOfString(s, i) {
  const c = s[i];
  let j = i + 1;
  while (j < s.length && s[j] !== c) j += s[j] === "\\" ? 2 : 1;
  return j;
}

/** Replaces comments with spaces (same positions), respecting strings. */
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

/** [start, end[ ranges of the t( … ) and tn( … ) calls. */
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

// English sentences written in the code instead of going through t() with their French key (ticket #160).
const english = /^[A-Z][a-z]+(?: [\w'’-]+){2,}/;
const englishWords = /\b(the|your|you|is|are|not|cannot|can't|please|failed|unable|could|this|was)\b/;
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

  // 1. t() / tn() texts without a translation.
  for (const [a, b] of spans) {
    for (const m of s.slice(a, b).matchAll(/"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|`([^`$]*)`/g)) {
      const text = m[1] !== undefined ? JSON.parse(`"${m[1]}"`) : (m[2] ?? m[3]).replace(/\\'/g, "'");
      if (/[A-Za-zÀ-ÿ]/.test(text) && !keys.has(text) && !ignored(a + m.index)) {
        missing.add(`${rel}:${lineOf(a + m.index)}  ${JSON.stringify(text)}`);
      }
    }
  }

  if (file.endsWith(".tsx")) {
    // 2a. JSX text: after a tag's ">", up to "<" or "{".
    for (const m of s.matchAll(/(?<![=\-])>([^<>{}]*[A-Za-zÀ-ÿ]{2,}[^<>{}]*)(?=[<{])/g)) {
      const text = m[1].trim();
      // (except generic types: useState<X>(…), and code between two JSX expressions)
      if (text && !/^[();:]/.test(text) && !/^[\w$.]+\s*(=>|&&|\|\||\?)/.test(text) && !/[;=(,]\s*$/.test(text)) {
        report(m.index, `JSX text: ${JSON.stringify(text)}`);
      }
    }
    // 2b. Attributes read by the user or by screen readers.
    for (const m of s.matchAll(/\b(placeholder|title|aria-label|alt|label)="([^"]*[A-Za-zÀ-ÿ][^"]*)"/g)) {
      report(m.index, `attribute ${m[1]}: ${JSON.stringify(m[2])}`);
    }
    // Same attributes given as a JS string: placeholder={"…"} (ticket #160).
    // Brand names and values made only of ${…} are not interface text.
    for (const m of s.matchAll(/\b(placeholder|title|aria-label|alt|label)=\{\s*(["'`])([^"'`]*[A-Za-zÀ-ÿ][^"'`]*)\2\s*\}/g)) {
      const text = m[3].replace(/\$\{[^}]*\}/g, "");
      if (/[A-Za-zÀ-ÿ]/.test(text) && text.trim() !== "Kinoria") report(m.index, `attribute ${m[1]}: ${JSON.stringify(m[3])}`);
    }
  }
  // 2c. French strings outside t() / tn().
  for (const m of s.matchAll(/"((?:[^"\\\n]|\\.)*)"|'((?:[^'\\\n]|\\.)*)'|`((?:[^`\\]|\\.)*)`/g)) {
    const text = m[1] ?? m[2] ?? m[3];
    if (!text || (!/\s/.test(text.trim()) && !/[éèêàâçôûùîïëœ]/i.test(text))) continue;
    const plain = text.replace(/\$\{[^}]*\}/g, "");
    if (!french.test(plain) && !(english.test(plain) && englishWords.test(plain))) continue;
    if (inCall(m.index)) continue;
    const before = s.slice(Math.max(0, m.index - 30), m.index);
    if (/(import|from|className=|console\.\w+\()\s*$/.test(before)) continue;
    report(m.index, `string: ${JSON.stringify(text.length > 70 ? text.slice(0, 70) + "…" : text)}`);
  }
}

if (missing.size) console.error(`Missing translations (${missing.size}):\n  ${[...missing].join("\n  ")}`);
if (problems.length) console.error(`Hard-coded texts (${problems.length}):\n  ${problems.join("\n  ")}`);
if (missing.size || problems.length) process.exit(1);
console.log(`Translation complete: ${keys.size} texts, ${files.length} files.`);
