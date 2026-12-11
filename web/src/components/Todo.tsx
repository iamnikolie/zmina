// The board stream supplies the index. Only the selected question loads details.
import { useEffect, useRef, useState, type DragEvent } from "react";
import { errText, get } from "../api";
import { ago, crewLine, headline, subject } from "../format";
import type { Place } from "../hooks/useHashState";
import { useDecisionVisit } from "../hooks/useDecisionVisit";
import type { Card, CardInfo, Need, WorkPage } from "../types";
import { cardRef } from "./Seat";
import { Loading } from "./Loading";
import { MoreContext } from "./MoreContext";
import { NeedBox } from "./WorkPanel";
import { screenCard, step, tell } from "../screen";
import t from "./Todo.module.css";

interface Props {
  cards: Card[];
  ready: boolean;
  place: Place;
  go: (change: Partial<Place>) => void;
  now: number;
  onAsk: (c: Card) => void;
  onOpen: (c: Card) => void;
  onDrag: () => void;
  onAnswered: (c: Card) => void;
}

const labels = { requests: "Requests", checks: "Checks", results: "Results" };
export function listOf(c: Card): Place["list"] {
  if (c.column === "result") return "results";
  return c.need_kind === "check" ? "checks" : "requests";
}

export const questionKey = (c: Card) => JSON.stringify([c.key, c.need_at, c.need_id || c.id, c.column, c.impact?.revision]);

