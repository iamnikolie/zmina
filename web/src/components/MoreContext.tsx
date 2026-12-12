// MoreContext is a card said at more length, asked for when its short line is not enough: what it is about, why it is
// asked now, what each answer leads to, what the model would answer. Made once for each state of the card.
import { tr } from "../i18n";
import { useState } from "react";
import { errText, get } from "../api";
import css from "./MoreContext.module.css";

interface Said {
  what: string;
  why: string;
  answers: string[];
  advice: string;
}

export function MoreContext({ at, id }: { at: string; id: string }) {
  const [said, setSaid] = useState<Said | null>(null);
  const [state, setState] = useState<"" | "asking" | string>("");
  const ask = () => {
    setState("asking");
    get<Said>("api/board/context", { at, id }).then(
      (s) => {
        setSaid(s);
        setState("");
      },
      (e) => setState(tr("Could not say more") + " · " + errText(e)),
    );
  };
  if (said)
    return (
      <div className={css.box}>
        <p>{said.what}</p>
        {said.why && <p className={css.why}>{said.why}</p>}
        {!!said.answers?.length && (
          <ul>
            {said.answers.map((a, i) => (
              <li key={i}>{a}</li>
            ))}
          </ul>
        )}
        {said.advice && <p className={css.advice}>{said.advice}</p>}
      </div>
    );
  return (
    <div className={css.row}>
      <button type="button" className={css.btn} disabled={state === "asking"} onClick={ask}>
        {tr(state === "asking" ? "Saying more…" : "More context")}
      </button>
      {state && state !== "asking" && <span className={css.err}>{state}</span>}
    </div>
  );
}
