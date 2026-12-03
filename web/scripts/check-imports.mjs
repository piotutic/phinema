// Checks the import rules of docs/ARCHITECTURE.md ("Web") over web/src.
//
// The target layout is app/, features/<name>/ and shared/. Its rules are
// enforced in full for whatever already lives there:
//   - features/<name>/ has an index.ts(x), and code outside the feature
//     imports it only through that file;
//   - features never import app/; shared/ never imports features/, app/ or
//     the legacy layout;
//   - features/ holds only feature folders, shared/ only api/, ui/, nav/
//     and lib/;
//   - every relative import resolves to a file, and imports are relative.
//
// The legacy layout (everything else) is held by a ratchet. Its violations
// are listed in import-baseline.txt; one that is not listed fails, and so
// does a listed one that no longer occurs:
//   - root:   an entry at the top of web/src other than app/, features/, shared/;
//   - file:   a file inside a legacy folder;
//   - entry:  a legacy file importing a file in another top-level folder that
//             is not that folder's index file;
//   - legacy: a file in features/ or app/ importing the legacy layout.
// docs/ARCHITECTURE.md ("Changing the baseline or a budget") says when a
// line may be added.
//
// Usage: node scripts/check-imports.mjs [--prune | --write]
//   --prune  deletes the baseline lines that no longer occur; never adds any.
//   --write  rewrites the baseline from the current tree. A maintainer's
//            action (after merging branches that moved code), never a way to
//            make a failure go away.

