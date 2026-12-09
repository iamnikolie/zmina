// A work's page: what changes and why, the done check, what happens now and what it asks of the owner (answered here),
// the works it is made of, every step in order (when, who, how long, what it cost, what it handed over), totals. A part
// opens in place under its row, as a branch of a tree; the totals stand in the head.
import { useCallback, useEffect, useState } from "react";
import { errText, get, post } from "../api";
import { clock, crewLine, money, took, when } from "../format";
import type { Card, Need, Part, Step, WorkPage } from "../types";
import { away, Head } from "./Drawer";
import css from "./Drawer.module.css";
import { Row } from "./Explain";
import { Mark, type MarkKind } from "./Mark";
import w from "./WorkPanel.module.css";

const STATE_WORDS: Record<string, string> = { going: "going", waiting: "waiting", done: "done", dropped: "dropped" };
const HANDOFF_WORDS: Record<string, string> = {
  summary: "Summary",
  done: "Done",
  remaining: "Left",
  open_questions: "Open questions",
  artifacts: "Result is in",
  next_step: "Next",
};

export function WorkPanel({ card: c, self, onClose }: { card: Card; self: string; onClose: () => void }) {
  const [round, setRound] = useState(0);
  const { page, failed } = useWork(c.at, c.id || "", round);
  const reload = useCallback(() => setRound((r) => r + 1), []);
  const st = page?.status;
  return (
    <>
      <Head
        small="work"
        title={page?.work.title || c.title}
        meta={
          <>
            {st && <span className={`${w.state} ${w[st.state] || ""}`}>{STATE_WORDS[st.state] || st.state}</span>}
            <span>{crewLine(c.org, c.crew)}</span>
            {away(c, self) && <span>{away(c, self)}</span>}
            {page && <span className={w.headTot}>{total(page)}</span>}
          </>
        }
        onClose={onClose}
      />
      <div className={css.body}>
        {failed ? (
          <p className={css.wait}>Could not read it: {failed}</p>
        ) : !page ? (
          <p className={css.wait}>reading…</p>
        ) : (
          <WorkBody page={page} reload={reload} />
        )}
      </div>
    </>
  );
}

// useWork reads a work's page; round asks again.
function useWork(at: string, id: string, round = 0) {
  const [page, setPage] = useState<WorkPage | null>(null);
  const [failed, setFailed] = useState("");
  useEffect(() => {
    let gone = false;
    setFailed("");
    get<WorkPage>("api/work", { crew: at, id }).then(
      (p) => !gone && setPage(p),
      (e) => !gone && setFailed(errText(e)),
    );
    return () => {
      gone = true;
    };
  }, [at, id, round]);
  return { page, failed };
}

// total is a work's totals with its parts: 9 steps · 34m · $21.75.
const total = (p: WorkPage) =>
  [p.totals.steps + " steps", took(p.totals.took), p.totals.cost ? money(p.totals.cost) : "cost not known"].join(" · ");

