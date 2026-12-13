import { useState } from "react";
import { PageHead } from "./Shell";
import { DomainSetup } from "./parts";
import { currentOrg, orgApi, useApi } from "../lib/account";
import type { Domain } from "./types";

export default function Domains() {
  const org = currentOrg()?.id ?? "";
  const { data, error, reload } = useApi(() => orgApi<{ data: Domain[] }>("/v1/domains"), [org]);
  const [open, setOpen] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  return (
    <>
      <PageHead title="Domains" action={!adding && <button className="btn btn-primary" type="button" onClick={() => setAdding(true)}>Add domain</button>} />
      {adding && (
        <section className="card">
          <div className="card-head">
            <h2>Add a domain</h2>
            <button className="text-link" type="button" onClick={() => { setAdding(false); reload(); }}>Close</button>
          </div>
          <DomainSetup onVerified={() => reload()} onDone={() => { setAdding(false); reload(); }} doneLabel="Done" />
        </section>
      )}
      <section className="card">
        {error && <p className="empty">{error}</p>}
        {data && data.data.length === 0 && !adding && <p className="empty">No domains yet. Add the one your emails will come from.</p>}
        {data?.data.map((d) => (
          <div key={d.id} className="domain-row">
            <button type="button" className="domain-head" aria-expanded={open === d.id} onClick={() => setOpen(open === d.id ? null : d.id)}>
              <b>{d.name}</b>
              <span className={`pill pill-${d.ownership_state}`}>{d.ownership_state === "verified" ? "Verified" : "Waiting for DNS"}</span>
            </button>
            {open === d.id && <DomainSetup initial={d} onVerified={() => reload()} />}
          </div>
        ))}
      </section>
    </>
  );
}
