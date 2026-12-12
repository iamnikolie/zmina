import { useEffect, useRef, useState } from "react";
import { post } from "../api";
import type { Place } from "../hooks/useHashState";
import type { BoardState } from "../types";
import { destination } from "./CommandPalette";
import type { useBoardChanges } from "../hooks/useBoardChanges";
import { lang, tr } from "../i18n";
import { tip } from "../contextHelp";
import { factDetail, overview } from "../diagnosticText";
import css from "./AskZmina.module.css";

interface Fact {
  review?: boolean;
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
  night?: { crews: number; signals: number; incomplete: boolean };
}

export type AskMode = "ask" | "changes" | "night";
interface Props {
  initial?: AskMode;
  topic?: string;
  cardKey?: string;
  lost: boolean;
  changes: ReturnType<typeof useBoardChanges>;
  open: boolean;
  onClose: () => void;
  place: Place;
  go: (change: Partial<Place>) => void;
  board: BoardState | null;
}

type Turn = { question: string; answer: Answer };

// The model can refer to a fact by number. Only the current board can turn that fact into a destination.
function Evidence({ fact: f, compact, board, place, go }: Pick<Props, "board" | "place" | "go"> & { fact: Fact; compact?: boolean }) {
  const here = (o?: string) => !place.org || place.org === o;
  const card = f.card && board?.cards.find(c => c.key === f.card && here(c.org));
  const seat = !f.card && f.crew && f.role && board?.seats?.find(s => s.at === f.crew && s.role === f.role && here(s.org));
  const target: Partial<Place> | undefined = card
    ? destination(card)
    : seat ? { view: "people", crew: seat.at, seat: seat.role, card: "" } : undefined;
  const title = card && ["request", "check", "result"].includes(f.kind) ? card.title || f.title : f.card ? f.title : factDetail(f.title);
  const content = <>
    <small>{[f.crew, f.role].filter(Boolean).join(" · ")}</small>
    <strong>{title}</strong>
    {!compact && <span>{factDetail(f.detail)}</span>}
  </>;
  return target
    ? <button className={css.fact} data-review={f.review || undefined} type="button" onClick={() => go(target)}>{content}<i aria-hidden="true">→</i></button>
    : <div className={css.fact} data-review={f.review || undefined}>{content}</div>;
}

type Reading = Pick<Props, "board" | "place" | "go" | "lost">;

function Overnight({ board, place, go, lost }: Reading) {
  const [attempt, retry] = useState(0);
  const [answer, setAnswer] = useState<Answer>();
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    setAnswer(undefined);
    setFailed(false);
    post<Answer>("api/ask", { org: place.org, card: "", text: "" }, controller.signal).then(
      result => { if (!controller.signal.aborted) setAnswer(result); },
      () => { if (!controller.signal.aborted) setFailed(true); },
    );
    return () => controller.abort();
  }, [place.org, attempt, lost]);
  const night = answer?.night;
  const signals = answer?.facts.filter(f => f.review) || [];
  const incomplete = lost || failed || !night || night.incomplete;
  return <section className={css.reading}>
    <h3>{tr("Can I leave this until morning?")}</h3>
    {!answer && !failed ? <p role="status">{tr("Reading current status…")}</p> : <>
      <strong role="status" data-caution={incomplete || !!night?.signals}>
        {incomplete ? tr("Not enough current data to tell.") : night.signals
          ? tr("Review these signals before leaving.") : tr("No immediate blockers in the current snapshot.")}
      </strong>
      {night && <p>{tr("Teams checked")} {night.crews} · {tr("Signals")} {night.signals}</p>}
      {signals.map((f, j) => <Evidence key={j} fact={f} board={board} go={go} place={place} />)}
      {night && night.signals > signals.length && <p>{tr("Showing the highest priorities")} ({signals.length}/{night.signals})</p>}
      {answer && <small>{new Date(answer.now).toLocaleString(lang === "ru" ? "ru" : [])} · {tr("Current conditions only. Future limits and deadlines may change.")}</small>}
      <button type="button" onClick={() => retry(n => n + 1)}>{tr("Refresh overview")}</button>
    </>}
  </section>;
}

