// A document is loaded only when selected. Share the pane with the index if both
// fit after reserving room for Session. Keep the revision and selection in sync.
import { lang, tr } from "../i18n";
import { useEffect, useRef, useState } from "react";
import { clock } from "../format";
import { docKey, docRef, type DocInfo } from "../hooks/useDocs";
import type { Place } from "../hooks/useHashState";
import { tell } from "../screen";
import css from "./Docs.module.css";

// A 280 px index leaves at least 560 px for the reader.
export const FOLD = 840;

// day is when a revision was saved: today's as its time, another day's as its date.
const day = (t: string) => {
  const d = new Date(t);
  return d.toDateString() === new Date().toDateString() ? clock(t) : d.toLocaleDateString(lang, { day: "numeric", month: "short" });
};

interface Props {
  docs: DocInfo[] | null;
  place: Place;
  go: (c: Partial<Place>) => void;
  narrow: boolean;
  width: number;
  onDrag: () => void;
}

export function Docs({ docs, place, go, narrow, width, onDrag }: Props) {
  const shown = (docs || []).filter((d) => !place.org || d.org === place.org);
  const open = shown.find((d) => docKey(d) === place.doc);
  const frame = useRef<HTMLIFrameElement>(null);
  const fold = !narrow && width < FOLD;
  const [sheet, setSheet] = useState(false);
  useEffect(() => setSheet(false), [fold, place.doc]);
  const crews = new Set(shown.map((d) => d.crew)).size;
  // One count everywhere (the header tab, the list head, the folded button): the documents here he has not read.
  const unread = shown.filter((d) => d.unread).length;

  // The open document, and the revision the frame shows, go to the session; so does a selection inside it.
  const openKey = open ? docKey(open) + "@" + open.n : "";
  useEffect(() => {
    if (!open) {
      tell({ doc: undefined });
      return;
    }
    const said = (rev?: number) => tell({ doc: { crew: open.say || open.crew, name: open.name, title: open.title, rev: rev || open.n, of: open.n } });
    said();
    const f = frame.current;
    if (!f) return;
    let off = () => {};
    const loaded = () => {
      off();
      let w: Window | null = null;
      try {
        w = f.contentWindow;
        said(Number(new URLSearchParams(w?.location.search || "").get("rev")) || undefined);
      } catch {
        return; // not the cockpit's own page: nothing to read
      }
      const d = w?.document;
      if (!d) return;
      let t = 0;
      const sel = () => {
        clearTimeout(t);
        t = window.setTimeout(() => tell({ selection: (d.getSelection()?.toString() || "").trim() || undefined }), 400);
      };
      const shortcut = (e: KeyboardEvent) => {
        if ((e.ctrlKey || e.metaKey) && (e.code === "KeyK" || e.key.toLowerCase() === "k")) {
          e.preventDefault();
          window.postMessage("zmina:search", location.origin);
        }
      };
      d.addEventListener("keydown", shortcut);
      d.addEventListener("selectionchange", sel);
      off = () => {
        clearTimeout(t);
        d.removeEventListener("selectionchange", sel);
        d.removeEventListener("keydown", shortcut);
      };
    };
    f.addEventListener("load", loaded);
    return () => {
      off();
      f.removeEventListener("load", loaded);
    };
    // openKey stands for open: a new revision reloads the frame and says it again.
  }, [openKey, fold, narrow]);
  useEffect(() => () => tell({ doc: undefined }), []);

  const pick = (d: DocInfo) => {
    setSheet(false);
    go({ doc: docKey(d) });
  };

  const list = (
    <nav className={css.list} aria-label={tr("Documents")}>
      <header className={css.head}>
        {tr("Documents")}
        {docs && <span>{shown.length}{unread ? " · " + unread + " " + tr("unread") : ""}</span>}
      </header>
      {docs === null ? (
        <p className={css.empty}>{tr("Reading documents…")}</p>
      ) : shown.length === 0 ? (
        <p className={css.empty}>{tr("No documents yet.")} {place.org && <span>{place.org} · </span>}{tr("Save one with")} <code>zmina doc save</code>.</p>
      ) : (
        <ul>
          {shown.map((d) => (
            <li key={docKey(d)}>
              <button
                type="button"
                className={css.row}
                aria-current={docKey(d) === place.doc ? "page" : undefined}
                draggable
                onDragStart={(e) => {
                  e.dataTransfer.setData("text/plain", docRef(d));
                  onDrag();
                }}
                onClick={() => pick(d)}
              >
                <span className={css.title}>{d.title || d.name}</span>
                <span className={css.meta}>
                  <span>{[crews > 1 ? d.crew : "", day(d.at), d.by, "r" + d.n].filter(Boolean).join(" · ")}</span>
                  {d.unread && <b className={css.new}>{tr("new")}</b>}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </nav>
  );

  const src = open ? "doc/" + encodeURIComponent(open.crew) + "/" + encodeURIComponent(open.name) + "?embed=1" + (fold ? "&fold=1" : "") : "";
  const doc = open && <iframe ref={frame} key={openKey + (fold ? "f" : "")} className={css.frame} title={open.title} src={src} />;

  if (!open) return <div className={`${css.docs} ${css.index}`}>{list}</div>;

  if (narrow) {
    return (
      <div className={`${css.docs} ${css.reader}`}>
        <button type="button" className={css.back} onClick={() => go({ doc: "" })}>
          {tr("← Docs")}
        </button>
        {doc}
      </div>
    );
  }

  if (fold) {
    return (
      <div className={css.docs}>
        <div className={css.stack}>
          {doc}
          <button type="button" className={css.burger} aria-label={tr("Documents")} aria-expanded={sheet} onClick={() => setSheet((v) => !v)} title={tr("Documents")}>
            ☰{unread > 0 && <span>{unread}</span>}
          </button>
          {sheet && (
            <>
              <div className={css.scrim} onClick={() => setSheet(false)} />
              <div className={css.sheet}>{list}</div>
            </>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className={`${css.docs} ${css.split}`}>
      {list}
      {doc}
    </div>
  );
}
