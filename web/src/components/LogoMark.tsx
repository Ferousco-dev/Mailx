import { useId } from "react";

/**
 * The MailX mark (owner's design): a rocket launching out of an envelope.
 * The rocket and smoke are cut out of the envelope, so the page shows
 * through on any background. The front of the envelope uses the text
 * colour, so a dark theme turns it light with no change here. Inline SVG,
 * so parts can be animated later. public/logo.svg and favicon.svg match.
 */
export default function LogoMark({ size = 32, className }: { size?: number; className?: string }) {
  const cut = `cut${useId().replace(/[^a-zA-Z0-9]/g, "")}`;
  return (
    <svg className={className ? `logo-mark ${className}` : "logo-mark"} viewBox="570 212 723 723" width={size} height={size} aria-hidden="true" focusable="false">
      <mask id={cut}>
        <rect x="570" y="212" width="723" height="723" fill="#fff" />
        <path d="M922,306 C876,312 843,400 837,522 C814,538 796,563 793,600 C842,584 1002,584 1051,600 C1048,563 1030,538 1007,522 C1001,400 968,312 922,306 Z" />
        <path d="M881,586 H963 L952,606 H892 Z" />
        <path d="M909,626 C912,619 932,619 935,626 C938,688 955,730 985,765 C1030,760 1060,790 1062,822 C1110,815 1150,845 1162,885 L1170,925 H712 L716,885 C728,850 755,833 782,842 C790,790 820,758 858,752 C890,720 906,688 909,626 Z" />
      </mask>
      <g mask={`url(#${cut})`}>
        <path fill="var(--logo-grey, #9a9a9e)" d="M580,500 C580,472 602,450 630,450 H797 C812,340 862,262 922,262 C982,262 1032,340 1047,450 H1233 C1261,450 1283,472 1283,500 V546 L947,651 C931,656 913,656 897,651 L580,556 Z" />
        <path fill="currentColor" d="M580,606 C580,590 592,580 607,585 L906,669 C916,672 928,672 938,669 L1256,582 C1271,578 1283,588 1283,604 V835 C1283,863 1261,885 1233,885 H630 C602,885 580,863 580,835 Z" />
      </g>
      <circle cx="922" cy="385" r="18" fill="var(--logo-grey, #9a9a9e)" />
      <circle cx="922" cy="445" r="15" fill="var(--logo-grey, #9a9a9e)" />
    </svg>
  );
}

/**
 * "MAILX" in the logo's own chunky lettering, drawn as shapes so no font
 * is needed. Uses the text colour, like the envelope front.
 */
export function LogoType({ height = 16, className }: { height?: number; className?: string }) {
  return (
    <svg className={className ? `logo-type ${className}` : "logo-type"} viewBox="-5 -5 465 110" height={height} width={(height * 465) / 110} aria-hidden="true" focusable="false">
      <g fill="currentColor" stroke="currentColor" strokeWidth="9" strokeLinejoin="round" fillRule="evenodd">
        <path d="M0,100 L8,0 H35 L55,45 L75,0 H102 L110,100 H82 L78,45 L60,85 H50 L32,45 L28,100 Z" />
        <path d="M120,100 L155,0 H185 L220,100 H192 L186,80 H154 L148,100 Z M158,63 H182 L170,25 Z" />
        <path d="M230,0 H260 V100 H230 Z" />
        <path d="M270,0 H300 V74 H345 V100 H270 Z" />
        <path d="M355,0 H387 L405,30 L423,0 H455 L421,50 L455,100 H423 L405,70 L387,100 H355 L389,50 Z" />
      </g>
    </svg>
  );
}
