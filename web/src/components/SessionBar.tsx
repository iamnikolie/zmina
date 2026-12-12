import { tr } from "../i18n";
// A role's session buttons (D-24 s1-s3, placed by s1'): on People's head of one agent «Restart» «Stop» «Workspace» (an agent that is off
// has «Start» instead), on a family's head, and on a role's with copies, «+ dev#6», the copy one more session starts. Stop
// and Restart wait 5 s first: the head's state line says «Stopping in 5 s» and the button turns into «Undo». Under 861 px
// the text buttons go behind one «⋯». The calls are POST api/seat; what the server answers, or why it refuses, is said in
// the state line.
import { useCallback, useContext, useEffect, useRef, useState } from "react";
import { errText, post } from "../api";
import { useWidth } from "../hooks/useWidth";
import type { Seat } from "../types";
import { PHONE, WorkspaceContext } from "../workspace";
import { seatKey } from "./Face";
import css from "./SessionBar.module.css";

type Act = "down" | "restart";
const WORDS: Record<Act, string> = { down: tr("Stopping"), restart: tr("Restarting") };
const UNDO_MS = 5000;
const SAID_MS = 10000;

interface To {
  at: string;
  role: string;
}

export interface Session {
  // status is what the state line says instead of its own while there is something to say: the countdown, a start under
  // way, the server's answer.
  status: { text: string; tone: string } | null;
  wait: { act: Act; left: number } | null;
  busy: boolean;
  hold: (to: To, act: Act) => void;
  undo: () => void;
  up: (to: To) => void;
}

