// Checks the import rules of docs/ARCHITECTURE.md ("Web") over web/src.
//
// The target layout is app/, features/<name>/ and shared/. Its rules are
// enforced in full for whatever already lives there:
//   - features/<name>/ has an index.ts(x), and code outside the feature
//     imports it only through that file;
//   - features never import app/; shared/ never imports features/ or app/;
//   - features/ holds only feature folders, shared/ only api/, ui/, nav/
//     and lib/.
//
// The legacy layout (everything else) is held by a ratchet. Its violations
// are listed in import-baseline.txt; a violation that is not listed fails,
// and so does a listed one that no longer occurs, so the list only shrinks:
//   - root: an entry at the top of web/src other than app/, features/ and
//     shared/;
//   - entry: a file importing a file in another top-level folder that is not
//     that folder's index file.
//
// Usage: node scripts/check-imports.mjs [--prune]
// --prune deletes the baseline lines that no longer occur. It never adds any.

import { existsSync, readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const src = resolve(here, "../src");
const baselineFile = join(here, "import-baseline.txt");
const doc = "docs/ARCHITECTURE.md";
const prune = process.argv.includes("--prune");

const sharedFolders = ["api", "ui", "nav", "lib"];
const rootEntries = ["app", "features", "shared"];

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

/** The import specifiers of a source or CSS file. */
function specifiers(file, text) {
  if (file.endsWith(".css")) {
    return [...text.matchAll(/@import\s+(?:url\(\s*)?["']([^"']+)["']/g)].map((m) => m[1]);
  }
  // Comments could hold text that looks like an import.
  const code = text.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*\/\/.*$/gm, "");
  const patterns = [
    /\bfrom\s*["']([^"']+)["']/g, // import ... from, export ... from
    /\bimport\s*["']([^"']+)["']/g, // side effects only
    /\bimport\s*\(\s*["']([^"']+)["']\s*\)/g, // dynamic
  ];
  return patterns.flatMap((re) => [...code.matchAll(re)].map((m) => m[1]));
}

const exts = ["", ".ts", ".tsx", ".d.ts", ".css", "/index.ts", "/index.tsx", "/index.css"];

/** The file a relative specifier names, relative to src; null when it is not in src. */
function resolveImport(fromFile, spec) {
  const base = join(src, dirname(fromFile), spec.split("?")[0]);
  for (const ext of exts) {
    const full = base + ext;
    if (existsSync(full) && statSync(full).isFile()) {
      const rel = relative(src, full).split("\\").join("/");
      return rel.startsWith("..") ? null : rel;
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
    if (!spec.startsWith("./") && !spec.startsWith("../")) continue;
    const target = resolveImport(file, spec);
    if (!target) continue;
    const from = file.split("/")[0];
    const to = target.split("/")[0];
    const fromFeature = featureOf(file);
    const toFeature = featureOf(target);

    if (from === "shared" && (to === "features" || to === "app")) {
      errors.push(`${file} imports ${target}: shared/ never imports ${to}/.`);
    }
    if (fromFeature && to === "app") {
      errors.push(`${file} imports ${target}: features never import app/; app/ composes features.`);
    }
    if (toFeature && toFeature !== fromFeature && !(dirname(target) === toFeature && isIndex(target))) {
      errors.push(`${file} imports ${target}: import ${toFeature} only through ${toFeature}/index.ts.`);
    }
    // Legacy folders: another folder is reached only through its index file.
    const legacyFolder = target.includes("/") && !rootEntries.includes(to);
    if (legacyFolder && from !== to && !(dirname(target) === to && isIndex(target))) {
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
const added = [...found].filter((v) => !baseline.has(v)).sort();
const stale = [...baseline].filter((v) => !found.has(v)).sort();

let failed = false;
if (errors.length > 0) {
  failed = true;
  console.error(`Import rules broken (${doc}, Web):`);
  for (const e of errors) console.error(`  ${e}`);
}
if (added.length > 0) {
  failed = true;
  console.error(`New violations of the legacy layout (${doc}, Web). Fix them; the baseline only shrinks:`);
  for (const v of added) console.error(`  ${v}`);
  console.error(
    "  root: nothing new goes at the top of web/src; put it under app/, features/<name>/ or shared/.\n" +
      "  entry: import another folder through its index file, or move the code where it belongs (see the move map).",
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
    console.error("(node scripts/check-imports.mjs --prune does it):");
    for (const v of stale) console.error(`  ${v}`);
  }
}
if (failed) process.exit(1);
console.log(`Imports OK: ${files.length} files, ${found.size} baselined legacy violation(s) left.`);