function Changes({ changes, board, go }: Pick<Props, "changes" | "board" | "go">) {
  if (!board) return <p role="status">{tr("Reading current status…")}</p>;
  if (!changes) return <p>{tr("First visit in this browser. Come back later to compare the board.")}</p>;
  const { at, added, changed, left } = changes;
  return <section className={css.reading}>
    <h3>{tr("What changed while I was away?")}</h3>
    <small>{tr("Since")} {new Date(at).toLocaleString(lang === "ru" ? "ru" : [])}</small>
    <p>{tr("New")} {added.length} · {tr("Changed")} {changed.length} · {tr("No longer on board")} {left}</p>
    {left > 0 && <small>{tr("Items can leave the board for several reasons. Completion is not assumed.")}</small>}
    {([...added, ...changed]).sort((a,b) => Number(b.column === "you") - Number(a.column === "you")).map(c =>
      <button type="button" key={c.key} className={css.fact} data-review={c.column === "you" || undefined} onClick={() => go(destination(c))}>
        <small>{added.includes(c) ? tr("New") : tr("Changed")} · {c.at} · {tr(({ you: "Todo", work: "In progress", queue: "Queued", done: "Done today", result: "Results" })[c.column])}</small>
        <strong>{c.title || c.id || c.key}</strong>
      </button>)}
  </section>;
}

