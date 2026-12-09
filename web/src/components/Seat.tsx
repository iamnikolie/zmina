// The session: the owner's own Claude Code session, one a machine, in a terminal beside the board. It keeps running when
// the column closes or the page goes; opening it attaches again. A file dropped on it is kept beside the session and its
// path typed in; a card dropped on it, or the open card's chip, types the card's id and crew.
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import { useCallback, useEffect, useImperativeHandle, useRef, useState, type DragEvent, type Ref } from "react";
import { errText, post } from "../api";
import { subject } from "../format";
import type { Card } from "../types";
import css from "./Seat.module.css";

export interface SeatHandle {
  type: (text: string) => boolean;
}

// cardRef is how a card is named to the session: [W-26 · default] «its title», cut at a word with … when long, so what
// he types after it stands apart from the title.
const REF_MAX = 80;
const refTitle = (title: string) => {
  const t = subject(title).replace(/\s+/g, " ").trim();
  if (t.length <= REF_MAX) return t;
  const cut = t.slice(0, REF_MAX);
  const word = cut.lastIndexOf(" ");
  return (word > REF_MAX / 2 ? cut.slice(0, word) : cut).replace(/[\s.,:;!?—–-]+$/, "") + "…";
};
export const cardRef = (c: Card) => "[" + (c.id || "") + " · " + c.at + "] «" + refTitle(c.title) + "» ";

const enc = new TextEncoder();
const clampSize = (t: Terminal) => ({ cols: Math.max(2, Math.min(t.cols, 500)), rows: Math.max(2, Math.min(t.rows, 300)) });

interface Props {
  ref?: Ref<SeatHandle>;
  open: boolean;
  narrow: boolean;
  onOpen: (open: boolean) => void;
  named?: Card; // the open card, which the chip names in the session
}

type Status = { text: string; tone?: "on" | "bad" };

