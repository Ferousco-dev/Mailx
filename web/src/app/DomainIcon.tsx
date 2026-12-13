import { useState } from "react";
import { Globe02Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";

// Plain hostnames only, so a domain name can never change the URL we load.
const HOST = /^(?=.{1,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;

// The site's own favicon, then its parent domain's (send.example.com often has
// none, example.com does), then the globe. Loaded straight from the domain,
// never through a third-party favicon service.
function candidates(name: string): string[] {
  const host = name.trim().toLowerCase();
  if (!HOST.test(host)) return [];
  const out = [`https://${host}/favicon.ico`];
  const labels = host.split(".");
  if (labels.length > 2) out.push(`https://${labels.slice(1).join(".")}/favicon.ico`);
  return out;
}

export function DomainIcon({ name }: { name: string }) {
  const urls = candidates(name);
  const [at, setAt] = useState(0);
  const [shown, setShown] = useState(false);
  const url = urls[at];

  return (
    <span className={shown ? "tile has-favicon" : "tile"}>
      {url && (
        <img
          key={url}
          src={url}
          alt=""
          width={40}
          height={40}
          decoding="async"
          referrerPolicy="no-referrer"
          className="tile-favicon"
          hidden={!shown}
          onLoad={(e) => (e.currentTarget.naturalWidth >= 8 ? setShown(true) : setAt(at + 1))}
          onError={() => setAt(at + 1)}
        />
      )}
      {!shown && <Icon icon={Globe02Icon} size={18} />}
    </span>
  );
}