import { existsSync, readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const src = resolve(here, "../src");
const baselineFile = join(here, "import-baseline.txt");
const doc = "docs/ARCHITECTURE.md";
const prune = process.argv.includes("--prune");
const write = process.argv.includes("--write");

const sharedFolders = ["api", "ui", "nav", "lib"];
const rootEntries = ["app", "features", "shared"];

const baselineHeader = `# Legacy import-rule violations (docs/ARCHITECTURE.md, Web), checked by
# check-imports.mjs. A violation not listed here fails, and so does a line
# that no longer occurs, so this list shrinks as the move map lands. Add a
# line only as "Changing the baseline or a budget" in docs/ARCHITECTURE.md
# allows, with the reason in the commit message.
`;

/** Every file under dir, as paths relative to src with forward slashes. */
function walk(dir) {
  const out = [];
  for (const name of readdirSync(dir).sort()) {
    const full = join(dir, name);
    if (statSync(full).isDirectory()) out.push(...walk(full));
    else out.push(relative(src, full).split("\\").join("/"));
  }
  return out;
}

// Keywords after which a "/" starts a regular expression, not a division.
const beforeRegex = new Set(["return", "typeof", "case", "do", "else", "in", "of", "new", "delete", "void", "throw", "yield", "await"]);

/** The end of a template literal that starts at i (just past its backtick). */
function skipTemplate(text, i) {
  while (i < text.length) {
    const c = text[i];
    if (c === "\\") i += 2;
    else if (c === "`") return i + 1;
    else if (c === "$" && text[i + 1] === "{") {
      let depth = 1;
      i += 2;
      while (i < text.length && depth > 0) {
        const d = text[i];
        if (d === "{") depth++;
        else if (d === "}") depth--;
        else if (d === "`") {
          i = skipTemplate(text, i + 1);
          continue;
        } else if (d === '"' || d === "'") {
          i++;
          while (i < text.length && text[i] !== d && text[i] !== "\n") i += text[i] === "\\" ? 2 : 1;
        }
        i++;
      }
    } else i++;
  }
  return i;
}

/**
 * Splits source text into identifiers, strings and punctuation, dropping
 * comments, template literals and regular expressions, so that only real
 * import statements are seen. JSX text is not understood, but a quote or
 * slash in it never reaches past its line, which is enough for imports.
 */
function tokens(text, css) {
  const out = [];
  const last = () => out[out.length - 1];
  let i = 0;
  while (i < text.length) {
    const c = text[i];
    const next = text[i + 1];
    if (/\s/.test(c)) {
      i++;
    } else if (c === "/" && next === "*") {
      const end = text.indexOf("*/", i + 2);
      i = end < 0 ? text.length : end + 2;
    } else if (!css && c === "/" && next === "/") {
      const end = text.indexOf("\n", i);
      i = end < 0 ? text.length : end;
    } else if (c === '"' || c === "'") {
      // A string ends on its line; a lone quote (JSX text) is punctuation.
      let j = i + 1;
      let value = "";
      while (j < text.length && text[j] !== c && text[j] !== "\n") {
        if (text[j] === "\\") j++;
        value += text[j];
        j++;
      }
      if (text[j] === c) {
        out.push({ kind: "str", value });
        i = j + 1;
      } else {
        out.push({ kind: "punct", value: c });
        i++;
      }
    } else if (!css && c === "`") {
      i = skipTemplate(text, i + 1);
      out.push({ kind: "template", value: "" });
    } else if (!css && c === "/" && regexMayStart(last())) {
      let j = i + 1;
      let inClass = false;
      while (j < text.length && text[j] !== "\n") {
        if (text[j] === "\\") j++;
        else if (text[j] === "[") inClass = true;
        else if (text[j] === "]") inClass = false;
        else if (text[j] === "/" && !inClass) break;
        j++;
      }
      if (text[j] === "/") {
        i = j + 1;
        while (/[a-z]/.test(text[i] ?? "")) i++;
        out.push({ kind: "regex", value: "" });
      } else {
        out.push({ kind: "punct", value: c });
        i++;
      }
    } else if (/[\d]/.test(c)) {
      let j = i + 1;
      while (j < text.length && /[\w.]/.test(text[j])) j++;
      out.push({ kind: "num", value: text.slice(i, j) });
      i = j;
    } else if (/[A-Za-z_$@]/.test(c) || (css && c === "-")) {
      // CSS names may contain hyphens; script names may not.
      const name = css ? /[\w$@-]/ : /[\w$]/;
      let j = i + 1;
      while (j < text.length && name.test(text[j])) j++;
      out.push({ kind: "id", value: text.slice(i, j) });
      i = j;
    } else {
      out.push({ kind: "punct", value: c });
      i++;
    }
  }
  return out;
}

function regexMayStart(prev) {
  if (!prev) return true;
  if (prev.kind === "punct") return ![")", "]", "}"].includes(prev.value);
  if (prev.kind === "id") return beforeRegex.has(prev.value);
  return false;
}

/** The import specifiers of a source or CSS file. */
function specifiers(file, text) {
  const css = file.endsWith(".css");
  const ts = tokens(text, css);
  const out = [];
  for (let k = 0; k < ts.length; k++) {
    const t = ts[k];
    const a = ts[k + 1];
    const b = ts[k + 2];
    if (css) {
      if (t.kind === "id" && t.value === "@import") {
        if (a?.kind === "str") out.push(a.value);
        else if (a?.value === "url" && b?.value === "(" && ts[k + 3]?.kind === "str") out.push(ts[k + 3].value);
      }
      continue;
    }
    if (t.kind !== "id" || ts[k - 1]?.value === ".") continue;
    if ((t.value === "from" || t.value === "import") && a?.kind === "str") out.push(a.value);
    else if (t.value === "import" && a?.value === "(" && b?.kind === "str") out.push(b.value);
  }
  return out;
}

/**
 * The file a relative specifier names: { path } relative to src, { outside }
 * when it is a file outside src, or null when there is no such file.
 */
function resolveImport(fromFile, spec) {
  const bare = spec.split("?")[0];
  const base = join(src, dirname(fromFile), bare);
  // TypeScript lets "./x.js" name x.ts or x.tsx, and "./x.jsx" x.tsx.
  const stem = base.replace(/\.jsx?$/, "");
  const swapped = stem === base ? [] : base.endsWith(".jsx") ? [`${stem}.tsx`] : [`${stem}.ts`, `${stem}.tsx`];
  const candidates = [base, ...swapped, ...["ts", "tsx", "d.ts", "css"].map((e) => `${base}.${e}`)];
  candidates.push(...["index.ts", "index.tsx", "index.css"].map((n) => join(base, n)));
  for (const full of candidates) {
    if (existsSync(full) && statSync(full).isFile()) {
      const rel = relative(src, full).split("\\").join("/");
      return rel.startsWith("..") ? { outside: rel } : { path: rel };
    }
  }
  return null;
}

const isIndex = (path) => /^index\.(ts|tsx|css)$/.test(path.split("/").pop());

/** The feature folder a file is in ("features/home"), or null. */
function featureOf(path) {
  const parts = path.split("/");
  return parts[0] === "features" && parts.length > 2 ? `features/${parts[1]}` : null;
}

const isLegacy = (path) => !rootEntries.includes(path.split("/")[0]);

const files = walk(src);
const errors = []; // rules of the target layout: never baselined
const found = new Set(); // legacy violations, in baseline format

for (const entry of readdirSync(src).sort()) {
  if (!rootEntries.includes(entry)) {
    found.add(`root ${entry}${statSync(join(src, entry)).isDirectory() ? "/" : ""}`);
  }
}

const features = new Set();
for (const f of files) {
  const parts = f.split("/");
  if (parts.length > 1 && isLegacy(f)) found.add(`file ${f}`);
  if (parts[0] === "features") {
    if (parts.length === 2) errors.push(`${f}: features/ holds only feature folders, one per feature.`);
    else features.add(featureOf(f));
  }
  if (parts[0] === "shared" && (parts.length === 2 || !sharedFolders.includes(parts[1]))) {
    errors.push(`${f}: shared/ holds only ${sharedFolders.map((s) => s + "/").join(", ")}; a new kind of shared code needs a place in ${doc} first.`);
  }
}
for (const feature of features) {
  if (!["index.ts", "index.tsx"].some((n) => files.includes(`${feature}/${n}`))) {
    errors.push(`${feature}/: a feature needs an index.ts, its only public surface.`);
  }
}

for (const file of files) {
  if (!/\.(ts|tsx|mts|css)$/.test(file)) continue;
  const text = readFileSync(join(src, file), "utf8");
  for (const spec of specifiers(file, text)) {
    if (spec.startsWith("/")) {
      errors.push(`${file} imports "${spec}": use a relative import, so the rules can follow it.`);
      continue;
    }
    if (!spec.startsWith("./") && !spec.startsWith("../")) continue; // a package
    const resolved = resolveImport(file, spec);
    if (!resolved) {
      errors.push(`${file} imports "${spec}", which is no file: fix the path.`);
      continue;
    }
    if (resolved.outside) continue;
    const target = resolved.path;
    const from = file.split("/")[0];
    const to = target.split("/")[0];
    const fromFeature = featureOf(file);
    const toFeature = featureOf(target);

    if (from === "shared" && (to === "features" || to === "app")) {
      errors.push(`${file} imports ${target}: shared/ never imports ${to}/.`);
    } else if (from === "shared" && isLegacy(target)) {
      errors.push(`${file} imports ${target}: shared/ never imports the legacy layout; move ${target} first (see the move map).`);
    }
    if (fromFeature && to === "app") {
      errors.push(`${file} imports ${target}: features never import app/; app/ composes features.`);
    }
    if (toFeature && toFeature !== fromFeature && !(dirname(target) === toFeature && isIndex(target))) {
      errors.push(`${file} imports ${target}: import ${toFeature} only through ${toFeature}/index.ts.`);
    }
    if ((from === "features" || from === "app") && isLegacy(target)) {
      found.add(`legacy ${file} -> ${target}`);
    } else if (isLegacy(file) && isLegacy(target) && target.includes("/") && from !== to && !(dirname(target) === to && isIndex(target))) {
      found.add(`entry ${file} -> ${target}`);
    }
  }
}

const baselineText = existsSync(baselineFile) ? readFileSync(baselineFile, "utf8") : "";
const baseline = new Set(
  baselineText
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith("#")),
);

