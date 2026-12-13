/**
 * Stands in for paid plans until payments open. The real prices are not in the
 * page at all (nothing to copy, scrape or click): only blurred grey bars and a
 * label. When payments launch, put the real content back and delete this.
 */
export default function ComingSoon({ rows = 4, dark = false }: { rows?: number; dark?: boolean }) {
  return (
    <div className={dark ? "soon is-dark" : "soon"}>
      <div className="soon-bars" aria-hidden="true">
        {Array.from({ length: rows }, (_, i) => (
          <span key={i} style={{ width: `${[72, 54, 86, 62, 78, 48][i % 6]}%` }} />
        ))}
      </div>
      <span className="soon-tag">Coming soon</span>
    </div>
  );
}
