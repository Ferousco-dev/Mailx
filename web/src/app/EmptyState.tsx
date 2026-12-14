import type { ReactNode } from "react";
import LogoScene, { BACK, FRONT } from "../landing/LogoScene";

type Art = "emails" | "domains" | "keys" | "webhooks" | "topics";

/**
 * Empty-page pictures built from the lifelike MailX logo (landing/LogoScene):
 * the same paper envelope and painted rocket, plus one object per page drawn
 * in the same materials. Still pictures; nothing moves.
 */
function EmptyArt({ art }: { art: Art }) {
  const id = `ea-${art}`;
  const common = { id, decorative: true, className: "empty-art" } as const;
  switch (art) {
    case "emails":
      // Nothing sent yet: the rocket waits in the envelope.
      return <LogoScene {...common} variant="mark" viewBox="430 200 1000 750" />;
    case "domains":
      // A dotted path from the rocket to the world: where your mail goes from.
      return <LogoScene {...common} variant="mark" viewBox="480 60 1100 825" extra={(url, u) => <><Path /><Globe url={url} u={u} /></>} />;
    case "webhooks":
      // A dotted path from the rocket to your server, which lights up.
      return <LogoScene {...common} variant="mark" viewBox="480 60 1100 825" extra={(url, u) => <><Path /><Server url={url} u={u} /></>} />;
    case "keys":
      // The logo with a metal key lying in front of it.
      return <LogoScene {...common} variant="mark" viewBox="480 200 1080 810" extra={(url, u) => <Key url={url} u={u} />} />;
    case "topics":
      // Two kinds of email: a second envelope behind the first.
      return <LogoScene {...common} variant="mark" viewBox="480 120 1080 810" behind={(url) => <SecondEnvelope url={url} />} />;
  }
}

/** The route from the rocket's nose to the object, as soft dots. */
function Path() {
  return <path d="M985,300 C1050,190 1150,160 1225,200" fill="none" stroke="#0b0b0c" strokeOpacity=".3" strokeWidth="10" strokeLinecap="round" strokeDasharray="1 26" />;
}

type Draw = { url: (name: string) => string; u: (name: string) => string };

function Globe({ url, u }: Draw) {
  return (
    <g>
      <defs>
        <radialGradient id={u("globe")} cx=".36" cy=".3" r=".8">
          <stop offset="0" stopColor="#ffffff" />
          <stop offset=".6" stopColor="#ecece9" />
          <stop offset="1" stopColor="#c7c7c3" />
        </radialGradient>
        <clipPath id={u("globeClip")}><circle cx="1350" cy="240" r="120" /></clipPath>
      </defs>
      <g filter={url("shadow")}><circle cx="1350" cy="240" r="120" fill={url("globe")} /></g>
      <g clipPath={url("globeClip")} fill="none" stroke="#0b0b0c" strokeOpacity=".24" strokeWidth="5">
        <ellipse cx="1350" cy="240" rx="52" ry="120" />
        <path d="M1350,120 V360 M1230,240 H1470 M1240,185 H1460 M1240,295 H1460" />
      </g>
      <circle cx="1350" cy="240" r="120" fill="none" stroke="#fff" strokeOpacity=".8" strokeWidth="3" />
      <ellipse cx="1310" cy="188" rx="28" ry="18" fill="#fff" opacity=".75" filter={url("soft")} />
    </g>
  );
}

function Server({ url, u }: Draw) {
  return (
    <g>
      <defs>
        <linearGradient id={u("box")} x1="0" y1="0" x2=".3" y2="1">
          <stop offset="0" stopColor="#ffffff" />
          <stop offset=".6" stopColor="#f1f1ee" />
          <stop offset="1" stopColor="#dcdcd8" />
        </linearGradient>
      </defs>
      <g filter={url("shadow")}><rect x="1240" y="130" width="230" height="230" rx="36" fill={url("box")} /></g>
      <rect x="1240" y="130" width="230" height="230" rx="36" fill="none" stroke="#fff" strokeOpacity=".9" strokeWidth="3" />
      {[185, 245, 305].map((y, i) => (
        <g key={y}>
          <rect x="1278" y={y - 11} width="118" height="22" rx="11" fill="#0b0b0c" opacity=".14" />
          <rect x="1278" y={y + 10} width="118" height="2.5" rx="1" fill="#fff" opacity=".8" />
          {i === 0 ? (
            /* the light that says "event received" */
            <>
              <circle cx="1432" cy={y} r="21" fill="#1f9d55" opacity=".35" filter={url("soft")} />
              <circle cx="1432" cy={y} r="13" fill="#1f9d55" />
              <circle cx="1427" cy={y - 5} r="4" fill="#fff" opacity=".8" />
            </>
          ) : (
            <circle cx="1432" cy={y} r="11" fill="#0b0b0c" opacity=".22" />
          )}
        </g>
      ))}
    </g>
  );
}

function Key({ url, u }: Draw) {
  return (
    <g transform="rotate(-14 1250 860)">
      <defs>
        <linearGradient id={u("steel")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#d9dbde" />
          <stop offset=".35" stopColor="#8c8d92" />
          <stop offset=".6" stopColor="#4a4b50" />
          <stop offset="1" stopColor="#1e1f22" />
        </linearGradient>
      </defs>
      <ellipse cx="1260" cy="930" rx="230" ry="26" fill="#0b0b0c" opacity=".16" filter={url("blur")} />
      <path
        fillRule="evenodd"
        fill={url("steel")}
        d="M1090,860 a72,72 0 1 1 144,0 a72,72 0 1 1 -144,0 Z M1132,860 a30,30 0 1 0 60,0 a30,30 0 1 0 -60,0 Z M1226,842 H1490 a10,10 0 0 1 10,10 V870 a10,10 0 0 1 -10,10 H1470 V920 H1440 V880 H1420 V906 H1390 V880 H1226 Z"
      />
      <circle cx="1162" cy="860" r="72" fill="none" stroke="#fff" strokeOpacity=".55" strokeWidth="3" />
      <path d="M1240,848 H1488" stroke="#fff" strokeOpacity=".6" strokeWidth="4" strokeLinecap="round" />
    </g>
  );
}

function SecondEnvelope({ url }: { url: (name: string) => string }) {
  // The same envelope, smaller, set back and to the right.
  return (
    <g transform="translate(1235 380) scale(.62) translate(-931 -573)" opacity=".95">
      <g filter={url("shadow")}><path d={BACK} fill={url("back")} /></g>
      <path d={FRONT} fill={url("front")} />
      <path d={FRONT} fill="none" stroke="#ffffff" strokeOpacity=".8" strokeWidth="3" />
    </g>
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
