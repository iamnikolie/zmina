// The board stream supplies the index. Only the selected question loads details.
import { lang, tr } from "../i18n";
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

const labels = { requests: tr("Requests"), checks: tr("Checks"), results: tr("Results") };
const allLabels = { requests: tr("All requests"), checks: tr("All checks"), results: tr("All results") };

function impactLabel(reason: string) {
  if (lang !== "ru") return reason;
  const many = reason.match(/^affects (\d+) open works$/);
  if (many) return "Затронуто открытых работ · " + many[1];
  return tr(reason).replace(/^(blocks|affects) /, (_, verb) => tr(verb) + " ");
}
export function listOf(c: Card): Place["list"] {
  if (c.column === "result") return "results";
  return c.need_kind === "check" ? "checks" : "requests";
}

// A revised question stays in its place in a focus session. Only the exact version answered may disappear.
const identity = (c: Card) => [c.key, c.need_at, c.need_id || c.id, c.column];
const focusKey = (c: Card) => JSON.stringify(identity(c));
export const questionKey = (c: Card) => JSON.stringify([...identity(c), c.impact?.revision]);

export function Todo({ cards, ready, place, go, now, onAsk, onOpen, onDrag, onAnswered }: Props) {
  const [query, setQuery] = useState("");
  const [browse, setBrowse] = useState(false);
  const items = cards.filter(c => c.column === "you" || c.column === "result");
  const counts = { requests: 0, checks: 0, results: 0 };
  for (const item of items) counts[listOf(item)]++;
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
  const all = items.filter(c => listOf(c) === place.list);
  const filtered = focus && focus.org === place.org && place.list === "requests"
    ? focus.keys.flatMap(key => ranked.filter(x => focusKey(x) === key))
    : updates ? all.filter(c => visit.changed.has(c.key)) : all;
  // Search and Ask can jump to an item outside this selection. Resolve it before the
  // position fallback writes a different item into the address.
  const outside = filtered !== all && !!place.item && !filtered.some(x => x.key === place.item)
    && all.some(x => x.key === place.item);
  const list = outside ? all : filtered;
  useEffect(() => {
    if (outside) {
      setFocus(undefined);
      setUpdates(false);
    }
  }, [outside]);
  const pos = useRef(0);
  const index = list.findIndex(c => c.key === place.item);
  const i = index >= 0 ? index : Math.min(pos.current, list.length - 1);
  const c = list[i];
  const key = c?.key || "";
  const [notice, setNotice] = useState<{ text: string; receiptFor?: string }>();
  const previous = useRef<{ key: string; version: string } | undefined>(undefined);
  const version = c ? questionKey(c) : "";
  useEffect(() => {
    if (key && previous.current?.key === key && previous.current.version !== version) {
      setNotice({ text: tr("This request changed. Review it again.") });
    }
    previous.current = { key, version };
  }, [key, version]);
  useEffect(() => {
    if (ready && place.item && index < 0) {
      // An acknowledged answer and a stream update can arrive in either order.
      setNotice(prev => prev?.receiptFor === place.item ? prev : { text: tr("The previous item left this list.") });
    }
  }, [ready, place.item, index]);
  useEffect(() => setNotice(undefined), [place.org]);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(undefined), notice.receiptFor ? 9000 : 3800);
    return () => clearTimeout(timer);
  }, [notice]);
  const reading = useRef<HTMLDivElement>(null);
  const picker = useRef<HTMLDialogElement>(null);
  const continuation = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    // When the submitted button disappears, keep keyboard navigation in Todo.
    // Do not steal focus from a user who moved on before the response arrived.
    if (notice?.receiptFor && document.activeElement === document.body) {
      continuation.current?.focus({ preventScroll: true });
    }
  }, [notice]);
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
    setFocus({ end: Date.now() + 300000, keys: first.map(focusKey), org: place.org });
    go({ list: "requests", item: first[0].key });
  };
  const end = () => { setFocus(undefined); setUpdates(false); };
  const showList = (name: Place["list"]) => {
    end();
    pos.current = 0;
    go({ list: name, item: "" });
  };
  const expired = !!focus && !remaining;
  const next = counts.requests ? "requests" : counts.checks ? "checks" : counts.results ? "results" : undefined;
  const changed = visit.previous && (visit.added || visit.edited || visit.left);
  return (
    <div className={t.todo} ref={reading} onKeyDown={e => {
      if (browse || (e.target as HTMLElement).closest("input,textarea,select,summary,[contenteditable]")) return;
      if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
        e.preventDefault();
        move(e.key === "ArrowRight" ? 1 : -1);
      }
    }}>
      <div className={t.tabs} role="group" aria-label={tr("Todo lists")}>
        {(["requests", "checks", "results"] as const).map(name => (
          <button key={name} type="button" aria-pressed={place.list === name}
            onClick={() => showList(name)}>
            {labels[name]} {counts[name]}
          </button>
        ))}
      </div>
      <p className={notice?.receiptFor ? t.receipt : t.meta} ref={continuation} tabIndex={-1} role="status">{notice?.text}</p>
      {(focus || !!changed || updates) && <div className={t.visit}>
        {focus ? <>
          <strong aria-label={tr("Time remaining")}>{Math.floor(remaining / 60)}:{String(remaining % 60).padStart(2, "0")}</strong>
          <span>{list.length} {tr("of")} {focus.keys.length} {tr("still waiting")}</span>
          <button type="button" onClick={end}>{tr("End focus")}</button>
        </> : <>
          {!!changed && <span>{tr("Since visit")} · {visit.added} {tr("new")} · {visit.edited} {tr("changed")} · {visit.left} {tr("left")}</span>}
          {(updates || visit.changed.size > 0) && <button type="button" aria-pressed={updates}
            onClick={() => { pos.current = 0; setUpdates(!updates); go({ item: "" }); }}>
            {tr(updates ? "Show all" : "Only updates")}
          </button>}
        </>}
      </div>}
      {expired ? <p className={t.empty} role="status">{tr("Five minutes finished. End focus to continue.")}</p> : c ? <>
        {list.length > 1 && <div className={t.bar}>
          <button type="button" onClick={() => { setQuery(""); setBrowse(true); }} aria-haspopup="dialog">{allLabels[place.list]}</button>
          <button type="button" aria-label={tr("Previous")} onClick={() => move(-1)}>←</button>
          <span className={t.count}>{i + 1} {tr("of")} {list.length}</span>
          <button type="button" aria-label={tr("Next")} onClick={() => move(1)}>→</button>
        </div>}
        <article className={t.card} key={version} draggable onDragStart={drag}>
          <TodoCard c={c} onDone={text => {
            setNotice({ text, receiptFor: c.key });
            onAnswered(c);
          }} />
          <div className={t.foot}>
            <button type="button" onClick={() => onAsk(c)}>{tr("Ask in the session")}</button>
            {c.result_of ? (
              <button type="button" onClick={() => onOpen({ ...c, key: c.at + "/" + c.result_of, id: c.result_of, kind: "work", column: "done" })}>
                {tr("Open work")}
              </button>
            ) : c.column !== "result" && <button type="button" onClick={() => onOpen(c)}>{tr("Open on the board")}</button>}
            {!focus && ranked.length > 0 && place.list === "requests" && (
              <button type="button" onClick={begin} title={tr("Review up to five requests in order of delay impact")}>{tr("Focus for 5 minutes")}</button>
            )}
          </div>
        </article>
      </> : <div className={t.empty}>
        <p>{tr(focus ? "Focus complete." : updates ? "No updates on this list." : place.list === "results" ? "No unread results." :
          place.list === "checks" ? "No checks." : counts.checks ? "No requests." : "Nothing waits on you.")}</p>
        {next && <button type="button" onClick={() => showList(next)}>
          {tr(next === "requests" ? (counts.requests === 1 ? "Review request" : "Review requests") :
            next === "checks" ? (counts.checks === 1 ? "Review check" : "Review checks") : "View results")} ({counts[next]})
        </button>}
      </div>}
      <dialog className={t.picker} ref={picker} onClose={() => setBrowse(false)} aria-label={labels[place.list]}>
        {browse && <>
          <div className={t.find}>
            <input aria-label={tr("Find a question")} type="search" placeholder={tr("Find by role, crew or title")} value={query} onChange={e => setQuery(e.target.value)} />
            <button type="button" onClick={() => setBrowse(false)}>{tr("Close")}</button>
          </div>
          {matches.map(x => (
            <button key={x.key} className={t.row} aria-current={x.key === key} type="button" onClick={() => {
              go({ item: x.key }); setBrowse(false);
            }}>
              <span>{[x.role, crewLine(x.org, x.crew), x.need_kind && tr(x.need_kind), x.since && ago(x.since, now)].filter(Boolean).join(" · ")}</span>
              {headline(x.asked || x.title)}
              {x.impact && <span>{x.impact.reasons.map(impactLabel).join(" · ")}</span>}
            </button>
          ))}
          {!matches.length && <p>{tr("No matches. Try another role or title.")}</p>}
        </>}
      </dialog>
    </div>
  );
}

