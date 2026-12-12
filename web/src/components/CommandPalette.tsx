import { useEffect, useRef, useState } from "react";
import { docKey, type DocInfo } from "../hooks/useDocs";
import type { Place } from "../hooks/useHashState";
import { tr } from "../i18n";
import type { Card, Seat } from "../types";
import { listOf } from "./Todo";
import type { AskMode } from "./AskZmina";
import css from "./CommandPalette.module.css";

export const views = { board: "Board", todo: "Todo", people: "People", docs: "Docs", workspace: "Workspace" } as const;

export function destination(c: Card): Partial<Place> {
  return c.column === "you" || c.column === "result"
    ? { view: "todo", list: listOf(c), item: c.key, card: "" }
    : { view: "board", card: c.key };
}

interface Props {
  cards: Card[];
  seats: Seat[];
  docs: DocInfo[] | null;
  place: Place;
  go: (change: Partial<Place>) => void;
  ask: (mode: AskMode) => void;
  session: () => void;
  pick: () => void;
  close: () => void;
}

type Row = { title: string; detail: string; run: () => void; keywords?: string };
const normalize = (s: string) => s.normalize("NFKC").toLowerCase().replace(/ё/g, "е");

export function CommandPalette({ cards, seats, docs, place, go, ask, session, pick, close }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const terms = normalize(query).trim().split(/\s+/);
  const rows: Row[] = [];
  function command(name: string, run: () => void, keywords = "") {
    rows.push({ title: tr(name), detail: tr("Command"), run, keywords: name + " " + keywords });
  }
  command("Ask Zmina", () => ask("ask"));
  command("What changed while I was away?", () => ask("changes"));
  command("Can I leave this until morning?", () => ask("night"));
  command("Ask about an element", pick, "Alt click");
  for (const [view, name] of Object.entries(views)) {
    command(name, () => {
      const list = (["requests", "checks", "results"] as const).find(k =>
        cards.some(c => (c.column === "you" || c.column === "result") && listOf(c) === k));
      go({ view: view as Place["view"], seat: "", crew: "", doc: "", card: "", item: "", list: list || "requests" });
    });
  }
  if (place.view !== "workspace") command("My session", session);
  command("Settings", () => location.assign("settings.html"));
  if (query.trim()) {
    for (const c of cards) rows.push({
      title: c.title || c.id || c.key, detail: [tr("Task"), c.id, c.at, c.role].filter(Boolean).join(" · "),
      keywords: [c.project, c.org, c.roles?.join(" "), c.key].join(" "), run: () => go(destination(c)),
    });
    for (const s of seats) rows.push({
      title: s.role, detail: [tr("Agent"), s.org, s.at].filter(Boolean).join(" · "),
      run: () => go({ view: "people", crew: s.at, seat: s.role, card: "" }),
    });
    for (const d of docs || []) if (!place.org || place.org === d.org) rows.push({
      title: d.title || d.name, detail: [tr("Document"), d.crew, d.name].join(" · "), keywords: [d.by, d.org].join(" "),
      run: () => go({ view: "docs", doc: docKey(d), card: "" }),
    });
  }
  const matches = rows.filter(r => {
    const value = normalize([r.title, r.detail, r.keywords].join(" "));
    return terms.every(t => value.includes(t));
  });
  const selected = Math.min(active, Math.max(0, matches.length - 1));
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  useEffect(() => {
    dialog.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: "nearest" });
  }, [selected, query]);
  function choose(row?: Row) {
    if (!row) return;
    dialog.current?.close();
    close();
    row.run();
  }
  return <dialog ref={dialog} className={css.palette} onCancel={close} aria-label={tr("Search and commands")}>
    <div className={css.head}>
      <input role="combobox" aria-label={tr("Search and commands")} aria-expanded="true" aria-controls="search-results"
        aria-activedescendant={matches.length ? "result-" + selected : undefined} autoComplete="off"
        value={query} onChange={e => { setActive(0); setQuery(e.target.value); }}
        placeholder={tr("Search tasks, agents, docs or commands")} onKeyDown={e => {
          if (e.nativeEvent.isComposing) return;
          if (e.key === "Enter") { e.preventDefault(); choose(matches[selected]); }
          if (matches.length && ["ArrowUp", "ArrowDown"].includes(e.key)) {
            e.preventDefault();
            setActive((selected + (e.key === "ArrowDown" ? 1 : -1) + matches.length) % matches.length);
          }
        }} />
      <button type="button" onClick={close} aria-label={tr("Close")}>×</button>
    </div>
    <div className={css.scope} role="status">{place.org || tr("All teams")} · {matches.length}
      {!docs && <span> {tr("· Documents unavailable")}</span>}</div>
    <div className={css.results} role="listbox" aria-label={tr("Results")} id="search-results">
      {matches.map((r, i) => <button key={i} id={"result-" + i} type="button" role="option" tabIndex={-1}
        aria-selected={selected === i} onClick={() => choose(r)}>
        <span>{r.title}</span><small>{r.detail}</small>
      </button>)}
      {!matches.length && <p>{tr("No matches. Try a role, task ID or document name.")}</p>}
    </div>
  </dialog>;
}
