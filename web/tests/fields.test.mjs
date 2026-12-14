import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

// Every text field must use a class the stylesheets define. A field with a
// missing class renders as a raw browser box (grey border, blue focus), which
// has happened twice: the Emails tag filter and the Delete account form.
const SRC = new URL("../src/", import.meta.url).pathname;

function files(dir, ext) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? files(join(dir, e.name), ext) : e.name.endsWith(ext) ? [join(dir, e.name)] : [],
  );
}

const css = files(join(SRC, "styles"), ".css").map((f) => readFileSync(f, "utf8")).join("\n");
const defined = (cls) => new RegExp(`\\.${cls.replace(/-/g, "\\-")}(?![\\w-])`).test(css);

test("every input, textarea and select uses a defined style", () => {
  const missing = [];
  for (const f of files(SRC, ".tsx")) {
    const src = readFileSync(f, "utf8");
    // Each field tag up to its end, so props on following lines count.
    for (const m of src.matchAll(/<(input|textarea|select)\b([\s\S]*?)\/?(?<!=)>/g)) {
      const attrs = m[2];
      if (/type="(checkbox|radio|file|hidden)"/.test(attrs)) continue;
      // className="a b", or className={`a${...}`}: check the fixed class names.
      const cls = attrs.match(/className="([^"]+)"/)?.[1] ?? attrs.match(/className=\{`([^`$]*)/)?.[1]?.trim();
      if (!cls) {
        missing.push(`${f.replace(SRC, "")}: <${m[1]}> has no class`);
        continue;
      }
      for (const c of cls.split(/\s+/)) if (!defined(c)) missing.push(`${f.replace(SRC, "")}: .${c} is not in any stylesheet`);
    }
  }
  assert.deepEqual(missing, []);
});
