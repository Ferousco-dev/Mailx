import { useMemo, useState } from "react";
import { PageHead } from "./Shell";
import { Skel, SkelText } from "./Skeleton";
import { authed } from "../lib/session";
import { currentOrg, useApi } from "../lib/account";
import { fmt } from "./types";

type Counts = { queued: number; delivered: number; bounced: number; failed: number; complained: number };
type Overview = { counts: Counts; rates: { delivery_rate: number; bounce_rate: number; complaint_rate: number } };
type Point = { timestamp: string; counts: Counts };

const RANGES = [7, 15, 30];
const DAY = 86_400_000;

// Rates mailbox providers start to act on. Above these, the tile says "High".
const BOUNCE_LIMIT = 0.04;
const COMPLAINT_LIMIT = 0.001;

/** Day buckets are UTC days, so the range runs from the start of a UTC day to the start of tomorrow. */
function rangeFor(days: number) {
  const now = new Date();
  const tomorrow = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + 1);
  return { from: new Date(tomorrow - days * DAY), to: new Date(tomorrow) };
}

function pct(r: number) {
  if (r === 0) return "0%";
  const v = r * 100;
  return `${v < 1 ? v.toFixed(2) : v.toFixed(1).replace(/\.0$/, "")}%`;
}

const dayLabel = (t: number) => new Date(t).toLocaleDateString(undefined, { month: "short", day: "numeric", timeZone: "UTC" });

export default function Metrics() {
  const org = currentOrg()?.id ?? "";
  const [days, setDays] = useState(15);
  const { from, to } = useMemo(() => rangeFor(days), [days]);
  const q = `from=${from.toISOString()}&to=${to.toISOString()}`;
  const base = `/v1/orgs/${org}/analytics`;
  const overview = useApi(() => authed<Overview>(`${base}/overview?${q}`), [org, q]);
  const series = useApi(() => authed<Point[]>(`${base}/timeseries?${q}&interval=day`), [org, q]);

  // The API leaves out days with no sends; fill them in so the bars line up with the calendar.
  const bars = useMemo(() => {
    const byDay = new Map((series.data ?? []).map((p) => [Date.parse(p.timestamp), p.counts]));
    return Array.from({ length: days }, (_, i) => {
      const t = from.getTime() + i * DAY;
      const c = byDay.get(t);
      return { t, sent: c?.queued ?? 0, delivered: c?.delivered ?? 0, bounced: c?.bounced ?? 0 };
    });
  }, [series.data, days, from]);

  const o = overview.data;
  const error = overview.error ?? series.error;
  return (
    <>
      <PageHead
        title="Metrics"
        action={
          <div className="seg" role="group" aria-label="Time range">
            {RANGES.map((d) => (
              <button key={d} type="button" className={d === days ? "is-on" : undefined} aria-pressed={d === days} onClick={() => setDays(d)}>
                {d} days
              </button>
            ))}
          </div>
        }
      />
      {error && <p className="empty">{error}</p>}
      {!error && !o && (
        <div role="status" aria-label="Loading">
          <div className="metric-tiles">{[0, 1, 2, 3].map((i) => <Skel key={i} className="metric-tile" h={104} r={20} />)}</div>
          <div className="card"><SkelText lines={6} /></div>
        </div>
      )}
      {!error && o && (
        <>
          <div className="metric-tiles">
            <Tile label="Emails" value={fmt(o.counts.queued)} />
            <Tile label="Delivered" value={pct(o.rates.delivery_rate)} />
            <Tile label="Bounced" value={pct(o.rates.bounce_rate)} high={o.rates.bounce_rate > BOUNCE_LIMIT} limit="Keep under 4%" />
            <Tile label="Spam complaints" value={pct(o.rates.complaint_rate)} high={o.rates.complaint_rate > COMPLAINT_LIMIT} limit="Keep under 0.1%" />
          </div>
          <section className="card">
            <div className="card-head">
              <h2>Emails sent per day</h2>
            </div>
            {o.counts.queued === 0 ? (
              <p className="empty">No emails sent in the last {days} days.</p>
            ) : (
              <Bars bars={bars} />
            )}
          </section>
        </>
      )}
    </>
  );
}