// WorkBody is a work's page under its head, short: what it is at now, what it asks of the owner, what went out and its
// parts (a part opens in place under its row, as a branch of the tree). Why, the done check and every step with its
// handoff are folded under Details; a step opens to its handoff.
function WorkBody({ page, reload, part }: { page: WorkPage; reload: () => void; part?: boolean }) {
  const st = page.status;
  const now = st.now + (st.state === "waiting" && st.waits_on && st.waits_on !== "owner" ? " (waits on " + (st.waits_what || st.waits_on) + ")" : "");
  return (
    <>
      <div className={css.plain}>
        <Row name="Now" text={now} />
        {page.work.closed && (
          <Row
            name="Closed"
            text={(page.work.closed.state === "done" ? "done" : "dropped") + " " + when(page.work.closed.at) + (page.work.closed.note ? " — " + page.work.closed.note : "")}
          />
        )}
      </div>
      {page.needs.length > 0 && (
        <section className={`${css.sec} ${css.need}`}>
          <h3>From you</h3>
          {page.needs.map((n) => (
            <NeedBox key={n.id} n={n} crew={page.crew} reload={reload} />
          ))}
        </section>
      )}
      {!!page.work.out?.length && (
        <section className={css.sec}>
          <h3>Went out</h3>
          <ul className={w.out}>
            {page.work.out.map((o, i) => (
              <li key={i}>
                <span className={w.when}>{when(o.at)}</span>
                <span>
                  {o.what} → {o.to}
                </span>
                <span className={w.yesBy}>your yes{o.answer ? ": " + o.answer : ""}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {page.parts.length > 0 && (
        <section className={css.sec}>
          <h3>
            Made of ({st.parts_done}/{st.parts} done)
          </h3>
          <div className={w.parts}>
            {page.parts.map((q) => (
              <PartRow key={q.id} p={q} crew={page.crew} />
            ))}
          </div>
        </section>
      )}
      <details className={w.more}>
        <summary>
          Details <span>why, done when, {page.steps.length} {page.steps.length === 1 ? "step" : "steps"}</span>
          {part && <span className={w.moreTot}>{total(page)}</span>}
        </summary>
        <div className={css.plain}>
          <Row name="Why" text={page.work.why} />
          <Row name="Done when" text={page.work.done_when} />
        </div>
        {page.steps.length ? (
          <ol className={w.steps}>
            {page.steps.map((x, i) => (
              <StepRow key={i} st={x} />
            ))}
          </ol>
        ) : (
          <p className={css.wait}>No step yet.</p>
        )}
      </details>
    </>
  );
}

// NeedBox is one thing the work asks of the owner, with the answers it can take: the recommended one, the offered ones,
// or his own words.
function NeedBox({ n, crew, reload }: { n: Need; crew: string; reload: () => void }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const send = async (action: "yes" | "answer", answer = "") => {
    setBusy(true);
    setSaid("sending…");
    try {
      await post("api/todo", { crew, id: n.id, action, text: answer });
      setSaid("sent");
      setTimeout(reload, 400);
    } catch (e) {
      setSaid("not sent: " + errText(e));
      setBusy(false);
    }
  };
  const answer = () => text.trim() && send("answer", text.trim());
  return (
    <div className={w.need}>
      <p className={w.needT}>{n.title || n.text}</p>
      {n.title && n.text && n.text !== n.title && (
        <details className={w.needMore}>
          <summary>more</summary>
          <p className={w.needX}>{n.note || n.text}</p>
        </details>
      )}
      {n.rec && <p className={w.needR}>Recommended: {n.rec + (n.reason ? " — " + n.reason : "")}</p>}
      <div className={w.needA}>
        {n.rec && (
          <button type="button" className={w.yes} disabled={busy} title="Take the recommendation" onClick={() => send("yes")}>
            Yes
          </button>
        )}
        {(n.options || []).map((o) => (
          <button key={o} type="button" disabled={busy} onClick={() => send("answer", o)}>
            {o}
          </button>
        ))}
        <input
          className={w.ans}
          type="text"
          placeholder="Your answer"
          aria-label="Your answer"
          value={text}
          disabled={busy}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && answer()}
        />
        <button type="button" disabled={busy} onClick={answer}>
          Answer
        </button>
        <span className={w.needS}>{said}</span>
      </div>
    </div>
  );
}

const partMark = (p: Part): MarkKind =>
  p.status.state === "done" ? "done" : p.status.state === "waiting" ? (p.status.waits_on === "owner" ? "you" : "queue") : "work";

function PartRow({ p, crew }: { p: Part; crew: string }) {
  const [open, setOpen] = useState(false);
  const n = p.status.steps + p.status.parts;
  return (
    <div className={open ? w.branch : ""}>
      <button type="button" className={`${w.part} ${open ? w.partOpen : ""}`} aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className={w.caret} aria-hidden="true">
          {open ? "▾" : "▸"}
        </span>
        <Mark kind={partMark(p)} className={w.partMark} />
        <span className={w.partT}>{p.title}</span>
        <span className={w.partN}>{p.status.now || ""}</span>
        <span className={w.partM}>
          {n ? p.status.steps_done + p.status.parts_done + "/" + n : ""}
          {p.totals?.cost ? " · " + money(p.totals.cost) : ""}
        </span>
      </button>
      {open && <PartPage at={p.crew || crew} id={p.id} />}
      {!open && !!p.parts?.length && (
        <div className={w.kids}>
          {p.parts.map((k) => (
            <PartRow key={k.id} p={k} crew={p.crew || crew} />
          ))}
        </div>
      )}
    </div>
  );
}

// PartPage is a part's own page, open under its row.
function PartPage({ at, id }: { at: string; id: string }) {
  const [round, setRound] = useState(0);
  const { page, failed } = useWork(at, id, round);
  return (
    <div className={w.kidPage}>
      {failed ? (
        <p className={css.wait}>Could not read it: {failed}</p>
      ) : !page ? (
        <p className={css.wait}>reading…</p>
      ) : (
        <WorkBody page={page} reload={() => setRound((r) => r + 1)} part />
      )}
    </div>
  );
}

// StepRow is one step on one line (when, who, what, how long, what it cost); it opens to what it handed over.
function StepRow({ st }: { st: Step }) {
  const kind =
    st.kind === "review" ? "review" + (st.verdict ? ": " + (st.verdict === "accept" ? "ok" : "back") : "") : st.kind === "verify" ? "check of a review" : "";
  const end = st.end ? " – " + (new Date(st.end).toDateString() === new Date(st.start).toDateString() ? clock(st.end) : when(st.end)) : " – now";
  const h = st.handoff;
  const keys = h ? (st.keys?.length ? st.keys : Object.keys(h)).filter((k) => (h[k] || "").trim()) : [];
  const note = (st.state === "open" || st.state === "waiting") && st.note ? st.note : "";
  const line = (
    <div className={w.stepH}>
      <span className={w.when}>{when(st.start) + end}</span>
      <span className={w.role}>{st.role}</span>
      <span className={w.stepT}>{(kind ? kind + " · " : "") + st.title}</span>
      <span className={w.when}>{took(st.took)}</span>
      <span className={w.cost}>{st.cost ? money(st.cost) : ""}</span>
    </div>
  );
  const cls = `${w.step} ${st.kind === "review" ? w.review : ""} ${w["s-" + st.state] || ""}`;
  if (!keys.length && !note) return <li className={cls}>{line}</li>;
  return (
    <li className={cls}>
      <details>
        <summary>{line}</summary>
        {keys.length > 0 ? (
          <dl className={w.hand}>
            {keys.map((k) => (
              <div key={k} className={w.handRow}>
                <dt>{HANDOFF_WORDS[k] || k.replace(/_/g, " ")}</dt>
                <dd>{h![k]}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <p className={w.stepN}>{note}</p>
        )}
      </details>
    </li>
  );
}