export function Seat({ ref, open, narrow, onOpen, named }: Props) {
  const termBox = useRef<HTMLDivElement>(null);
  const s = useRef<{ term?: Terminal; fit?: FitAddon; ws: WebSocket | null; retry: number; timer: number }>({ ws: null, retry: 0, timer: 0 });
  const [status, setStatus] = useState<Status>({ text: "starting" });
  const [dropping, setDropping] = useState(0);

  const ready = () => s.current.ws?.readyState === WebSocket.OPEN;
  const size = useCallback(() => {
    const { term, fit, ws } = s.current;
    if (!term || !fit || !termBox.current?.offsetParent) return;
    fit.fit();
    if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "resize", ...clampSize(term) }));
  }, []);
  const type = useCallback((text: string) => {
    if (!ready()) {
      setStatus({ text: "not connected: reopen the session", tone: "bad" });
      return false;
    }
    s.current.ws!.send(enc.encode(text));
    s.current.term?.focus();
    return true;
  }, []);
  useImperativeHandle(ref, () => ({ type }), [type]);

  // The terminal lives as long as the page.
  useEffect(() => {
    const cs = getComputedStyle(document.documentElement);
    const ink = cs.getPropertyValue("--ink").trim();
    const term = new Terminal({
      fontSize: 13,
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
      scrollback: 5000,
      theme: { background: cs.getPropertyValue("--bg").trim(), foreground: ink, cursor: ink },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(termBox.current!);
    term.onData((d) => ready() && s.current.ws!.send(enc.encode(d)));
    term.onBinary((d) => ready() && s.current.ws!.send(Uint8Array.from(d, (ch) => ch.charCodeAt(0))));
    s.current.term = term;
    s.current.fit = fit;
    const ro = new ResizeObserver(size);
    ro.observe(termBox.current!);
    return () => {
      ro.disconnect();
      term.dispose();
      s.current.term = s.current.fit = undefined;
    };
  }, [size]);

  // The connection follows the column: open attaches, closed lets go (the session runs on).
  useEffect(() => {
    if (!open) return;
    const me = s.current;
    let gone = false;
    const connect = () => {
      clearTimeout(me.timer);
      const term = me.term;
      if (gone || me.ws || !term) return;
      me.fit?.fit();
      setStatus({ text: "connecting" });
      const q = new URLSearchParams(Object.entries(clampSize(term)).map(([k, v]) => [k, String(v)]));
      const base = location.pathname.replace(/[^/]*$/, "");
      const ws = new WebSocket((location.protocol === "https:" ? "wss:" : "ws:") + "//" + location.host + base + "api/seat/connect?" + q);
      ws.binaryType = "arraybuffer";
      me.ws = ws;
      let failed = "";
      ws.onmessage = (e) => {
        if (me.ws !== ws) return;
        if (typeof e.data !== "string") {
          me.term?.write(new Uint8Array(e.data as ArrayBuffer));
          return;
        }
        const m = JSON.parse(e.data) as { error?: string; status?: string };
        if (m.error) {
          failed = m.error;
          setStatus({ text: m.error, tone: "bad" });
        }
        if (m.status === "connected") {
          me.retry = 0;
          setStatus({ text: "connected", tone: "on" });
          size();
          me.term?.focus();
        }
      };
      ws.onclose = () => {
        if (me.ws !== ws) return;
        me.ws = null;
        if (gone) return;
        me.retry = Math.min(me.retry + 1, 6);
        setStatus({ text: (failed || "connection lost") + ", again in " + me.retry * 2 + "s", tone: "bad" });
        me.timer = window.setTimeout(connect, me.retry * 2000);
      };
    };
    const frame = requestAnimationFrame(connect);
    return () => {
      gone = true;
      cancelAnimationFrame(frame);
      clearTimeout(me.timer);
      const w = me.ws;
      me.ws = null;
      w?.close();
    };
  }, [open, size]);

  const drop = async (e: DragEvent) => {
    e.preventDefault();
    setDropping(0);
    const files = [...(e.dataTransfer.files || [])];
    if (!files.length) {
      // A card carries its name as text: the same words a chip types.
      const t = e.dataTransfer.getData("text/plain");
      if (t) type(t);
      return;
    }
    for (const f of files) {
      if (f.size > 8 << 20) {
        setStatus({ text: f.name + " is over 8 MiB", tone: "bad" });
        continue;
      }
      setStatus({ text: "handing over " + f.name });
      try {
        const data = await new Promise<string>((ok, no) => {
          const r = new FileReader();
          r.onload = () => ok(String(r.result).replace(/^data:[^,]*,/, ""));
          r.onerror = () => no(r.error);
          r.readAsDataURL(f);
        });
        const { path } = await post<{ path: string }>("api/seat/file", { name: f.name, data });
        type(path + " ");
        setStatus({ text: "connected", tone: "on" });
      } catch (err) {
        setStatus({ text: f.name + ": " + errText(err), tone: "bad" });
      }
    }
  };

  const chip = named?.id && !named.id.startsWith("@") ? named : undefined;
  return (
    <aside
      className={`${css.seat} ${narrow ? css.narrow : ""}`}
      hidden={!open}
      aria-label="Your session"
      onDragEnter={(e) => {
        e.preventDefault();
        setDropping((n) => n + 1);
      }}
      onDragLeave={() => setDropping((n) => Math.max(0, n - 1))}
      onDragOver={(e) => {
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
      }}
      onDrop={drop}
    >
      <header className={css.head}>
        <b>Session</b>
        <span className={`${css.status} ${status.tone ? css[status.tone] : ""}`}>{status.text}</span>
        {chip && (
          <button type="button" className={css.ref} title={"Name " + chip.id + " in the session"} onClick={() => type(cardRef(chip))}>
            + {chip.id}
          </button>
        )}
        {narrow && (
          <button type="button" className={css.x} aria-label="Close" title="Close (the session keeps running)" onClick={() => onOpen(false)}>
            ×
          </button>
        )}
      </header>
      <div className={css.term} ref={termBox} />
      {dropping > 0 && <div className={css.drop}>Drop a file to hand it to the session, or a card to name it</div>}
    </aside>
  );
}
