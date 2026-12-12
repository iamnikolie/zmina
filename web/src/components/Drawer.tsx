// The panel: an open card covers the whole field left of the session. Its head leads with the person the card is with.
// A card opens to what was asked and what it needs of the owner, said plainly, with the talk with its role open under
// it; a work opens to its page (WorkPanel).
import { tr } from "../i18n";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { errText, get } from "../api";
import { ago, crewLine, place, subject, took, when } from "../format";
import { useMinute } from "../hooks/useMinute";
import type { Card, CardInfo, SeatState, TaskStory } from "../types";
import css from "./Drawer.module.css";
import { Face, useSeat } from "./Face";
import { Loading } from "./Loading";
import { Row } from "./Row";
import { Question } from "./Question";
import { NeedBox, WorkPanel } from "./WorkPanel";

interface Props {
  card: Card;
  self: string;
  onClose: () => void;
  onAsk: () => void;
}

export function Drawer(props: Props) {
  return (
    <aside className={css.drawer} aria-label={tr("Work")}>
      {props.card.kind === "work" ? <WorkPanel {...props} /> : <CardPanel {...props} />}
    </aside>
  );
}

// Head is a panel's head: a small line over the title, the person the card is with, what else it says, the close button.
export function Head({ small, title, person, meta, onClose, onAsk }: { small: ReactNode; title: ReactNode; person?: ReactNode; meta?: ReactNode; onAsk: () => void; onClose: () => void }) {
  return (
    <header className={css.head}>
      <div className={css.id}>{small}</div>
      <h2>{title}</h2>
      {person}
      {meta && <div className={css.meta}>{meta}</div>}
      <div className={css.actions}>
        <button type="button" className={css.ask} onClick={onAsk} aria-haspopup="dialog">{tr("Ask Zmina")}</button>
        <button type="button" className={css.close} aria-label={tr("Close")} title={tr("Close (Esc)")} onClick={onClose}>
          ×
        </button>
      </div>
    </header>
  );
}

export const away = (c: Card, self: string) => (c.node && place(c.node) !== place(self) ? place(c.node) : "");

// STATE_WORDS are what a role is doing, as the panel says it.
const STATE_WORDS: Record<SeatState, string> = { work: "at work", you: "waits on you", idle: "idle", off: "off" };

// roleOf is the role a card is with: a task's or a talk's, a work's first of its roles at work; none, none.
export const roleOf = (c: Card) => (c.kind === "work" ? c.roles?.[0] : c.role);

// Person is who the card is with: the role's face, its name over what it is doing now, for how long, and where it is.
export function Person({ card: c, role, self }: { card: Card; role: string; self: string }) {
  const seat = useSeat(c.at, role);
  const now = useMinute();
  const state = seat?.state;
  return (
    <div className={css.person}>
      <Face seat={seat || { role }} size={56} state={state} />
      <div className={css.who}>
        <span className={css.name}>{role}</span>
        <span className={css.line}>
          {state && <span className={css[state]}>{tr(STATE_WORDS[state])}</span>}
          {seat?.since && <> · {ago(seat.since, now)}</>}
          <span className={css.crew}>
            {state ? " · " : ""}
            {[crewLine(c.org, c.crew), away(c, self)].filter(Boolean).join(" · ")}
          </span>
        </span>
      </div>
    </div>
  );
}

function Section({ name, text, need }: { name: string; text?: string; need?: boolean }) {
  if (!text) return null;
  return (
    <section className={`${css.sec} ${need ? css.need : ""}`}>
      <h3>{name}</h3>
      <div className={css.text}>{text}</div>
    </section>
  );
}

// Asked is the text a card was given, open: four lines, the rest behind "Show all".
function Asked({ name, text }: { name: string; text: string }) {
  const [all, setAll] = useState(false);
  const [over, setOver] = useState(false);
  const el = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const e = el.current;
    if (!e || all) return;
    const check = () => setOver(e.scrollHeight > e.clientHeight + 1);
    check();
    const ro = new ResizeObserver(check);
    ro.observe(e);
    return () => ro.disconnect();
  }, [text, all]);
  return (
    <section className={css.asked}>
      <h3>{name}</h3>
      <div ref={el} className={`${css.askedText} ${all ? "" : css.clamp}`}>
        {text}
      </div>
      {over && !all && (
        <button type="button" className={css.more} onClick={() => setAll(true)}>
          {tr("Show all")}
        </button>
      )}
    </section>
  );
}

