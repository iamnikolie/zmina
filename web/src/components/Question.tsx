import { tr } from "../i18n";
// Question is the question a card's role stands at on its own screen, said whole in the card's panel with each choice
// on a button, the recommended one first. A question the role asked (AskUserQuestion) is read whole from its talk, every
// part of it; one press answers a one-part question, a question of several parts is sent once each part has its answer.
// Without that reading the screen's own question and choices are pressed one at a time. The answer goes as the chat
// page sends it (chat/action, on the node the role runs on), and the card goes once the question leaves the screen.
import { useEffect, useState } from "react";
import { errText, get, post } from "../api";
import type { Asking, ChatQuestion } from "../types";
import css from "./Question.module.css";

const REC = /\s*\(Recommended\)\s*$/;

// byRec is the choices in the order the card shows them: the recommended one first, the rest as the screen has them.
// Each keeps its number on the screen, which is what an answer names.
const byRec = <T,>(opts: T[], label: (o: T) => string) =>
  opts.map((o, i) => ({ o, n: i + 1, rec: REC.test(label(o)) })).sort((a, b) => Number(b.rec) - Number(a.rec));

interface ChatRead {
  needs_input?: boolean;
  question?: ChatQuestion | null;
}

export function Question({ asks }: { asks: Asking }) {
  const where = { node: asks.node || "", crew: asks.crew, role: asks.role };
  const [q, setQ] = useState<ChatQuestion | null | undefined>(undefined);
  const [picked, setPicked] = useState<number[][]>([]);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState("");
  const [failed, setFailed] = useState("");

  // The role's talk is read again for each new question on its screen.
  const ask = asks.id || asks.since || "";
  useEffect(() => {
    let gone = false;
    setQ(undefined);
    setPicked([]);
    setSent("");
    setFailed("");
    get<ChatRead>("api/chat", where).then(
      (s) => !gone && setQ(s.needs_input && s.question?.items?.length ? s.question : null),
      () => !gone && setQ(null),
    );
    return () => {
      gone = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asks.node, asks.crew, asks.role, ask]);

  const act = async (action: string, said: string) => {
    if (busy) return;
    setBusy(true);
    setFailed("");
    try {
      await post("api/chat/action", { ...where, action });
      setSent(said);
    } catch (e) {
      setFailed(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const head = (
    <p className={css.head}>
      <span className={css.dot} aria-hidden="true" />
      {asks.role} {asks.kind === "permission" ? tr("asks for permission") : tr("asks you")}
    </p>
  );
  if (sent) {
    return (
      <section className={`${css.box} ${css.done}`} aria-label={tr("Question")}>
        {head}
        <p className={css.sent}>{tr("Answered ·")} {sent}</p>
      </section>
    );
  }
  if (q === undefined) {
    return (
      <section className={css.box} aria-label={tr("Question")} aria-busy="true">
        {head}
        {asks.question && <p className={css.text}>{asks.question}</p>}
      </section>
    );
  }

  const fail = failed && (
    <p className={css.fail} role="alert">
      {tr("Not answered ·")} {failed}
    </p>
  );

  // A question the role asked: every part, whole.
  if (q && !(q.items.length === 1 && q.items[0].multi_select)) {
    const one = q.items.length === 1 && !q.items[0].multi_select;
    const words = (i: number, ns: number[]) => ns.map((n) => q.items[i].options[n - 1].label.replace(REC, "")).join(", ");
    const send = (all: number[][]) =>
      act(
        "answer:" + JSON.stringify({ id: q.id, items: all.map((ns) => ({ choices: ns, other: "" })) }),
        q.items.length === 1 ? words(0, all[0]) : q.items.map((it, i) => (it.header || tr("Question") + " " + (i + 1)) + ": " + words(i, all[i])).join(" · "),
      );
    const choose = (i: number, n: number) => {
      const it = q.items[i];
      const now = picked[i] || [];
      const next = [...picked];
      next[i] = it.multi_select ? (now.includes(n) ? now.filter((x) => x !== n) : [...now, n].sort((a, b) => a - b)) : [n];
      if (one) return send(next);
      setPicked(next);
    };
    const ready = q.items.every((_, i) => (picked[i] || []).length > 0);
    return (
      <section className={css.box} aria-label={tr("Question")}>
        {head}
        {q.items.map((it, i) => (
          <div key={i} className={css.part}>
            {q.items.length > 1 && <p className={css.hdr}>{(it.header || tr("Question") + " " + (i + 1)) + (it.multi_select ? tr(" · choose any") : "")}</p>}
            <p className={css.text}>{it.question}</p>
            <div className={css.opts} role={it.multi_select ? "group" : "radiogroup"}>
              {byRec(it.options, (o) => o.label).map(({ o, n, rec }) => {
                const on = (picked[i] || []).includes(n);
                return (
                  <button
                    key={n}
                    type="button"
                    className={`${css.opt} ${rec ? css.rec : ""} ${on ? css.on : ""}`}
                    role={it.multi_select ? "checkbox" : "radio"}
                    aria-checked={on}
                    disabled={busy}
                    onClick={() => choose(i, n)}
                  >
                    <span className={css.label}>
                      {o.label.replace(REC, "")}
                      {rec && <span className={css.tag}>{tr("Recommended")}</span>}
                    </span>
                    {o.description && <span className={css.desc}>{o.description}</span>}
                  </button>
                );
              })}
            </div>
          </div>
        ))}
        {!one && (
          <div className={css.foot}>
            <button type="button" className={css.send} disabled={busy || !ready} onClick={() => send(q.items.map((_, i) => picked[i] || []))}>
              {tr("Send answers")} </button>
            {!ready && <span className={css.hint}>{tr("Choose an answer in each part")}</span>}
          </div>
        )}
        <p className={css.hint}>{tr("Words of your own: write them in the talk below.")}</p>
        {fail}
      </section>
    );
  }

  // The screen's own question: its choices pressed one at a time.
  const opts = asks.options || [];
  return (
    <section className={css.box} aria-label={tr("Question")}>
      {head}
      <p className={css.text}>{asks.question || (q === null && asks.kind === "question" ? tr("A question on its screen that this card cannot read.") : "")}</p>
      {asks.subject && <pre className={css.subject}>{asks.subject}</pre>}
      {asks.id && opts.length > 0 && !asks.multi ? (
        <div className={css.opts} role="radiogroup">
          {byRec(opts, (o) => o).map(({ o, n, rec }) => (
            <button key={n} type="button" className={`${css.opt} ${rec ? css.rec : ""}`} disabled={busy} onClick={() => act("choose:" + n + ":" + asks.id, o.replace(REC, ""))}>
              <span className={css.label}>
                {o.replace(REC, "")}
                {rec && <span className={css.tag}>{tr("Recommended")}</span>}
              </span>
            </button>
          ))}
        </div>
      ) : (
        <p className={css.hint}>{tr("Answer it in the talk below or its terminal.")}</p>
      )}
      {fail}
    </section>
  );
}