// Mounted once per organization. No transcript is written to storage, the URL or a crew.
export function AskZmina({ open, onClose, place, go, board, cardKey, initial, changes, topic, lost }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const log = useRef<HTMLDivElement>(null);
  const lastCard = useRef("");
  const generated = useRef("");
  const current = useRef<AbortController | null>(null);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [draft, setDraft] = useState("");
  const [pending, setPending] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const busy = pending !== null;
  const [selected, setMode] = useState<AskMode>();
  const mode = selected || initial || "ask";
  const card = cardKey || (place.view === "todo" ? place.item : place.card);
  const chosenSeat = place.view === "people" && board?.seats?.find(s => s.at === place.crew && s.role === place.seat && (!place.org || s.org === place.org));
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
    if (!open) { setMode(undefined); return; }
    dialog.current?.showModal();
    const previous = generated.current;
    const prompt = topic ? (cardKey ? tr("Why is this card here?") : tr("What does this mean and what should I check?") + " " + tr(topic)) : "";
    generated.current = prompt;
    setDraft(prev => !prev || prev === previous ? prompt : prev);
  }, [open, initial, topic, cardKey]);
  useEffect(() => {
    if (open && mode === "ask") {
      input.current?.focus({ preventScroll: true });
      if (lastCard.current !== card) {
        current.current?.abort();
        current.current = null;
      }
      if (!turns.length || lastCard.current !== card) void ask("");
      lastCard.current = card;
    }
  }, [open, card, mode]);
  useEffect(() => {
    if (!open || !log.current) return;
    const el = log.current;
    const last = el.lastElementChild;
    if (pending || failed) el.scrollTop = el.scrollHeight;
    else if (last) el.scrollTop += last.getBoundingClientRect().top - el.getBoundingClientRect().top - 18;
  }, [open, turns, pending, failed, mode]);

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
    focus ? tr("Why is this card here?") : chosenSeat ? tr("What is happening with") + " " + chosenSeat.at + " " + chosenSeat.role + "?" : tr("What’s blocked?"),
    tr("What needs me first?"), tr("Who is waiting?"),
  ];

  return (
    <dialog ref={dialog} className={css.sheet} aria-label={tr("Ask Zmina")} onCancel={onClose}>
      <div className={css.head}>
        <div><h2>{tr("Ask Zmina")}</h2><small>{place.org || tr("All teams")} {tr("· Read only")}</small></div>
        {mode === "ask" && <button type="button" onClick={clear}>{tr("Clear chat")}</button>}
        <button type="button" aria-label={tr("Close")} title={tr("Close (Esc)")} onClick={close}>×</button>
      </div>
      <div className={css.modes} role="group" aria-label={tr("Overview")}>
        {(["ask", "changes", "night"] as const).map(m => <button key={m} data-mode={m} type="button" onClick={() => setMode(m)}
          aria-pressed={mode === m}>{tr(({ ask: "Ask", changes: "Since last visit", night: "Until morning" })[m])}</button>)}
      </div>
      {mode === "ask" && topic && !cardKey && <p className={css.tip}><strong>{tr(topic)}</strong> · {tip(topic)}</p>}
      {lost && <p role="alert" className={css.disconnected}>{tr("Connection lost. The last reading may be out of date.")}</p>}
      {open && mode !== "ask" && <div className={css.log}>
        {mode === "night" ? <Overnight go={jump} board={board} place={place} lost={lost} /> : <Changes changes={changes} board={board} go={jump} />}
      </div>}
      {mode === "ask" && <>
      <div className={css.log} ref={log} role="log" aria-label={tr("Conversation")}>
        {turns.map(({ question, answer }, i) => <section key={i}>
          {question && <p className={css.owner} dir="auto">{question}</p>}
          <small>{answer.source === "model" ? tr("Zmina") : answer.source === "local" ? tr("Board overview") : tr("Claude unavailable · Board overview")}
            {" · "}{new Date(answer.now).toLocaleTimeString(lang === "ru" ? "ru" : [], { hour: "2-digit", minute: "2-digit" })}
            {answer.partial && <b> {tr("· Partial view")}</b>}
          </small>
          <p dir="auto">{answer.source === "model" ? answer.reply : overview(answer.reply)}</p>
          {answer.facts.filter(f => answer.source === "model" || !["off", "idle", "busy"].includes(f.kind)).map((f, j) => <Evidence key={j} fact={f} compact={!!f.card && turns.slice(0, i).some(t => t.answer.facts.some(old => old.card === f.card && old.detail === f.detail))} board={board} go={jump} place={place} />)}
        </section>)}
        {pending && <p className={css.owner} dir="auto">{pending}</p>}
        {busy && <small role="status">{pending ? tr("Checking the board…") : tr("Reading current status…")}</small>}
        {failed && <p role="alert">{tr("Couldn’t read the board. Check the connection and try again.")}</p>}
      </div>
      <form className={css.foot} onSubmit={e => {
        e.preventDefault();
        if (draft.trim() && !busy) void ask(draft.trim());
      }}>
        {chosenSeat && !focus && <div className={css.focus}>{chosenSeat.at} · {chosenSeat.role}</div>}
        {focus && <div className={css.focus}>{tr("Open card ·")} {focus.title}</div>}
        <div className={css.prompts}>
          {turns.length <= 1 && questions.map(q => <button key={q} type="button" disabled={busy} onClick={() => {
            setDraft(q);
            input.current?.focus();
          }}>{q}</button>)}
          <button type="button" disabled={busy} onClick={() => void ask("")}>{tr("Refresh overview")}</button>
        </div>
        <div className={css.compose}>
          <textarea aria-label={tr("Ask Zmina a question")} ref={input} placeholder={tr("Ask what’s going on…")} rows={2} maxLength={1200}
            value={draft} readOnly={!!pending} onChange={e => setDraft(e.target.value)}
            onKeyDown={e => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                e.currentTarget.form?.requestSubmit();
              }
            }} />
          <button type="submit" disabled={!draft.trim() || busy}>{tr("Send")}</button>
        </div>
        <small>{tr("Send shares your question, recent chat and a short board summary with Claude. $0.40 budget per question.")}</small>
      </form></>}
    </dialog>
  );
}
