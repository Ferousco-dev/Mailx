import { useState } from "react";
import { Add01Icon, ArrowDown01Icon, Cancel01Icon, Globe02Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { PageHead } from "./Shell";
import { SkelList } from "./Skeleton";
import EmptyState from "./EmptyState";
import { DomainSetup } from "./parts";
import { currentOrg, orgApi, useApi } from "../lib/account";
import { shortDate, type Domain } from "./types";

export default function Domains() {
  const org = currentOrg()?.id ?? "";
  const { data, error, reload } = useApi(() => orgApi<{ data: Domain[] }>("/v1/domains"), [org]);
  const [open, setOpen] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const list = data?.data ?? [];
  const addButton = (
    <button className="btn btn-primary" type="button" onClick={() => setAdding(true)}>
      <Icon icon={Add01Icon} size={16} /> Add domain
    </button>
  );

  return (
    <>
      <PageHead title="Domains" intro="The domains your email is sent from." action={!adding && list.length > 0 && addButton} />

      {adding && (
        <section className="card">
          <div className="card-head">
            <h2>Add a domain</h2>
            <button className="icon-btn" type="button" aria-label="Close" onClick={() => { setAdding(false); reload(); }}>
              <Icon icon={Cancel01Icon} size={18} />
            </button>
          </div>
          <DomainSetup onVerified={() => reload()} onDone={() => { setAdding(false); reload(); }} doneLabel="Done" />
        </section>
      )}

      {error && <p className="empty">{error}</p>}
      {!data && !error && <SkelList rows={2} />}

      {data && list.length === 0 && !adding && (
        <EmptyState art="domains" title="No domains yet" text="Add the domain your emails come from. We give you the records to paste at your DNS host." action={addButton} />
      )}

      {list.length > 0 && (
        <ul className="list">
          {list.map((d) => {
            const isOpen = open === d.id;
            const ok = d.ownership_state === "verified";
            return (
              <li key={d.id} className={`list-item${isOpen ? " is-open" : ""}`}>
                <button type="button" className="list-head" aria-expanded={isOpen} onClick={() => setOpen(isOpen ? null : d.id)}>
                  <span className="tile"><Icon icon={Globe02Icon} size={18} /></span>
                  <span className="list-text">
                    <b>{d.name}</b>
                    <small>{ok && d.verified_at ? `Verified ${shortDate(d.verified_at)}` : `Added ${shortDate(d.created_at)}`}</small>
                  </span>
                  <span className={`status ${ok ? "is-ok" : "is-wait"}`}>{ok ? "Verified" : "Waiting for DNS"}</span>
                  <Icon icon={ArrowDown01Icon} size={18} className={`chev${isOpen ? " is-up" : ""}`} />
                </button>
                {isOpen && (
                  <div className="list-body">
                    <DomainSetup initial={d} onVerified={() => reload()} />
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </>
  );
}
