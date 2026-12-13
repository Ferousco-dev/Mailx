import { useEffect, useState, type MouseEvent } from "react";

// A small router: three pages do not need a dependency.

const listeners = new Set<() => void>();
// The public pages are also rendered at build time (src/prerender.tsx), where there is no window.
if (typeof window !== "undefined") window.addEventListener("popstate", () => listeners.forEach((fn) => fn()));

export function navigate(to: string, replace = false) {
  if (replace) history.replaceState(null, "", to);
  else history.pushState(null, "", to);
  listeners.forEach((fn) => fn());
  // The dashboard scrolls inside its panel, the auth pages scroll the window.
  requestAnimationFrame(() => {
    window.scrollTo(0, 0);
    document.querySelector(".panel")?.scrollTo(0, 0);
  });
}

export function useLocation() {
  const [loc, setLoc] = useState(() => ({ path: location.pathname, search: location.search }));
  useEffect(() => {
    const fn = () => setLoc({ path: location.pathname, search: location.search });
    listeners.add(fn);
    return () => {
      listeners.delete(fn);
    };
  }, []);
  return loc;
}

/** Only same-site paths are followed after sign-in (no open redirect). */
export function safeNext(raw: string | null): string {
  if (!raw || !raw.startsWith("/") || raw.startsWith("//") || raw.startsWith("/\\")) return "/";
  return raw;
}

/** Client-side link click: keeps new-tab and modifier clicks native. */
export function linkClick(to: string) {
  return (e: MouseEvent<HTMLAnchorElement>) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    navigate(to);
  };
}