if (write) {
  writeFileSync(baselineFile, `${baselineHeader}\n${[...found].sort().join("\n")}\n`);
  console.log(`Wrote ${found.size} line(s) to the baseline. Commit it with the reason.`);
}
const added = write ? [] : [...found].filter((v) => !baseline.has(v)).sort();
const stale = write ? [] : [...baseline].filter((v) => !found.has(v)).sort();

let failed = false;
if (errors.length > 0) {
  failed = true;
  console.error(`Import rules broken (${doc}, Web):`);
  for (const e of errors) console.error(`  ${e}`);
}
if (added.length > 0) {
  failed = true;
  console.error(`New violations of the legacy layout (${doc}, Web). Fix them:`);
  for (const v of added) console.error(`  ${v}`);
  console.error(
    "  root:   nothing new goes at the top of web/src; use app/, features/<name>/ or shared/.\n" +
      "  file:   new files go under app/, features/<name>/ or shared/, not into a legacy folder.\n" +
      "  entry:  import another folder through its index file, or move the code where it belongs.\n" +
      "  legacy: features/ and app/ import shared/ and feature index files; move the legacy code first.\n" +
      `  A baseline line may be added only as "Changing the baseline or a budget" in ${doc} allows.`,
  );
}
if (stale.length > 0) {
  if (prune) {
    const kept = baselineText
      .split("\n")
      .filter((l) => !stale.includes(l.trim()))
      .join("\n");
    writeFileSync(baselineFile, kept);
    console.log(`Removed ${stale.length} baseline line(s) that no longer occur.`);
  } else {
    failed = true;
    console.error("These baseline lines no longer occur. Delete them from web/scripts/import-baseline.txt");
    console.error("(pnpm check --prune does it):");
    for (const v of stale) console.error(`  ${v}`);
  }
}
if (failed) process.exit(1);
console.log(`Imports OK: ${files.length} files, ${found.size} baselined legacy violation(s) left.`);