// Talk is the talk with the card's role, open under the card. While nothing is said in it the panel shows the person, not
// the talk's grey line: the frame is of this page's own origin, so what it holds is read (not changed) to know.
function Talk({ src, role, card: c }: { src: string; role: string; card: Card }) {
  const seat = useSeat(c.at, role);
  const frame = useRef<HTMLIFrameElement>(null);
  const stop = useRef<() => void>(undefined);
  const [bare, setBare] = useState<{ top: number; height: number } | null>(null);
  useEffect(() => () => stop.current?.(), []);
  const watch = () => {
    stop.current?.();
    const win = frame.current?.contentWindow;
    const doc = win?.document;
    const conv = doc?.getElementById("conversation");
    const msgs = doc?.getElementById("messages");
    const none = doc?.getElementById("empty-chat");
    if (!win || !conv || !msgs || !none) return;
    const read = () => {
      const empty = msgs.childElementCount === 0 && !none.hidden && none.dataset.empty === "true";
      const r = conv.getBoundingClientRect();
      setBare(empty ? { top: r.top, height: r.height } : null);
    };
    read();
    const mo = new MutationObserver(read);
    mo.observe(msgs, { childList: true });
    mo.observe(none, { attributes: true, childList: true, characterData: true, subtree: true });
    win.addEventListener("resize", read);
    stop.current = () => {
      mo.disconnect();
      win.removeEventListener("resize", read);
    };
  };
  const state = seat?.state;
  const busy = state === "work";
  return (
    <div className={css.talk}>
      <iframe ref={frame} className={css.frame} src={src} title={tr("Talk with") + " " + role} onLoad={watch} />
      {bare && state && state !== "off" && (
        <div className={css.empty} style={{ top: bare.top, height: bare.height }}>
          <Face seat={seat} size={64} state={state} />
          <p className={css.emptyHead}>
            {role}{" "}
            {tr(c.asks?.role === role ? "asks you a question" : busy ? (c.column === "work" ? "is at work on this" : "is at work") : state === "you" ? "waits on you" : "is free")}
          </p>
          <p className={css.emptyHint}>
            {tr(c.asks?.role === role ? "Answer above or write your own reply here." : busy ? "Your message will be read after the current turn." : "Write here for an immediate reply.")}
          </p>
        </div>
      )}
    </div>
  );
}

function CardPanel({ card: c, self, onClose, onAsk }: Props) {
  const [info, setInfo] = useState<CardInfo | null>(null);
  const [failed, setFailed] = useState("");
  const [receipt, setReceipt] = useState("");
  const title = subject(c.title);
  // A finished task also tells its story; one the board no longer has (People opens the week's) is read from it alone.
  const finished = c.column === "done" && c.kind === "task" && !!c.id;
  const [story, setStory] = useState<TaskStory | null>(null);
  useEffect(() => {
    let active = true;
    setFailed("");
    const accept = (data: CardInfo) => {
      if (!active) return;
      if (c.need_id && data.needs?.id !== c.need_id) {
        setFailed(tr("The question changed. Refresh its details."));
        return;
      }
      setInfo(data);
    };
    const board = get<CardInfo>("api/board/card", { at: c.at, id: c.id || "" });
    if (!finished) {
      board.then(accept, (e) => active && setFailed(errText(e)));
      return () => { active = false; };
    }
    const told = get<TaskStory>("api/task", { crew: c.at, id: c.id || "" }).then(
      (s) => (active && setStory(s), s),
      () => null,
    );
    board.then(accept, async (e) => {
      const s = await told;
      if (!active) return;
      if (!s) return setFailed(errText(e));
      const t = s.task;
      setInfo({ kind: "task", id: t.id, title: t.title || t.asked, asked: t.asked, note: t.closed?.note || t.note, url: t.url, talk: { crew: c.at, role: t.role } });
    });
    return () => { active = false; };
  }, [c.at, c.id, c.need_id, c.impact?.revision, finished]);
  // Keep the embedded chat mounted during edits, but never offer the previous question's controls.
  useEffect(() => {
    setInfo(old => old?.needs ? { ...old, needs: null } : old);
    if (c.need_id) setReceipt("");
  }, [c.need_id, c.impact?.revision]);

  const n = info?.needs;
  const need = n
    ? [n.note || n.text, n.rec ? tr("Recommended") + " · " + n.rec + (n.reason ? " — " + n.reason : "") : "", n.options?.length ? tr("Options") + " · " + n.options.join(" · ") : ""]
        .filter(Boolean)
        .join("\n\n")
    : "";
  const t = info?.talk;
  const seat = useSeat(c.at, t?.role);
  const talkSrc = () => {
    const q: Record<string, string> = { embed: "1", node: t!.node || "", crew: t!.crew, role: t!.role };
    if (c.org) q.org = c.org;
    if (seat?.face) q.face = String(seat.face);
    if (info!.kind !== "talk" && info!.id) {
      q.about = info!.id;
      q.about_title = info!.title || "";
    }
    return "chat.html?" + new URLSearchParams(q);
  };
  const role = roleOf(c);
  const talk = info?.kind === "talk";
  const asked = (talk ? info?.title : info?.asked) || "";
  // What it was asked shows open unless a plain record already said it above; then it stays in the fold.
  const open = !!info && !n && !!asked && asked.trim() !== title.trim();

  return (
    <>
      <Head
        small={c.kind === "task" ? c.id : tr(c.kind === "talk" ? "talk" : c.need_kind || n?.kind || "request")}
        title={title}
        person={role && <Person card={c} role={role} self={self} />}
        meta={
          role ? undefined : (
            <>
              <span>{crewLine(c.org, c.crew)}</span>
              {away(c, self) && <span>{away(c, self)}</span>}
            </>
          )
        }
        onAsk={onAsk}
        onClose={onClose}
      />
      <div className={`${css.body} ${css.col} ${t?.role ? css.short : ""}`}>
        {failed ? (
          <p className={css.wait}>{tr("Could not read it")} · {failed}</p>
        ) : !info ? (
          <Loading />
        ) : (
          <>
            {c.asks && <Question asks={c.asks} />}
            {receipt && <p className={css.receipt} role="status">{receipt}</p>}
            {n && !receipt && (
              <div className={css.plain}>
                {info.kind !== "ask" && <Row name={tr("From you")} text={n.plain?.question || n.title || n.text} className={css.need} />}
                <NeedBox n={n} crew={c.need_at || c.at} reload={setReceipt} bare />
              </div>
            )}
            {open && <Asked name={tr(talk ? "The line it is on" : "What it is asked to do")} text={asked} />}
            {story && <Story s={story} />}
            {(need || (!open && asked && asked.trim() !== title.trim()) || info.note || info.url) && (
              <details className={css.raw}>
                <summary>{tr("For the roles")}</summary>
                <Section name={tr("Asked of you")} text={need} />
                {!open && asked.trim() !== title.trim() && <Section name={tr(talk ? "The line it is on" : "As written for the role")} text={asked} />}
                <Section name={tr("Latest note")} text={info.note} />
                {info.url && (
                  <p className={css.link}>
                    <a href={info.url} target="_blank" rel="noopener">
                      {info.url}
                    </a>
                  </p>
                )}
              </details>
            )}
          </>
        )}
      </div>
      {info && t?.role && <Talk src={talkSrc()} role={t.role} card={c} />}
    </>
  );
}