export function useSession(): Session {
  const [wait, setWait] = useState<{ act: Act; left: number } | null>(null);
  const [said, setSaid] = useState<{ text: string; bad?: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const timers = useRef({ fire: 0, tick: 0, said: 0 });

  // A countdown still runs once the page is left: he pressed it. Only its ticking stops.
  useEffect(() => () => clearInterval(timers.current.tick), []);
  const say = useCallback((s: { text: string; bad?: boolean } | null) => {
    clearTimeout(timers.current.said);
    setSaid(s);
    if (s) timers.current.said = window.setTimeout(() => setSaid(null), SAID_MS);
  }, []);
  const send = useCallback(
    async (to: To, action: "up" | Act) => {
      setBusy(true);
      say(null);
      try {
        const r = await post<{ line: string }>("api/seat", { crew: to.at, role: to.role, action });
        say({ text: r.line });
      } catch (e) {
        say({ text: errText(e), bad: true });
      } finally {
        setBusy(false);
      }
    },
    [say],
  );
  const hold = useCallback(
    (to: To, act: Act) => {
      const end = Date.now() + UNDO_MS;
      const t = timers.current;
      say(null);
      setWait({ act, left: UNDO_MS / 1000 });
      t.tick = window.setInterval(() => setWait((w) => w && { ...w, left: Math.max(1, Math.ceil((end - Date.now()) / 1000)) }), 250);
      t.fire = window.setTimeout(() => {
        clearInterval(t.tick);
        setWait(null);
        void send(to, act);
      }, UNDO_MS);
    },
    [say, send],
  );
  const undo = useCallback(() => {
    clearTimeout(timers.current.fire);
    clearInterval(timers.current.tick);
    setWait(null);
  }, []);
  const up = useCallback((to: To) => void send(to, "up"), [send]);

  const status = wait
    ? { text: WORDS[wait.act] + tr(" in ") + wait.left + " " + tr("s"), tone: css.wait }
    : busy
      ? { text: tr("Working on it…"), tone: css.wait }
      : said
        ? { text: said.text, tone: said.bad ? css.bad : css.on }
        : null;
  return { status, wait, busy, hold, undo, up };
}

interface Props {
  // seat is what the buttons act on: the agent, or a family's role (its own row, the one that knows its copies).
  seat: Seat;
  session: Session;
  // family: the family's head offers the next copy only.
  family?: boolean;
  // remote: the seat is on another node, which this page cannot start or stop yet.
  remote?: boolean;
}

const NOT_HERE = tr("Not on this machine yet");

export function SessionRow({ seat, session, family, remote }: Props) {
  const toWorkspace = useContext(WorkspaceContext);
  const phone = useWidth() <= PHONE;
  const [menu, setMenu] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!menu) return;
    const off = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setMenu(false);
    document.addEventListener("pointerdown", off);
    return () => document.removeEventListener("pointerdown", off);
  }, [menu]);

  const { wait, busy } = session;
  const to = { at: seat.at, role: seat.role };
  const copy = /#\d+$/.test(seat.role); // a copy (dev#2) starts no copy of its own
  const next = seat.next_copy || "";
  const locked = busy || !!wait;
  const off = seat.state === "off";

  // The text buttons, in the order they stand: the next copy, then Start or Restart and Stop.
  type Item = { key: string; label: string; title?: string; disabled: boolean; stop?: boolean; undo?: boolean; run: () => void };
  const items: Item[] = [];
  if (!copy && (family || (seat.instances || 0) > 1) && !(!family && off && next === seat.role)) {
    items.push({
      key: "add",
      label: next ? "+ " + next : tr("+ session"),
      title: next ? undefined : seat.can_up || undefined,
      disabled: !next || locked,
      run: () => session.up(to),
    });
  }
  if (!family) {
    const hold = (act: Act, label: string, stop?: boolean): Item =>
      wait?.act === act
        ? { key: act, label: tr("Undo"), disabled: false, undo: true, run: session.undo }
        : { key: act, label, disabled: locked || !!remote, title: remote ? NOT_HERE : undefined, stop, run: () => session.hold(to, act) };
    // A role that runs on another node says so as the reason (can_up) and has no seat to start here.
    const nowhere = !copy && !next;
    if (off)
      items.push({
        key: "start",
        label: tr("Start"),
        disabled: locked || !!remote || nowhere,
        title: remote ? NOT_HERE : nowhere ? seat.can_up || undefined : undefined,
        run: () => session.up(to),
      });
    else items.push(hold("restart", tr("Restart")), hold("down", tr("Stop"), true));
  }
  const many = phone && items.length > 1;

  return (
    <div className={css.row} ref={box}>
      {many ? (
        wait ? (
          <button type="button" className={`${css.btn} ${css.undo}`} onClick={session.undo}>
            {tr("Undo")} </button>
        ) : (
          <>
            <button type="button" className={`${css.btn} ${css.more}`} aria-label={tr("Session actions")} aria-expanded={menu} aria-haspopup="menu" disabled={busy} onClick={() => setMenu((m) => !m)}>
              ⋯
            </button>
            {menu && (
              <div
                className={css.menu}
                role="menu"
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    e.stopPropagation();
                    setMenu(false);
                  }
                }}
              >
                {items.map((it) => (
                  <button
                    key={it.key}
                    type="button"
                    role="menuitem"
                    className={it.stop ? css.stop : ""}
                    disabled={it.disabled}
                    title={it.title}
                    onClick={() => {
                      setMenu(false);
                      it.run();
                    }}
                  >
                    {it.label}
                  </button>
                ))}
              </div>
            )}
          </>
        )
      ) : (
        items.map((it) => (
          <button
            key={it.key}
            type="button"
            className={`${css.btn} ${it.stop ? css.stop : ""} ${it.undo ? css.undo : ""}`}
            disabled={it.disabled}
            title={it.title}
            onClick={it.run}
          >
            {it.label}
          </button>
        ))
      )}
      {!family && toWorkspace && (
        <button type="button" className={css.btn} title={tr("Open this role in the Workspace")} onClick={() => toWorkspace(seatKey(seat.at, seat.role), "term")}>
          {tr("Workspace")} </button>
      )}
    </div>
  );
}
