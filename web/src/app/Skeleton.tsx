/*
 * Loading placeholders, after stokk-mobile's: grey rounded blocks that all
 * shine together in one slow sweep, and stay still when the person asks for
 * less motion. They mirror the shape of what is coming, so nothing jumps.
 */

export function Skel({ w, h = 12, r = 6, className }: { w?: number | string; h?: number; r?: number; className?: string }) {
  return <span className={className ? `skel ${className}` : "skel"} style={{ width: w ?? "100%", height: h, borderRadius: r }} aria-hidden="true" />;
}

/** A tile, then two short lines: one row in a list. */
export function SkelRow({ tile = true }: { tile?: boolean }) {
  return (
    <div className="skel-row">
      {tile && <Skel w={40} h={40} r={12} />}
      <div className="skel-lines">
        <Skel w="38%" />
        <Skel w="62%" h={10} />
      </div>
      <Skel w={84} h={26} r={999} />
    </div>
  );
}

/** A list of cards loading, as on Domains and API keys. */
export function SkelList({ rows = 3 }: { rows?: number }) {
  return (
    <div className="list" role="status" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div className="list-item" key={i}>
          <SkelRow />
        </div>
      ))}
    </div>
  );
}

/** Rows inside a card, as in the emails table. */
export function SkelTable({ rows = 5 }: { rows?: number }) {
  return (
    <div role="status" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div className="skel-tr" key={i}>
          <Skel w="70%" />
          <Skel w="85%" />
          <Skel w={70} h={22} r={999} />
          <Skel w="60%" />
        </div>
      ))}
    </div>
  );
}

/** Lines of text; the last is shorter, like a real paragraph. */
export function SkelText({ lines = 3 }: { lines?: number }) {
  return (
    <div className="skel-lines" aria-hidden="true">
      {Array.from({ length: lines }, (_, i) => <Skel key={i} w={i === lines - 1 ? "60%" : "100%"} />)}
    </div>
  );
}