// Story is how a finished task went: what came of it (its result and closing word), each step it took and what it cost.
function Story({ s }: { s: TaskStory }) {
  const result = Object.entries(s.result?.values || {}).filter(([, v]) => v.trim());
  const closing = s.task.closed?.note;
  const steps = [...(s.log || [])].sort((a, b) => a.ts.localeCompare(b.ts));
  const t = s.task;
  const took_ = t.closed?.at && t.created ? took(Math.max(0, Math.round((new Date(t.closed.at).getTime() - new Date(t.created).getTime()) / 1000))) : "";
  return (
    <>
      <p className={css.outcome}>
        <b className={t.state === "done" ? css.okWord : ""}>{tr(t.state)}</b>
        {s.cost && <span title={s.cost}>{s.cost.split(" · ")[0].replace(" API-equivalent", "")}</span>}
        {took_ && <span>{took_} {tr("from start to close")}</span>}
      </p>
      {(result.length > 0 || closing) && (
        <section className={css.asked}>
          <h3>{tr("What came of it")}</h3>
          {result.map(([k, v]) => (
            <div key={k} className={css.result}>
              <b>{k.replace(/_/g, " ")}</b>
              <p>{chips(v)}</p>
            </div>
          ))}
          {closing && !result.length && <p className={css.result}>{chips(closing)}</p>}
        </section>
      )}
      {steps.length > 0 && (
        <details className={css.raw}>
          <summary>{tr("How it went")} ({steps.length})</summary>
          <ol className={css.steps}>
            {steps.map((e, i) => (
              <li key={i}>
                <span className={css.stepAt}>{when(e.ts)}</span>
                <span className={css.stepWho}>{e.role || e.by || ""}</span>
                <span className={css.stepWhat}>{chips(e.detail || e.event)}</span>
              </li>
            ))}
          </ol>
        </details>
      )}
    </>
  );
}

// chips sets commit ids in prose apart as mono chips: a run of 7 to 40 hex characters with a digit in it.
function chips(text: string): ReactNode[] {
  return text.split(/\b((?=[0-9a-f]*\d)[0-9a-f]{7,40})\b/).map((part, i) => (i % 2 ? <code key={i} className={css.chip}>{part}</code> : part));
}
