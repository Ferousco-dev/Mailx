import { renderToString } from "react-dom/server";
import Landing from "./landing/Landing";
import { DOC_PAGES, Docs } from "./landing/Docs";
import { Privacy, Terms } from "./landing/Pages";

/**
 * Build-time rendering of the public pages (scripts/prerender.mjs).
 * Each page is written to dist as real HTML, so search engines and AI tools
 * that don't run JavaScript can read it. The app replaces it on load.
 */

export type Page = { path: string; title: string; description: string; html: string };

export function render(): Page[] {
  const pages: Page[] = [
    {
      path: "/",
      title: "MailX: email for developers, delivered then forgotten",
      description: "Send email from your app with an API, SMTP or the mailx CLI. MailX delivers it, then deletes it and keeps a short receipt.",
      html: renderToString(<Landing />),
    },
    ...DOC_PAGES.map((d) => ({
      path: d.path,
      title: `${d.title} · MailX docs`,
      description: d.lead,
      html: renderToString(<Docs path={d.path} />),
    })),
    { path: "/privacy", title: "Privacy policy · MailX", description: "What MailX keeps about you and your email, and for how long.", html: renderToString(<Privacy />) },
    { path: "/terms", title: "Terms of service · MailX", description: "The terms for using MailX.", html: renderToString(<Terms />) },
  ];
  return pages;
}
