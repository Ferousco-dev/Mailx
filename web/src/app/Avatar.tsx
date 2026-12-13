import { useState } from "react";

/** The person's picture, or a plain default avatar when there is none (or it fails to load). */
export function Avatar({ name, url, size = 32 }: { name: string; url?: string | null; size?: number }) {
  const [broken, setBroken] = useState<string | null>(null); // the url that failed
  const style = { width: size, height: size };
  // Uploaded pictures are served by MailX itself; links must be https.
  if (url && broken !== url && (url.startsWith("https://") || url.startsWith("/v1/avatars/"))) {
    return <img className="avatar" src={url} alt="" style={style} referrerPolicy="no-referrer" onError={() => setBroken(url)} />;
  }
  return (
    <span className="avatar is-default" style={style} aria-hidden="true" title={name}>
      <svg viewBox="0 0 32 32" width="100%" height="100%" focusable="false">
        <circle cx="16" cy="12.5" r="5.5" />
        <path d="M5.5 28.5c1.4-5.6 5.6-8.6 10.5-8.6s9.1 3 10.5 8.6A15.9 15.9 0 0 1 16 32a15.9 15.9 0 0 1-10.5-3.5z" />
      </svg>
    </span>
  );
}