function TodoCard({ c, onDone }: { c: Card; onDone: (receipt: string) => void }) {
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
      const expected = c.need_id || (c.kind === "ask" ? c.id : "");
      if (expected && info.needs?.id !== expected) throw new Error(tr("The question changed. Refresh its details."));
      return { need: info.needs, note: info.note || info.asked };
    }
    read().then(data => { if (!off) setDetail(data); }, error => { if (!off) setFailed(errText(error)); });
    return () => { off = true; };
  }, [crew, c.id, c.kind, c.need_id, c.asked, c.impact?.revision, attempt]);

  const result = c.column === "result";
  const need = detail?.need;
  const question = result ? c.title : need?.plain?.question || need?.title || need?.text || c.asked || subject(c.title);
  const raw = need && !need.plain?.question && need.text !== question ? need.note || need.text : "";
  const impact = c.impact?.reasons.filter(reason => reason !== "no recorded blocker").map(impactLabel).join(" · ");
  const kind = result ? "Result" : (need?.kind || c.need_kind) === "check" ? "Check" :
    (need?.kind || c.need_kind) === "decision" ? "Decision" : "Request";
  return <>
    <div className={t.meta}>
      <span className={kind === "Decision" ? t.decide : ""}>{tr(kind)}</span>
      <span>{crewLine(c.org, c.crew)}</span>
      {c.role && <span>{c.role}</span>}
    </div>
    <h2 className={t.q}>{question}</h2>
    {!result && c.impact && (impact || c.impact.until || (c.impact.affected?.length || 0) > 1) && <div className={t.meta}>
      {impact && <span>{impact}</span>}
      {c.impact.until && <time dateTime={c.impact.until}>{new Date(c.impact.until).toLocaleString(lang)}</time>}
      {(c.impact.affected?.length || 0) > 1 && <span>{c.impact.affected?.join(", ")}</span>}
    </div>}
    {failed ? (
      <p role="alert">{tr("Could not load this request.")} {failed} <button type="button" onClick={() => retry(x => x + 1)}>{tr("Retry")}</button></p>
    ) : !detail ? <Loading shape="card" /> : need ? <>
      <NeedBox key={need.id} n={need} crew={crew} reload={onDone} bare />
      {!result && raw && <details><summary>{tr("Request details")}</summary><p className={t.note}>{raw}</p></details>}
    </> : <>
      {detail.note && detail.note !== question && <p className={t.note}>{detail.note}</p>}
      {c.id && <MoreContext key={c.key} at={c.at} id={c.id} />}
    </>}
    {c.kind === "work" && c.title !== question && <details><summary>{tr("About this work")}</summary><p>{c.title}</p></details>}
  </>;
}
