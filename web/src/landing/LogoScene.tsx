import type { ReactNode } from "react";

/**
 * The MailX logo drawn as a lifelike object for the landing page: a paper
 * envelope with real thickness, a painted rocket with glass windows, and
 * soft white smoke that spreads out and fades into the page.
 *
 * "ready": the rocket rising out of the envelope on a column of smoke. Static.
 * "launched": the rocket has gone; an open envelope and a fading trail stay.
 *
 * Same shapes as components/LogoMark.tsx, in the same coordinates.
 */

export const BACK = "M580,500 C580,472 602,450 630,450 H797 C812,340 862,262 922,262 C982,262 1032,340 1047,450 H1233 C1261,450 1283,472 1283,500 V546 L947,651 C931,656 913,656 897,651 L580,556 Z";
export const FRONT = "M580,606 C580,590 592,580 607,585 L906,669 C916,672 928,672 938,669 L1256,582 C1271,578 1283,588 1283,604 V835 C1283,863 1261,885 1233,885 H630 C602,885 580,863 580,835 Z";
const ROCKET = "M922,306 C876,312 843,400 837,522 C814,538 796,563 793,600 C842,584 1002,584 1051,600 C1048,563 1030,538 1007,522 C1001,400 968,312 922,306 Z";
const BODY = "M922,306 C876,312 843,400 837,522 L837,588 C870,583 974,583 1007,588 L1007,522 C1001,400 968,312 922,306 Z";
const FIN_L = "M837,522 C814,538 796,563 793,600 C806,595 822,591 840,588 Z";
const FIN_R = "M1007,522 C1030,538 1048,563 1051,600 C1038,595 1022,591 1004,588 Z";
const NOZZLE = "M881,586 H963 L952,608 H892 Z";

// Smoke puffs: [x, y, radius, delay in ms]. Big and low at the base, spreading
// past the envelope on both sides, so the bottom of the hero is soft cloud.
const PUFFS: [number, number, number, number][] = [
  [922, 780, 70, 380],
  [870, 840, 86, 460], [980, 836, 92, 480],
  [800, 900, 104, 560], [1052, 896, 110, 580],
  [700, 950, 120, 660], [1160, 940, 126, 680],
  [600, 990, 130, 760], [1265, 985, 132, 780],
  [500, 1020, 140, 860], [1375, 1015, 140, 880],
  [930, 960, 150, 620], [400, 1050, 150, 940], [1470, 1045, 150, 960],
];

// The smoke trail the rocket left, for the launched scene.
const WISP = "M922,300 C924,230 950,170 1000,128 C1046,90 1100,70 1160,64";

type Layer = (url: (name: string) => string, u: (name: string) => string) => ReactNode;