export function Todo({ cards, ready, place, go, now, onAsk, onOpen, onDrag, onAnswered }: Props) {
  const [query, setQuery] = useState("");
  const [browse, setBrowse] = useState(false);
  const items = cards.filter(c => c.column === "you" || c.column === "result");
  const visit = useDecisionVisit(items, place.org, ready);
  const [updates, setUpdates] = useState(false);
  const [focus, setFocus] = useState<{ end: number; keys: string[]; org: string }>();
  const [remaining, setRemaining] = useState(300);
  useEffect(() => {
    if (!focus) return;
    if (place.org !== focus.org || place.list !== "requests") { setFocus(undefined); return; }
    const timer = window.setInterval(() => {
      const left = Math.max(0, Math.ceil((focus.end - Date.now()) / 1000));
      setRemaining(left);
      if (!left) window.clearInterval(timer);
    }, 500);
    return () => clearInterval(timer);
  }, [focus, place.org, place.list]);
  const ranked = items.filter(c => listOf(c) === "requests" && (c.need_id || c.kind === "ask"))
    .sort((a,b) => (b.impact?.score || 0) - (a.impact?.score || 0) || (a.since || "").localeCompare(b.since || ""));
  const list = focus ? focus.keys.flatMap(key => ranked.filter(x => questionKey(x) === key)) :
    items.filter(c => listOf(c) === place.list && (!updates || visit.changed.has(c.key)));
  const pos = useRef(0);
  const index = list.findIndex(c => c.key === place.item);
  const i = index >= 0 ? index : Math.min(pos.current, list.length - 1);
  const c = list[i];
  const key = c?.key || "";
  const [notice, setNotice] = useState("");
  useEffect(() => {
    if (ready && place.item && index < 0) setNotice("The previous item left this list.");
  }, [ready, place.item, index]);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(""), 3800);
    return () => clearTimeout(timer);
  }, [notice]);
  const reading = useRef<HTMLDivElement>(null);
  const picker = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    if (!ready) return;
    if (i >= 0) pos.current = i;
    if (key !== place.item) go({ item: key });
  }, [ready, key, place.item, go, i]);
  useEffect(() => {
    if (browse) picker.current?.showModal();
    else picker.current?.close();
  }, [browse]);
  const said = c ? JSON.stringify({ at: i + 1, of: list.length, card: screenCard(c) }) : "";
  useEffect(() => tell({ todo: said ? JSON.parse(said) : undefined }), [said]);
  useEffect(() => () => tell({ todo: undefined }), []);
  const cid = c?.id || key;
  useEffect(() => {
    if (reading.current) reading.current.scrollTop = 0;
    if (!cid) return;
    const timer = window.setTimeout(() => step("Todo card " + cid));
    return () => clearTimeout(timer);
  }, [key, cid]);

  if (!ready) return <Loading shape="card" />;
  const matches = list.filter(x => [x.title, x.asked, x.role, x.crew, x.org, x.id].join(" ").toLowerCase().includes(query.trim().toLowerCase()));
  const move = (delta: number) => {
    if (list.length) go({ item: list[(i + delta + list.length) % list.length].key });
  };
  const drag = (e: DragEvent) => {
    e.dataTransfer.setData("application/x-zmina-card", c.key);
    e.dataTransfer.setData("text/plain", cardRef(c));
    e.dataTransfer.effectAllowed = "copy";
    onDrag();
  };
  const begin = () => {
    const first = ranked.slice(0, 5);
    if (!first.length) return;
    setUpdates(false);
    pos.current = 0;
    setRemaining(300);
    setFocus({ end: Date.now() + 300000, keys: first.map(questionKey), org: place.org });
    go({ list: "requests", item: first[0].key });
  };
  const end = () => { setFocus(undefined); setUpdates(false); };
  const expired = !!focus && !remaining;
  return (
    <div className={t.todo} ref={reading} onKeyDown={e => {
      if (browse || (e.target as HTMLElement).closest("input,textarea,select,summary,[contenteditable]")) return;
      if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
        e.preventDefault();
        move(e.key === "ArrowRight" ? 1 : -1);
      }
    }}>
      <div className={t.tabs} role="group" aria-label="Todo lists">
        {(["requests", "checks", "results"] as const).map(name => (
          <button key={name} type="button" aria-pressed={place.list === name}
            onClick={() => { end(); pos.current = 0; go({ list: name, item: "" }); }}>
            {labels[name]} {items.filter(x => listOf(x) === name).length}
          </button>
        ))}
      </div>
      <div className={t.visit}>
        {focus ? <>
          <strong aria-label="Time remaining">{Math.floor(remaining / 60)}:{String(remaining % 60).padStart(2, "0")}</strong>
          <span>{list.length} of {focus.keys.length} still waiting</span>
          <button type="button" onClick={end}>End focus</button>
        </> : <>
          {ranked.length > 0 && <button type="button" onClick={begin} title="Review up to five requests in order of delay impact">5 minutes</button>}
          {visit.previous && <span>Since visit · {visit.added} new · {visit.edited} changed · {visit.left} left</span>}
          {(updates || visit.changed.size > 0) && <button type="button" aria-pressed={updates}
            onClick={() => { pos.current = 0; setUpdates(!updates); go({ item: "" }); }}>
            {updates ? "Show all" : "Only updates"}
          </button>}
        </>}
      </div>
      {notice && <span className={t.meta} role="status">{notice}</span>}
      {expired ? <p className={t.empty} role="status">Five minutes finished. End focus to continue.</p> : c ? <>
        <div className={t.bar}>
          <button type="button" onClick={() => { setQuery(""); setBrowse(true); }} aria-haspopup="dialog">All {labels[place.list].toLowerCase()}</button>
          <button type="button" disabled={list.length === 1} aria-label="Previous" onClick={() => move(-1)}>←</button>
          <span className={t.count}>{i + 1} of {list.length}</span>
          <button type="button" disabled={list.length === 1} aria-label="Next" onClick={() => move(1)}>→</button>
        </div>
        <article className={t.card} key={questionKey(c)} draggable onDragStart={drag}>
          <TodoCard c={c} onDone={() => onAnswered(c)} />
          <div className={t.foot}>
            <button type="button" onClick={() => onAsk(c)}>Ask in the session</button>
            {c.result_of ? (
              <button type="button" onClick={() => onOpen({ ...c, key: c.at + "/" + c.result_of, id: c.result_of, kind: "work", column: "done" })}>
                Open work
              </button>
            ) : c.column !== "result" && <button type="button" onClick={() => onOpen(c)}>Open on the board</button>}
          </div>
        </article>
      </> : <p className={t.empty}>{focus ? "Focus complete. Other requests stay in Todo." : updates ? "No updates on this list." : place.list === "results" ? "No unread results." : place.list === "checks" ? "No checks." : "Nothing waits on you."}</p>}
      <dialog className={t.picker} ref={picker} onClose={() => setBrowse(false)} aria-label={labels[place.list]}>
        {browse && <>
          <div className={t.find}>
            <input aria-label="Find a question" type="search" placeholder="Find by role, crew or title" value={query} onChange={e => setQuery(e.target.value)} />
            <button type="button" onClick={() => setBrowse(false)}>Close</button>
          </div>
          {matches.map(x => (
            <button key={x.key} className={t.row} aria-current={x.key === key} type="button" onClick={() => {
              go({ item: x.key }); setBrowse(false);
            }}>
              <span>{[x.role, crewLine(x.org, x.crew), x.need_kind, x.since && ago(x.since, now)].filter(Boolean).join(" · ")}</span>
              {headline(x.asked || x.title)}
              {x.impact && <span>{x.impact.reasons.join(" · ")}</span>}
            </button>
          ))}
          {!matches.length && <p>No matches. Try another role or title.</p>}
        </>}
      </dialog>
    </div>
  );
}