function Tile({ label, value, high, limit }: { label: string; value: string; high?: boolean; limit?: string }) {
  return (
    <div className="metric-tile">
      <p className="metric-label">{label}</p>
      <p className="metric-value">{value}</p>
      {limit && <p className={high ? "metric-limit is-high" : "metric-limit"}>{high ? `High. ${limit}` : limit}</p>}
    </div>
  );
}

type Bar = { t: number; sent: number; delivered: number; bounced: number };

/** One series, bars from zero. Hover or focus a day for its numbers; the table below carries them for screen readers. */
function Bars({ bars }: { bars: Bar[] }) {
  const [at, setAt] = useState<number | null>(null);
  const W = 720, H = 220, top = 12, bottom = 26, left = 4, right = 40;
  const max = niceMax(Math.max(...bars.map((b) => b.sent)));
  const plotH = H - top - bottom;
  const step = (W - left - right) / bars.length;
  const barW = Math.max(4, Math.min(28, step - 6));
  const y = (v: number) => top + plotH - (v / max) * plotH;
  const labelEvery = bars.length > 15 ? 5 : bars.length > 7 ? 3 : 1;
  const hovered = at === null ? null : bars[at];
  return (
    <div className="bars">
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Emails sent per day">
        {[0, max / 2, max].map((v) => (
          <g key={v}>
            <line x1={left} x2={W - right} y1={y(v)} y2={y(v)} className="bars-grid" />
            <text x={W - right + 8} y={y(v) + 4} className="bars-axis">{fmt(v)}</text>
          </g>
        ))}
        {bars.map((b, i) => {
          const cx = left + step * i + step / 2;
          const h = Math.max(0, y(0) - y(b.sent));
          return (
            <g key={b.t}>
              {b.sent > 0 && (
                <path className={at === i ? "bars-bar is-on" : "bars-bar"} d={roundTop(cx - barW / 2, y(b.sent), barW, h, Math.min(4, h))} />
              )}
              {i % labelEvery === 0 && <text x={cx} y={H - 6} textAnchor="middle" className="bars-axis">{dayLabel(b.t)}</text>}
              <rect
                x={left + step * i} y={top} width={step} height={plotH} fill="transparent" tabIndex={0}
                aria-label={`${dayLabel(b.t)}: ${fmt(b.sent)} sent`}
                onMouseEnter={() => setAt(i)} onMouseLeave={() => setAt(null)} onFocus={() => setAt(i)} onBlur={() => setAt(null)}
              />
            </g>
          );
        })}
      </svg>
      {hovered && at !== null && (
        <div className="bars-tip" style={{ left: `${((left + step * at + step / 2) / W) * 100}%` }} aria-hidden="true">
          <b>{dayLabel(hovered.t)}</b>
          <span>{fmt(hovered.sent)} sent</span>
          <span>{fmt(hovered.delivered)} delivered</span>
          <span>{fmt(hovered.bounced)} bounced</span>
        </div>
      )}
      <table className="sr-only">
        <caption>Emails per day</caption>
        <thead><tr><th>Day</th><th>Sent</th><th>Delivered</th><th>Bounced</th></tr></thead>
        <tbody>
          {bars.map((b) => <tr key={b.t}><td>{dayLabel(b.t)}</td><td>{b.sent}</td><td>{b.delivered}</td><td>{b.bounced}</td></tr>)}
        </tbody>
      </table>
    </div>
  );
}

/** A round axis top: 1, 2 or 5 times a power of ten, at least the largest value. */
function niceMax(v: number) {
  if (v <= 4) return 4;
  const p = 10 ** Math.floor(Math.log10(v));
  for (const m of [1, 2, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

/** A bar with rounded top corners and a flat base on the zero line. */
function roundTop(x: number, y: number, w: number, h: number, r: number) {
  return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
}
