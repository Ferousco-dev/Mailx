import Link from "./Link";
import LogoMark, { LogoType } from "./LogoMark";

/** The logo: the mark, plus the name unless space is tight. Change it here. */
export default function Wordmark({ compact = false }: { compact?: boolean }) {
  return (
    <Link to="/" className={`wordmark${compact ? " is-compact" : ""}`} aria-label="MailX home">
      <LogoMark size={compact ? 36 : 30} />
      {!compact && <LogoType height={15} />}
    </Link>
  );
}
