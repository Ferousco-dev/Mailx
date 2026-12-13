// After `vite build`, write the public pages as real HTML and the files AI
// tools and search engines look for. Run by `npm run build`.
//
//   dist/<page>/index.html   the page's content, readable without JavaScript
//   dist/llms.txt            a short map of the docs (llmstxt.org)
//   dist/llms-full.txt       every docs page as Markdown, plus the API endpoints
//   dist/robots.txt          everyone may read everything public
//   dist/sitemap.xml         only when MAILX_SITE_URL is set (needs full URLs)
//
// MAILX_SITE_URL is the public site address, e.g. https://example.com.
import { mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const dist = join(root, "dist");
const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
const site = (process.env.MAILX_SITE_URL || "").replace(/\/$/, "");
if (site && !/^https?:\/\//.test(site)) throw new Error("MAILX_SITE_URL must start with http:// or https://");

if (!site) console.warn("prerender: MAILX_SITE_URL is not set, so install commands show a placeholder and there is no sitemap. Set it for production builds.");
const SITE_TOKEN = "__MAILX_SITE__";
const siteText = site || "https://<your MailX site>";

const { render } = await import(pathToFileURL(join(root, ".ssr", "prerender.js")).href);
const pages = render().map((p) => ({ ...p, html: p.html.replaceAll(SITE_TOKEN, esc(siteText)) }));
const shell = await readFile(join(dist, "index.html"), "utf8");

const url = (path) => (site ? site + path : path);

for (const p of pages) {
  let head = `<title>${esc(p.title)}</title>\n    <meta name="description" content="${esc(p.description)}" />`;
  if (site) head += `\n    <link rel="canonical" href="${esc(site + p.path)}" />`;
  head += `\n    <link rel="alternate" type="text/plain" href="/llms.txt" title="Docs for AI tools" />`;
  // Link previews (chat apps, social sites). Image URLs must be absolute, so the
  // image and page URL only go in when MAILX_SITE_URL is set.
  head += `\n    <meta property="og:type" content="website" />\n    <meta property="og:site_name" content="MailX" />`;
  head += `\n    <meta property="og:title" content="${esc(p.title)}" />\n    <meta property="og:description" content="${esc(p.description)}" />`;
  head += `\n    <meta name="twitter:card" content="summary_large_image" />`;
  if (site) {
    head += `\n    <meta property="og:url" content="${esc(site + p.path)}" />`;
    head += `\n    <meta property="og:image" content="${esc(site)}/og.png" />\n    <meta property="og:image:width" content="1200" />\n    <meta property="og:image:height" content="630" />`;
    head += `\n    <meta property="og:image:alt" content="MailX: We deliver your email. Then we forget it." />\n    <meta name="twitter:image" content="${esc(site)}/og.png" />`;
  }
  const html = shell
    .replace(/<title>[^<]*<\/title>/, head)
    .replace('<div id="root"></div>', `<div id="root">${p.html}</div>`);
  if (!html.includes(p.html)) throw new Error(`could not place ${p.path} into index.html`);
  const out = p.path === "/" ? join(dist, "index.html") : join(dist, p.path.slice(1), "index.html");
  await mkdir(dirname(out), { recursive: true });
  await writeFile(out, html);
}

// ---- Markdown for llms-full.txt, from the rendered docs article ----
const decode = (s) =>
  s.replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&#x27;|&#39;/g, "'").replace(/&amp;/g, "&");
function toMarkdown(html) {
  const article = html.match(/<article[^>]*>([\s\S]*?)<\/article>/)?.[1] ?? "";
  return decode(
    article
      .replace(/<!-- -->/g, "")
      .replace(/<button[\s\S]*?<\/button>/g, "")
      .replace(/<p class="lp-code-label">([\s\S]*?)<\/p>/g, "\n$1:\n")
      .replace(/<pre><code>([\s\S]*?)<\/code><\/pre>/g, (_, c) => "\n```\n" + c + "\n```\n")
      .replace(/<h1[^>]*>([\s\S]*?)<\/h1>/g, "\n# $1\n")
      .replace(/<h2[^>]*>([\s\S]*?)<\/h2>/g, "\n## $1\n")
      .replace(/<h3[^>]*>([\s\S]*?)<\/h3>/g, "\n### $1\n")
      .replace(/<tr><th[^>]*>([\s\S]*?)<\/th><td>([\s\S]*?)<\/td><\/tr>/g, "- $1: $2\n")
      .replace(/<li>([\s\S]*?)<\/li>/g, "- $1\n")
      .replace(/<b>([\s\S]*?)<\/b>/g, "**$1**")
      .replace(/<code>([\s\S]*?)<\/code>/g, "`$1`")
      .replace(/<a [^>]*href="([^"]*)"[^>]*>([\s\S]*?)<\/a>/g, (_, h, t) => `[${t}](${h.startsWith("/") ? url(h) : h})`)
      .replace(/<\/p>/g, "\n\n")
      .replace(/<[^>]+>/g, ""),
  )
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

// ---- The developer API, from the same spec the server serves (tagged operations only) ----
const spec = JSON.parse(await readFile(join(root, "..", "internal", "api", "docs", "openapi.json"), "utf8"));
const byTag = new Map((spec.tags || []).map((t) => [t.name, []]));
for (const [path, item] of Object.entries(spec.paths)) {
  for (const [method, op] of Object.entries(item)) {
    const tag = op?.tags?.[0];
    if (!tag) continue; // untagged = the dashboard's own endpoints, not public
    if (!byTag.has(tag)) byTag.set(tag, []);
    byTag.get(tag).push(`- ${method.toUpperCase()} /v1${path}: ${op.summary || ""}`);
  }
}
const apiList = [...byTag].filter(([, ops]) => ops.length).map(([tag, ops]) => `### ${tag}\n\n${ops.join("\n")}`).join("\n\n");

const docs = pages.filter((p) => p.path.startsWith("/guide"));
const llms = `# MailX

> MailX sends email for your app through an HTTP API, SMTP or the mailx CLI. It delivers each email, then deletes it and keeps a short receipt. Open source (MIT).

## Docs

${docs.map((p) => `- [${p.title.replace(" · MailX docs", "")}](${url(p.path)}): ${p.description}`).join("\n")}

## API

- [API reference](${url("/docs")}): every developer endpoint, with fields and examples
- [OpenAPI file](${url("/openapi.json")}): the same, as OpenAPI 3

## Optional

- [Everything in one file](${url("/llms-full.txt")})
- [Privacy](${url("/privacy")})
- [Terms](${url("/terms")})
- [Source code](https://github.com/Ferousco-dev/Mailx)
`;

const full = `# MailX docs

> Every MailX docs page as Markdown, then the list of API endpoints. Full request and response fields: ${url("/openapi.json")}

${docs.map((p) => toMarkdown(p.html)).join("\n\n---\n\n")}

---

# API endpoints

Base path \`/v1\` on your MailX server. Every request needs \`Authorization: Bearer <API key>\`.

${apiList}
`;

await writeFile(join(dist, "llms.txt"), llms);
await writeFile(join(dist, "llms-full.txt"), full);
await writeFile(join(dist, "robots.txt"), `User-agent: *\nAllow: /\n${site ? `\nSitemap: ${site}/sitemap.xml\n` : ""}`);
if (site) {
  const urls = [...pages.map((p) => p.path), "/docs"].map((p) => `  <url><loc>${esc(site + p)}</loc></url>`).join("\n");
  await writeFile(join(dist, "sitemap.xml"), `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${urls}\n</urlset>\n`);
}
await rm(join(root, ".ssr"), { recursive: true, force: true });
console.log(`prerendered ${pages.length} pages, llms.txt, llms-full.txt, robots.txt${site ? ", sitemap.xml" : " (no sitemap: MAILX_SITE_URL not set)"}`);
