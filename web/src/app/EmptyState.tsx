import type { ReactNode } from "react";

type Art = "emails" | "domains" | "keys";

/** Small hand-drawn pictures for empty pages, in the logo's black and grey. */
function EmptyArt({ art }: { art: Art }) {
  return (
    <svg className="empty-art" viewBox="0 0 160 120" width="160" height="120" aria-hidden="true" focusable="false">
      <ellipse cx="80" cy="106" rx="46" ry="6" className="ea-shadow" />
      {art === "emails" && (
        <>
          {/* an envelope with a rocket lifting off it, like the logo */}
          <path className="ea-ink" d="M80 6c-9 4-14 17-14 31v9h28v-9c0-14-5-27-14-31z" />
          <circle cx="80" cy="24" r="4" className="ea-paper" />
          <path className="ea-ink" d="M66 38l-8 9v6l8-4zM94 38l8 9v6l-8-4z" />
          <path className="ea-line" d="M74 56v6M80 56v10M86 56v6" />
          <rect x="34" y="50" width="92" height="50" rx="12" className="ea-paper ea-stroke" />
          <path className="ea-soft" d="M36 56l44 26 44-26v-0a10 10 0 0 0-10-4H46a10 10 0 0 0-10 4z" />
          <path className="ea-line" d="M38 56l42 25 42-25" />
          <circle cx="24" cy="34" r="3" className="ea-soft" />
          <circle cx="136" cy="26" r="4" className="ea-soft" />
          <path className="ea-line ea-thin" d="M132 48h10M137 43v10" />
        </>
      )}
      {art === "domains" && (
        <>
          {/* a globe with a flag planted on it */}
          <circle cx="76" cy="62" r="36" className="ea-paper ea-stroke" />
          <path className="ea-soft" d="M50 50c8 2 12 8 10 14s4 10 10 10 8 6 6 14c-14-2-30-14-30-30 0-3 2-6 4-8zM88 32c6 4 4 10 10 12s8 6 8 12c-6 0-10-4-14-2s-8-2-8-8 0-10 4-14z" />
          <ellipse cx="76" cy="62" rx="15" ry="36" className="ea-line" />
          <path className="ea-line" d="M40 62h72M45 44h62M45 80h62" />
          <path className="ea-line" d="M104 34V8" />
          <path className="ea-ink" d="M104 8h24l-6 7 6 7h-24z" />
          <circle cx="104" cy="34" r="3" className="ea-ink" />
          <circle cx="26" cy="30" r="3" className="ea-soft" />
          <path className="ea-line ea-thin" d="M134 56h10M139 51v10" />
        </>
      )}
      {art === "keys" && (
        <>
          {/* a key on a ring with a tag */}
          <circle cx="50" cy="58" r="22" className="ea-paper ea-stroke" />
          <circle cx="50" cy="58" r="8" className="ea-soft ea-stroke" />
          <path className="ea-paper ea-stroke" d="M71 52h58a4 4 0 0 1 4 4v4a4 4 0 0 1-4 4h-6v12h-12V64h-8v8H91v-8H71z" />
          <path className="ea-line" d="M32 40l-8-12" />
          <rect x="8" y="10" width="26" height="20" rx="5" transform="rotate(-18 21 20)" className="ea-ink" />
          <circle cx="15" cy="17" r="2.5" className="ea-paper" />
          <circle cx="140" cy="30" r="4" className="ea-soft" />
          <path className="ea-line ea-thin" d="M100 22h10M105 17v10" />
        </>
      )}
    </svg>
  );
}

/** What a page shows when there's nothing in it yet. */
export default function EmptyState({ art, title, text, action, bare = false }: { art: Art; title: string; text: string; action?: ReactNode; bare?: boolean }) {
  return (
    <div className={`empty-state${bare ? " is-bare" : " card"}`}>
      <EmptyArt art={art} />
      <h2>{title}</h2>
      <p>{text}</p>
      {action}
    </div>
  );
}
