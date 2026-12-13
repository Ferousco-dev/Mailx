import type { AnchorHTMLAttributes } from "react";
import { linkClick } from "../lib/router";

export default function Link({ to, onClick, ...rest }: { to: string } & AnchorHTMLAttributes<HTMLAnchorElement>) {
  const route = linkClick(to);
  return (
    <a
      href={to}
      {...rest}
      onClick={(e) => {
        onClick?.(e); // the caller's handler first; it can cancel with preventDefault
        route(e);
      }}
    />
  );
}
