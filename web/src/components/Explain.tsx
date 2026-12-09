// Explain is a card said plainly: the server has a small model write it once for each state of the card. Its title
// replaces the card's (onTitle).
import { useEffect, useState } from "react";
import { errText, get } from "../api";
import type { Card, Explained } from "../types";
import css from "./Drawer.module.css";

export function Explain({ card: c, onTitle }: { card: Card; onTitle?: (t: string) => void }) {
  const [round, setRound] = useState(0);
  const [x, setX] = useState<Explained | null>(null);
  const [failed, setFailed] = useState("");
  useEffect(() => {
    let gone = false;
    setX(null);
    setFailed("");
    const q: Record<string, string> = { at: c.at, id: c.id || "", column: c.column || "" };
    if (round) q.fresh = "1";
    get<Explained>("api/board/explain", q).then(
      (r) => {
        if (gone) return;
        setX(r);
        if (r.title) onTitle?.(r.title);
      },
      (e) => !gone && setFailed(errText(e)),
    );
    return () => {
      gone = true;
    };
    // onTitle is the panel's setter: it does not change what is asked.
  }, [c.at, c.id, c.column, round]);

  if (failed) return <p className={css.wait}>Could not explain it: {failed}</p>;
  if (!x) return <p className={css.wait}>{round ? "Explaining again…" : "Explaining…"}</p>;
  const rows: [string, string | undefined, string?][] = [
    ["What", x.gist],
    ["Now", x.now],
    ["From you", x.you, x.needs_you ? css.need : css.none],
    ["Next", x.next],
  ];
  return (
    <div className={css.plain}>
      {rows.map(([k, v, cls]) => v && <Row key={k} name={k} text={v} className={cls} />)}
      <div className={css.foot}>
        <button type="button" className={css.again} onClick={() => setRound((r) => r + 1)}>
          Explain again
        </button>
        <a className={css.lang} href="settings.html">
          Language
        </a>
      </div>
    </div>
  );
}

export function Row({ name, text, className }: { name: string; text?: string; className?: string }) {
  if (!text) return null;
  return (
    <div className={`${css.row} ${className || ""}`}>
      <span className={css.k}>{name}</span>
      <p className={css.v}>{text}</p>
    </div>
  );
}
