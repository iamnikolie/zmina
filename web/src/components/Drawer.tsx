// The panel: an open card covers the whole field left of the session. A card opens to what was asked and what it needs of the owner, said plainly,
// with a talk with its role on demand; a work opens to its page (WorkPanel).
import { useEffect, useState, type ReactNode } from "react";
import { errText, get } from "../api";
import { crewLine, place, subject } from "../format";
import type { Card, CardInfo } from "../types";
import css from "./Drawer.module.css";
import { Loading } from "./Loading";
import { Row } from "./Row";
import { NeedBox } from "./WorkPanel";
import { WorkPanel } from "./WorkPanel";

interface Props {
  card: Card;
  self: string;
  onClose: () => void;
}

export function Drawer({ card, self, onClose }: Props) {
  return (
    <aside className={css.drawer} aria-label="Work">
      {card.kind === "work" ? <WorkPanel card={card} self={self} onClose={onClose} /> : <CardPanel card={card} self={self} onClose={onClose} />}
    </aside>
  );
}

// Head is a panel's head: a small line over the title, the organization and place, the close button.
export function Head({ small, title, meta, onClose }: { small: ReactNode; title: ReactNode; meta: ReactNode; onClose: () => void }) {
  return (
    <header className={css.head}>
      <div className={css.id}>{small}</div>
      <h2>{title}</h2>
      <div className={css.meta}>{meta}</div>
      <button type="button" className={css.close} aria-label="Close" title="Close (Esc)" onClick={onClose}>
        ×
      </button>
    </header>
  );
}

export const away = (c: Card, self: string) => (c.node && place(c.node) !== place(self) ? place(c.node) : "");

function Section({ name, text, need }: { name: string; text?: string; need?: boolean }) {
  if (!text) return null;
  return (
    <section className={`${css.sec} ${need ? css.need : ""}`}>
      <h3>{name}</h3>
      <div className={css.text}>{text}</div>
    </section>
  );
}

function CardPanel({ card: c, self, onClose }: { card: Card; self: string; onClose: () => void }) {
  const [info, setInfo] = useState<CardInfo | null>(null);
  const [failed, setFailed] = useState("");
  const title = subject(c.title);
  const [talking, setTalking] = useState(false);
  useEffect(() => {
    get<CardInfo>("api/board/card", { at: c.at, id: c.id || "" }).then(setInfo, (e) => setFailed(errText(e)));
  }, [c.at, c.id]);

  const n = info?.needs;
  const need = n
    ? [n.note || n.text, n.rec ? "Recommended: " + n.rec + (n.reason ? " — " + n.reason : "") : "", n.options?.length ? "Options: " + n.options.join(" · ") : ""]
        .filter(Boolean)
        .join("\n\n")
    : "";
  const t = info?.talk;
  const talkSrc = () => {
    const q: Record<string, string> = { embed: "1", node: t!.node || "", crew: t!.crew, role: t!.role };
    if (info!.kind !== "talk" && info!.id) {
      q.about = info!.id;
      q.about_title = info!.title || "";
    }
    return "chat.html?" + new URLSearchParams(q);
  };

  return (
    <>
      <Head
        small={c.kind === "task" ? c.id : c.kind === "talk" ? "talk" : c.decide ? "decide" : "look"}
        title={title}
        meta={
          <>
            {c.role && <span className={css.role}>{c.role}</span>}
            <span>{crewLine(c.org, c.crew)}</span>
            {away(c, self) && <span>{away(c, self)}</span>}
          </>
        }
        onClose={onClose}
      />
      <div className={`${css.body} ${talking ? css.short : ""}`}>
        {failed ? (
          <p className={css.wait}>Could not read it: {failed}</p>
        ) : !info ? (
          <Loading />
        ) : (
          <>
            {n && (
              <div className={css.plain}>
                {info.kind !== "ask" && <Row name="From you" text={n.plain?.question || n.title || n.text} className={css.need} />}
                <NeedBox n={n} crew={c.at} reload={onClose} bare={info.kind === "ask"} />
              </div>
            )}
            {(need || (info.kind === "talk" ? info.title : info.asked) || info.note || info.url) && (
              <details className={css.raw}>
                <summary>For the roles</summary>
                <Section name="Asked of you" text={need} />
                <Section name={info.kind === "talk" ? "The line it is on" : "As written for the role"} text={info.kind === "talk" ? info.title : info.asked} />
                <Section name="Latest note" text={info.note} />
                {info.url && (
                  <p className={css.link}>
                    <a href={info.url} target="_blank" rel="noopener">
                      {info.url}
                    </a>
                  </p>
                )}
              </details>
            )}
            {t?.role && !talking && (
              <div className={css.actions}>
                <button type="button" className={css.btn} onClick={() => setTalking(true)}>
                  Talk with {t.role}
                </button>
              </div>
            )}
          </>
        )}
      </div>
      {talking && t && <iframe className={css.talk} src={talkSrc()} title={"Talk with " + t.role} />}
    </>
  );
}
