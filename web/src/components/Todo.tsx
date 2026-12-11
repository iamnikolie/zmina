// Todo: what waits on the owner, one at a time, to be cleared fast. Each card says the question plainly with its answers
// (yes, an offered one, yes or no, seen, or his words); an answer moves on to the next. A card goes to the session by its
// button or by dragging it there, to ask about it before answering. ← and → move between them.
import { type DragEvent, useCallback, useEffect, useMemo, useState } from "react";
import { errText, get } from "../api";
import { crewLine, subject } from "../format";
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
  onAsk: (c: Card) => void;
  onOpen: (c: Card) => void;
  onDrag: () => void;
}

const KIND_WORDS: Record<string, string> = { work: "work waits on you", task: "a role waits on you", ask: "question" };

export function Todo({ cards, ready, onAsk, onOpen, onDrag }: Props) {
  // Answered here: hidden at once, before the board drops them.
  const [gone, setGone] = useState<Set<string>>(new Set());
  const [results, setResults] = useState(false);
  const requests = useMemo(() => cards.filter((c) => c.column === "you" && !gone.has(c.key)), [cards, gone]);
  const receipts = useMemo(() => cards.filter((c) => c.column === "result" && !gone.has(c.key)), [cards, gone]);
  const list = results ? receipts : requests;
  const [at, setAt] = useState("");
  const i = Math.max(0, list.findIndex((c) => c.key === at));
  const c = list[i];

  const move = useCallback((d: number) => list.length && setAt(list[(i + d + list.length) % list.length].key), [list, i]);
  // The card in front of him, told to the session.
  const said = c ? JSON.stringify({ at: i + 1, of: list.length, card: screenCard(c) }) : "";
  useEffect(() => tell({ todo: said ? JSON.parse(said) : undefined }), [said]);
  useEffect(() => () => tell({ todo: undefined }), []);
  const cid = c ? c.id || c.key : "";
  // After the page's own step to the Todo view, which its effect says after this one.
  useEffect(() => {
    if (!cid) return;
    const t = window.setTimeout(() => step("Todo card " + cid));
    return () => clearTimeout(t);
  }, [cid]);

  const done = useCallback(() => {
    if (!c) return;
    const next = list[i + 1] || list[i - 1];
    setGone((g) => new Set(g).add(c.key));
    setAt(next ? next.key : "");
  }, [c, list, i]);

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (el.closest("input, textarea, .xterm")) return;
      if (e.key === "ArrowRight") move(1);
      if (e.key === "ArrowLeft") move(-1);
    };
    addEventListener("keydown", key);
    return () => removeEventListener("keydown", key);
  }, [move]);

  if (!ready)
    return (
      <div className={t.todo}>
        <Loading shape="card" />
      </div>
    );
  const switcher = (
    <div role="group" aria-label="Todo lists" className={t.tabs}>
      <button type="button" aria-pressed={!results} onClick={() => setResults(false)}>Requests {requests.length}</button>
      <button type="button" aria-pressed={results} onClick={() => setResults(true)}>Results {receipts.length}</button>
    </div>
  );
  if (!c) return (
    <div className={t.todo}>
      {switcher}
      <p className={t.empty}>{results ? "No unread results." : "Nothing waits on you."}</p>
    </div>
  );

  const drag = (e: DragEvent) => {
    e.dataTransfer.setData("application/x-zmina-card", c.key);
    e.dataTransfer.setData("text/plain", cardRef(c));
    e.dataTransfer.effectAllowed = "copy";
    onDrag();
  };

  return (
    <div className={t.todo}>
      {switcher}
      <div className={t.bar}>
        <button type="button" onClick={() => move(-1)} aria-label="Previous">
          ←
        </button>
        <span className={t.count}>
          {i + 1} <span>of</span> {list.length}
        </span>
        <button type="button" onClick={() => move(1)} aria-label="Next">
          →
        </button>
        <div className={t.dots} aria-hidden="true">
          {list.slice(0, 60).map((x, k) => (
            <button key={x.key} type="button" tabIndex={-1} className={`${k === i ? t.on : ""} ${x.decide || x.kind !== "ask" ? t.dec : ""}`} onClick={() => setAt(x.key)} />
          ))}
        </div>
      </div>
      <article key={c.key} className={t.card} draggable onDragStart={drag}>
        <TodoCard c={c} onDone={done} />
        <div className={t.foot}>
          <button type="button" onClick={() => onAsk(c)} title="Name it in the session, to ask about it">
            Ask in the session
          </button>
          {c.result_of ? (
            <button type="button" onClick={() => onOpen({ ...c, key: c.at + "/" + c.result_of, id: c.result_of, kind: "work", column: "done" })}>
              Open work
            </button>
          ) : c.column !== "result" && <button type="button" onClick={() => onOpen(c)}>Open on the board</button>}
          <span className={t.hint}>or drag the card to the session · ← → to move</span>
        </div>
      </article>
    </div>
  );
}