export default function LogoScene({
  variant = "ready",
  id,
  viewBox,
  className,
  decorative = false,
  behind,
  extra,
}: {
  variant?: "ready" | "launched" | "mark";
  id: string;
  /** Frame override, in the logo's own coordinates. */
  viewBox?: string;
  className?: string;
  /** Hidden from screen readers when the text next to it says it all. */
  decorative?: boolean;
  /** Drawn under the envelope / over everything, with this scene's gradients. */
  behind?: Layer;
  extra?: Layer;
}) {
  const u = (name: string) => `${id}-${name}`;
  const url = (name: string) => `url(#${u(name)})`;
  const ready = variant === "ready";
  // "mark": the logo itself, rocket in the envelope with a short plume, no clouds.
  const mark = variant === "mark";
  const rocket = ready || mark;
  return (
    <svg
      className={`logo-scene is-${variant}${className ? ` ${className}` : ""}`}
      viewBox={viewBox ?? (ready ? "450 236 944 760" : mark ? "560 250 744 660" : "430 40 1000 900")}
      preserveAspectRatio={ready && !viewBox ? "xMidYMin slice" : "xMidYMid meet"}
      {...(decorative
        ? { "aria-hidden": true, focusable: "false" }
        : { role: "img", "aria-label": rocket ? "The MailX logo: a rocket rising out of an envelope" : "An open envelope with a smoke trail where the rocket left" })}
    >
      <defs>
        <linearGradient id={u("back")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#e9e9e6" />
          <stop offset="1" stopColor="#c3c3bf" />
        </linearGradient>
        <linearGradient id={u("front")} x1="0" y1="0" x2=".35" y2="1">
          <stop offset="0" stopColor="#ffffff" />
          <stop offset=".6" stopColor="#f3f3f0" />
          <stop offset="1" stopColor="#e2e2de" />
        </linearGradient>
        <linearGradient id={u("paint")} x1="0" y1="0" x2="1" y2="0">
          <stop offset="0" stopColor="#08080a" />
          <stop offset=".16" stopColor="#2b2b30" />
          <stop offset=".3" stopColor="#55555c" />
          <stop offset=".44" stopColor="#222226" />
          <stop offset=".8" stopColor="#0a0a0c" />
          <stop offset=".93" stopColor="#1d1e22" />
          <stop offset="1" stopColor="#060607" />
        </linearGradient>
        <linearGradient id={u("fin")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#2a2a2f" />
          <stop offset="1" stopColor="#08080a" />
        </linearGradient>
        <radialGradient id={u("glass")} cx=".38" cy=".34" r=".75">
          <stop offset="0" stopColor="#c9d0d6" />
          <stop offset=".5" stopColor="#5d666f" />
          <stop offset="1" stopColor="#171b20" />
        </radialGradient>
        <linearGradient id={u("plume")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#ffffff" />
          <stop offset=".5" stopColor="#f7f7f5" />
          <stop offset="1" stopColor="#ececea" />
        </linearGradient>
        <radialGradient id={u("puff")} cx=".42" cy=".36" r=".7">
          <stop offset="0" stopColor="#ffffff" />
          <stop offset=".55" stopColor="#fbfbfa" />
          <stop offset="1" stopColor="#e3e3e0" />
        </radialGradient>
        <linearGradient id={u("fade")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#ffffff" stopOpacity="0" />
          <stop offset="1" stopColor="#ffffff" />
        </linearGradient>
        <filter id={u("soft")} x="-30%" y="-30%" width="160%" height="160%">
          <feGaussianBlur stdDeviation="2.2" />
        </filter>
        <filter id={u("haze")} x="-40%" y="-40%" width="180%" height="180%">
          <feGaussianBlur stdDeviation="18" />
        </filter>
        <filter id={u("shadow")} x="-20%" y="-20%" width="140%" height="160%">
          <feDropShadow dx="0" dy="26" stdDeviation="26" floodColor="#0b0b0c" floodOpacity=".16" />
        </filter>
        <clipPath id={u("hull")}>
          <path d={BODY} />
        </clipPath>
        <linearGradient id={u("shade")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#000" stopOpacity="0" />
          <stop offset=".75" stopColor="#000" stopOpacity="0" />
          <stop offset="1" stopColor="#000" stopOpacity=".45" />
        </linearGradient>
        <linearGradient id={u("finL")} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#3a3a40" />
          <stop offset=".6" stopColor="#141417" />
          <stop offset="1" stopColor="#060607" />
        </linearGradient>
        <linearGradient id={u("finR")} x1="1" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#1c1c20" />
          <stop offset="1" stopColor="#040405" />
        </linearGradient>
        <linearGradient id={u("metal")} x1="0" y1="0" x2="1" y2="0">
          <stop offset="0" stopColor="#2a2a2e" />
          <stop offset=".3" stopColor="#8c8d92" />
          <stop offset=".5" stopColor="#4a4b50" />
          <stop offset="1" stopColor="#141416" />
        </linearGradient>
        <linearGradient id={u("ring")} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#d9dbde" />
          <stop offset=".45" stopColor="#6d6f74" />
          <stop offset="1" stopColor="#1e1f22" />
        </linearGradient>
        <filter id={u("blur")} x="-30%" y="-30%" width="160%" height="160%">
          <feGaussianBlur stdDeviation="8" />
        </filter>
        <linearGradient id={u("pocket")} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#9d9d99" stopOpacity=".55" />
          <stop offset=".55" stopColor="#b3b3af" stopOpacity=".25" />
          <stop offset="1" stopColor="#c3c3bf" stopOpacity="0" />
        </linearGradient>
        <linearGradient id={u("wisp")} gradientUnits="userSpaceOnUse" x1="922" y1="300" x2="1160" y2="64">
          <stop offset="0" stopColor="#ffffff" stopOpacity="1" />
          <stop offset=".55" stopColor="#f4f4f2" stopOpacity=".7" />
          <stop offset="1" stopColor="#ececea" stopOpacity="0" />
        </linearGradient>
        <linearGradient id={u("wispShade")} gradientUnits="userSpaceOnUse" x1="922" y1="300" x2="1160" y2="64">
          <stop offset="0" stopColor="#b9b9b5" stopOpacity=".7" />
          <stop offset=".7" stopColor="#c9c9c5" stopOpacity=".35" />
          <stop offset="1" stopColor="#d5d5d1" stopOpacity="0" />
        </linearGradient>
        <clipPath id={u("flap")}>
          <path d={FRONT} />
        </clipPath>
      </defs>

      {behind?.(url, u)}

      {/* the envelope: a thick back with the arch, lit from above */}
      <g filter={url("shadow")}>
        <path d={BACK} fill={url("back")} />
        <path d={BACK} fill="none" stroke="#ffffff" strokeOpacity=".55" strokeWidth="2" />
      </g>

      {rocket ? (
        <g className="ls-rocket">
          {/* soft contact shadow on the envelope back */}
          <path d={ROCKET} fill="#000" opacity=".22" transform="translate(12 16)" filter={url("soft")} />
          {/* fins: lit on the leading edge, darker toward the body */}
          <path d={FIN_L} fill={url("finL")} />
          <path d={FIN_R} fill={url("finR")} />
          <path d="M837,524 C816,540 799,563 795,596" fill="none" stroke="#fff" strokeOpacity=".35" strokeWidth="2.5" strokeLinecap="round" />
          <path d="M1007,524 C1028,540 1045,563 1049,596" fill="none" stroke="#fff" strokeOpacity=".12" strokeWidth="2" strokeLinecap="round" />
          {/* body: a cylinder, lit from the upper left, with a rim light on the right */}
          <path d={BODY} fill={url("paint")} />
          <g clipPath={url("hull")}>
            <path d={BODY} fill={url("shade")} />
            {/* panel seams: a dark groove with a lit lip under it */}
            {[352, 498].map((y) => (
              <g key={y}>
                <rect x="830" y={y} width="185" height="2.5" fill="#000" opacity=".55" />
                <rect x="830" y={y + 2.5} width="185" height="1.5" fill="#fff" opacity=".14" />
              </g>
            ))}
            {/* long specular streak and a softer bounce on the right */}
            <path d="M884,330 C864,380 853,450 851,586" fill="none" stroke="#fff" strokeOpacity=".55" strokeWidth="9" strokeLinecap="round" filter={url("soft")} />
            <path d="M888,336 C871,382 861,450 859,586" fill="none" stroke="#fff" strokeOpacity=".7" strokeWidth="2" strokeLinecap="round" />
            <path d="M972,350 C988,400 995,470 996,586" fill="none" stroke="#c9ccd1" strokeOpacity=".22" strokeWidth="6" strokeLinecap="round" filter={url("soft")} />
            {/* the nose catches the most light */}
            <ellipse cx="904" cy="326" rx="12" ry="20" fill="#fff" opacity=".35" filter={url("soft")} />
          </g>
          {/* nozzle: brushed metal with a dark throat */}
          <path d={NOZZLE} fill={url("metal")} />
          <path d="M881,586 H963" stroke="#000" strokeOpacity=".5" strokeWidth="2" />
          <ellipse cx="922" cy="607" rx="30" ry="3" fill="#050506" />
          {/* windows: a machined metal ring, glass with a reflection */}
          {[
            [922, 392, 20],
            [922, 452, 16],
          ].map(([cx, cy, r]) => (
            <g key={cy}>
              <circle cx={cx + 1.5} cy={cy + 2.5} r={r + 6} fill="#000" opacity=".45" filter={url("soft")} />
              <circle cx={cx} cy={cy} r={r + 5} fill={url("ring")} />
              <circle cx={cx} cy={cy} r={r + 1} fill="#0d0e10" />
              <circle cx={cx} cy={cy} r={r} fill={url("glass")} />
              <path d={`M${cx - r * 0.72},${cy - r * 0.05} A${r * 0.74},${r * 0.74} 0 0 1 ${cx + r * 0.15},${cy - r * 0.72}`} fill="none" stroke="#fff" strokeOpacity=".85" strokeWidth={r * 0.16} strokeLinecap="round" />
              <circle cx={cx + r * 0.42} cy={cy + r * 0.4} r={r * 0.12} fill="#fff" opacity=".5" />
            </g>
          ))}
        </g>
      ) : (
        /* the empty slot, darker where the rocket used to sit */
        <g>
          <path d="M922,292 C874,300 846,390 840,560 H1004 C998,390 970,300 922,292 Z" fill={url("pocket")} />
          <path d="M880,330 C902,302 942,302 964,330" fill="none" stroke="#0b0b0c" strokeOpacity=".12" strokeWidth="10" filter={url("blur")} />
        </g>
      )}

      {/* the front of the envelope: paper, with a shadow under the fold */}
      <path d={FRONT} fill={url("front")} />
      <g clipPath={url("flap")}>
        <path d="M580,598 L922,700 L1283,598" fill="none" stroke="#0b0b0c" strokeOpacity=".13" strokeWidth="30" filter={url("blur")} />
          <path d="M580,592 L922,693 L1283,592" fill="none" stroke="#0b0b0c" strokeOpacity=".08" strokeWidth="6" filter={url("soft")} />
      </g>
      <path d={FRONT} fill="none" stroke="#ffffff" strokeOpacity=".8" strokeWidth="2" />

      {mark && (
        <path d="M906,612 C914,606 930,606 938,612 C944,660 958,700 980,734 L864,734 C886,700 900,660 906,612 Z" fill={url("plume")} opacity=".9" />
      )}

      {ready && (
        <>
          {/* exhaust: a soft white column from the nozzle into the clouds */}
          <g className="ls-plume">
            <path d="M904,610 C914,604 930,604 940,610 C950,690 978,744 1020,790 L824,790 C866,744 894,690 904,610 Z" fill="#d9d9d6" opacity=".5" filter={url("haze")} />
            <path d="M906,612 C914,606 930,606 938,612 C946,688 970,740 1006,784 L838,784 C874,740 898,688 906,612 Z" fill={url("plume")} />
          </g>
          <g className="ls-smoke">
            {PUFFS.map(([cx, cy, r, d], i) => (
              <g key={i} className="ls-puff" style={{ animationDelay: `${d}ms` }}>
                <circle cx={cx + 6} cy={cy + 10} r={r} fill="#cfcfcb" opacity=".45" filter={url("haze")} />
                <circle cx={cx} cy={cy} r={r} fill={url("puff")} />
              </g>
            ))}
          </g>
          <rect x="330" y="930" width="1200" height="90" fill={url("fade")} />
        </>
      )}

      {variant === "launched" && (
        <g className="ls-trail">
          <path d={WISP} fill="none" stroke={url("wispShade")} strokeWidth="58" strokeLinecap="round" transform="translate(6 10)" filter={url("haze")} />
          <path d={WISP} fill="none" stroke={url("wisp")} strokeWidth="70" strokeLinecap="round" opacity=".45" filter={url("haze")} />
          <path d={WISP} fill="none" stroke={url("wisp")} strokeWidth="34" strokeLinecap="round" opacity=".85" filter={url("blur")} />
          <path d={WISP} fill="none" stroke={url("wisp")} strokeWidth="12" strokeLinecap="round" filter={url("soft")} />
        </g>
      )}

      {extra?.(url, u)}
    </svg>
  );
}
