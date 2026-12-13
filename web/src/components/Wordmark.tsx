import Link from "./Link";

/** The logo is the word "MailX" until the designed mark arrives. Swap it here. */
export default function Wordmark() {
  return (
    <Link to="/" className="wordmark" aria-label="MailX home">
      MailX
    </Link>
  );
}
