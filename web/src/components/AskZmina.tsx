import { useEffect, useRef, useState } from "react";
import { post } from "../api";
import type { Place } from "../hooks/useHashState";
import type { BoardState } from "../types";
import { listOf } from "./Todo";
import css from "./AskZmina.module.css";

interface Fact {
  kind: string;
  crew?: string;
  role?: string;
  card?: string;
  title: string;
  detail: string;
}

interface Answer {
  now: string;
  source: "local" | "model" | "fallback";
  partial?: boolean;
  reply: string;
  facts: Fact[];
}

interface Props {
  open: boolean;
  onClose: () => void;
  place: Place;
  go: (change: Partial<Place>) => void;
  board: BoardState | null;
}

type Turn = { question: string; answer: Answer };

// The model can refer to a fact by number. Only the current board can turn that fact into a destination.
function Evidence({ fact: f, board, place, go }: Pick<Props, "board" | "place" | "go"> & { fact: Fact }) {
  const here = (o?: string) => !place.org || place.org === o;
  const card = f.card && board?.cards.find(c => c.key === f.card && here(c.org));
  const seat = !f.card && f.crew && f.role && board?.seats?.find(s => s.at === f.crew && s.role === f.role && here(s.org));
  const target: Partial<Place> | undefined = card
    ? card.column === "you" || card.column === "result"
      ? { view: "todo", list: listOf(card), item: card.key, card: "" }
      : { view: "board", card: card.key }
    : seat ? { view: "people", crew: seat.at, seat: seat.role, card: "" } : undefined;
  const content = <>
    <small>{[f.crew, f.role].filter(Boolean).join(" · ")}</small>
    <strong>{f.title}</strong>
    <span>{f.detail}</span>
  </>;
  return target
    ? <button className={css.fact} type="button" onClick={() => go(target)}>{content}<i aria-hidden="true">→</i></button>
    : <div className={css.fact}>{content}</div>;
}

// Mounted once per organization. No transcript is written to storage, the URL or a crew.
export function AskZmina({ open, onClose, place, go, board }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const log = useRef<HTMLDivElement>(null);
  const lastCard = useRef("");
  const current = useRef<AbortController | null>(null);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [draft, setDraft] = useState("");
  const [pending, setPending] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const busy = pending !== null;
  const card = place.view === "todo" ? place.item : place.card;
  const focus = card && board?.cards.find(c => c.key === card && (!place.org || c.org === place.org));

  async function ask(question: string) {
    if (current.current) return;
    const controller = new AbortController();
    current.current = controller;
    setFailed(false);
    setPending(question);
    if (question) setDraft("");
    const history = question ? turns.slice(-4).flatMap(t => [
      ...(t.question ? [{ who: "owner", text: t.question }] : []),
      { who: "zmina", text: [t.answer.reply, ...t.answer.facts.map(f => f.title)].join("\n") },
    ]) : [];
    try {
      const answer = await post<Answer>("api/ask", { org: place.org, card, text: question, history }, controller.signal);
      if (!controller.signal.aborted) setTurns(prev => [...prev.slice(-19), { question, answer }]);
    } catch {
      if (!controller.signal.aborted) {
        setFailed(true);
        if (question) setDraft(question);
      }
    } finally {
      if (current.current === controller) {
        current.current = null;
        setPending(null);
      }
    }
  }

  useEffect(() => () => current.current?.abort(), []);
  useEffect(() => {
    if (open) {
      dialog.current?.showModal();
      input.current?.focus({ preventScroll: true });
      if (lastCard.current !== card) {
        current.current?.abort();
        current.current = null;
      }
      if (!turns.length || lastCard.current !== card) void ask("");
      lastCard.current = card;
    }
  }, [open, card]);
  useEffect(() => {
    if (!open || !log.current) return;
    const el = log.current;
    const last = el.lastElementChild;
    if (pending || failed) el.scrollTop = el.scrollHeight;
    else if (last) el.scrollTop += last.getBoundingClientRect().top - el.getBoundingClientRect().top - 18;
  }, [open, turns, pending, failed]);

  const close = () => { onClose(); dialog.current?.close(); };
  const jump = (p: Partial<Place>) => { close(); go(p); };
  function clear() {
    current.current?.abort();
    current.current = null;
    setDraft("");
    setTurns([]);
    void ask("");
  }
  const questions = [
    ...(focus ? ["Why is this card here?"] : ["What’s blocked?"]),
    "What needs me first?", "Who is waiting?",
  ];

  return (
    <dialog ref={dialog} className={css.sheet} aria-label="Ask Zmina" onCancel={onClose}>
      <div className={css.head}>
        <div><h2>Ask Zmina</h2><small>{place.org || "All teams"} · Read only</small></div>
        <button type="button" onClick={clear}>Clear chat</button>
        <button type="button" aria-label="Close" title="Close (Esc)" onClick={close}>×</button>
      </div>
      <div className={css.log} ref={log} role="log" aria-label="Conversation">
        {turns.map(({ question, answer }, i) => <section key={i}>
          {question && <p className={css.owner} dir="auto">{question}</p>}
          <small>{answer.source === "model" ? "Zmina" : answer.source === "local" ? "Board overview" : "Claude unavailable · Board overview"}
            {" · "}{new Date(answer.now).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}
            {answer.partial && <b> · Partial view</b>}
          </small>
          <p dir="auto">{answer.reply}</p>
          {answer.facts.map((f, j) => <Evidence key={j} fact={f} board={board} go={jump} place={place} />)}
        </section>)}
        {pending && <p className={css.owner} dir="auto">{pending}</p>}
        {busy && <small role="status">{pending ? "Checking the board…" : "Reading current status…"}</small>}
        {failed && <p role="alert">Couldn’t read the board. Check the connection and try again.</p>}
      </div>
      <form className={css.foot} onSubmit={e => {
        e.preventDefault();
        if (draft.trim() && !busy) void ask(draft.trim());
      }}>
        {focus && <div className={css.focus}>Open card · {focus.title}</div>}
        <div className={css.prompts}>
          {turns.length <= 1 && questions.map(q => <button key={q} type="button" disabled={busy} onClick={() => {
            setDraft(q);
            input.current?.focus();
          }}>{q}</button>)}
          <button type="button" disabled={busy} onClick={() => void ask("")}>Refresh overview</button>
        </div>
        <div className={css.compose}>
          <textarea aria-label="Ask Zmina a question" ref={input} placeholder="Ask what’s going on…" rows={2} maxLength={1200}
            value={draft} readOnly={!!pending} onChange={e => setDraft(e.target.value)}
            onKeyDown={e => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                e.currentTarget.form?.requestSubmit();
              }
            }} />
          <button type="submit" disabled={!draft.trim() || busy}>Send</button>
        </div>
        <small>Send shares your question, recent chat and a short board summary with Claude. $0.40 budget per question.</small>
      </form>
    </dialog>
  );
}