function TodoCard({ c, onDone }: { c: Card; onDone: () => void }) {
  const [detail, setDetail] = useState<{ need?: Need | null; note?: string }>();
  const [failed, setFailed] = useState("");
  const [attempt, retry] = useState(0);
  const crew = c.need_at || c.at;
  useEffect(() => {
    let off = false;
    setFailed("");
    setDetail(undefined);
    async function read() {
      if (c.kind === "work" && !c.need_id) {
        const p = await get<WorkPage>("api/work", { crew, id: c.id || "" });
        return { need: p.needs[0], note: p.status.now };
      }
      const info = await get<CardInfo>("api/board/card", { at: crew, id: c.need_id || c.id || "" });
      if (c.need_id && info.needs?.id !== c.need_id) throw new Error("The question changed. Refresh its details.");
      return { need: info.needs, note: info.note || info.asked };
    }
    read().then(data => { if (!off) setDetail(data); }, error => { if (!off) setFailed(errText(error)); });
    return () => { off = true; };
  }, [crew, c.id, c.kind, c.need_id, c.asked, c.impact?.revision, attempt]);

  const result = c.column === "result";
  const need = detail?.need;
  const question = result ? c.title : need?.plain?.question || need?.title || need?.text || c.asked || subject(c.title);
  const raw = need && !need.plain?.question && need.text !== question ? need.note || need.text : "";
  const kind = result ? "Result" : (need?.kind || c.need_kind) === "check" ? "Check" :
    (need?.kind || c.need_kind) === "decision" ? "Decision" : "Request";
  return <>
    <div className={t.meta}>
      <span className={kind === "Decision" ? t.decide : ""}>{kind}</span>
      <span>{crewLine(c.org, c.crew)}</span>
      {c.role && <span>{c.role}</span>}
    </div>
    <h2 className={t.q}>{question}</h2>
    {!result && c.impact && <div className={t.meta}>
      <span>{c.impact.reasons.join(" · ")}</span>
      {c.impact.until && <time dateTime={c.impact.until}>{new Date(c.impact.until).toLocaleString()}</time>}
      {(c.impact.affected?.length || 0) > 1 && <span>{c.impact.affected?.join(", ")}</span>}
    </div>}
    {c.kind === "work" && c.title !== question && <details><summary>About this work</summary><p>{c.title}</p></details>}
    {failed ? (
      <p role="alert">Could not load this request. {failed} <button type="button" onClick={() => retry(x => x + 1)}>Retry</button></p>
    ) : !detail ? <Loading shape="card" /> : need ? <>
      {!result && raw && <p className={t.note}>{raw}</p>}
      <NeedBox key={need.id} n={need} crew={crew} reload={onDone} bare />
    </> : <>
      {detail.note && detail.note !== question && <p className={t.note}>{detail.note}</p>}
      {c.id && <MoreContext key={c.key} at={c.at} id={c.id} />}
    </>}
  </>;
}