// TodoCard reads what the card asks: an ask's own question, a work's first open ask, a waiting task's need.
function TodoCard({ c, onDone }: { c: Card; onDone: () => void }) {
  const [need, setNeed] = useState<Need | null>(null);
  const [about, setAbout] = useState("");
  const [note, setNote] = useState("");
  const [failed, setFailed] = useState("");
  const [read, setRead] = useState(false);

  useEffect(() => {
    let off = false;
    const fin = () => !off && setRead(true);
    if (c.kind === "work") {
      get<WorkPage>("api/work", { crew: c.at, id: c.id || "" }).then(async (p) => {
        if (off) return;
        setAbout(p.plain?.gets || p.work.title);
        let n: Need | null = p.needs[0] || null;
        // A work set to wait on one of the owner's asks names it (A-n): that ask is the question.
        const ask = !n && (c.asked || p.status.now || "").match(/\bA-\d+\b/);
        let answered = false;
        if (ask) {
          const x = await get<CardInfo>("api/board/card", { at: c.at, id: ask[0] }).catch(() => null);
          n = x?.needs || null;
          answered = !x;
        }
        if (off) return;
        setNeed(n);
        setNote(n ? "" : answered ? "Its question is answered already; the work waits for the team to move it on." : c.asked || p.status.now);
        fin();
      }, (e) => !off && (setFailed(errText(e)), fin()));
    } else {
      get<CardInfo>("api/board/card", { at: c.at, id: c.id || "" }).then((x) => {
        if (off) return;
        setNeed(x.needs || null);
        setNote(x.needs ? "" : x.note || x.asked || "");
        fin();
      }, (e) => !off && (setFailed(errText(e)), fin()));
    }
    return () => {
      off = true;
    };
  }, [c.at, c.id, c.kind, c.asked]);

  const result = c.column === "result";
  const q = result ? c.title : need?.plain?.question || need?.title || need?.text || (c.kind === "ask" ? c.title : c.asked) || subject(c.title);
  // No plain text yet: the role's words stand open under the title.
  const raw = need && !need.plain?.question && need.text && need.text !== q ? need.note || need.text : "";
  return (
    <>
      <div className={t.meta}>
        <span className={c.decide || c.kind !== "ask" ? t.decide : ""}>{result ? "result" : c.kind === "ask" ? (c.decide ? "decide" : "look") : KIND_WORDS[c.kind]}</span>
        <span>{crewLine(c.org, c.crew)}</span>
        {c.role && <span>{c.role}</span>}
      </div>
      {about && <p className={t.about}>{about}</p>}
      <h2 className={t.q}>{q}</h2>
      {failed ? (
        <p className={t.empty}>Could not read it: {failed}</p>
      ) : !read ? (
        <Loading shape="card" />
      ) : need ? (
        <>
          {!result && raw && <p className={t.note}>{raw}</p>}
          <NeedBox n={need} crew={c.at} reload={onDone} bare />
        </>
      ) : (
        <>
          {note && note !== q && <p className={t.note}>{note}</p>}
          {c.id && <MoreContext key={c.key} at={c.at} id={c.id} />}
        </>
      )}
    </>
  );
}
