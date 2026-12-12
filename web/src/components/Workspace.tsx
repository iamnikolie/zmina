// The Workspace (D-24 w1-w8): up to two panes of tabs under the header. A tab is one role's Chat or Terminal, framed from the
// pages zmina already serves (chat.html, terminals.html in embed mode); closing a tab never stops the session. The layout
// is kept in the browser (workspace.ts). A phone has one pane.
import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode, type RefObject } from "react";
import { tr } from "../i18n";
import { STATE_WORDS } from "../format";
import type { Seat, SeatState } from "../types";
import {
  MIN_PANE,
  activate,
  close,
  focusPane,
  move,
  open,
  setOrient,
  setRatio,
  split,
  splitView,
  tabKey,
  type Kind,
  type Layout,
  type Orient,
  type Tab,
  type Where,
} from "../workspace";
import { Face } from "./Face";
import css from "./Workspace.module.css";

interface Props {
  layout: Layout;
  update: (fn: (l: Layout) => Layout) => void;
  phone: boolean;
  // seats is every role of the board by its tab name (seatKey); pickable the ones the picker offers.
  seats: Map<string, Seat>;
  pickable: Seat[];
  ready: boolean;
}

const MIME = "application/x-zmina-tab";
const RANK: Record<SeatState, number> = { you: 0, work: 1, idle: 2, off: 3 };

// parts splits a tab's seat name back into the crew's key and the role (a peer's crew key holds a slash: node/crew).
const parts = (seat: string) => {
  const i = seat.lastIndexOf("/");
  return { at: seat.slice(0, i), role: seat.slice(i + 1) };
};

// frameSrc is the page a tab frames: the same pages and query the talk panel and the Terminals page take.
function frameSrc(tab: Tab, seat: Seat): string {
  const { at, role } = parts(tab.seat);
  const node = at.includes("/") ? at.split("/")[0] : "";
  // Terminal targets use the crew key on its own node. The display name may differ.
  const crew = node ? at.slice(node.length + 1) : at;
  if (tab.kind === "chat") return "chat.html?" + new URLSearchParams({ embed: "1", surface: "bg", node, crew, role, org: seat.org || "", face: String(seat.face || 0) });
  return "terminals.html?" + new URLSearchParams({ embed: "1", node, crew, target: role });
}

type Over = { kind: "strip"; pane: number; at: number; x: number } | { kind: "body"; pane: number; split?: boolean } | null;

export function Workspace({ layout, update, phone, seats, pickable, ready }: Props) {
  const [drag, setDrag] = useState<Where | null>(null);
  const [over, setOver] = useState<Over>(null);
  const [sizing, setSizing] = useState(false);
  const room = useRef<HTMLDivElement>(null);
  const { orient, panes, focus } = layout;

  // A frame never lets its page know it was clicked: the window loses focus to it, and that says which pane he is in.
  useEffect(() => {
    const blur = () =>
      setTimeout(() => {
        const a = document.activeElement;
        if (a instanceof HTMLIFrameElement && a.dataset.pane) update((l) => focusPane(l, Number(a.dataset.pane)));
      });
    addEventListener("blur", blur);
    return () => removeEventListener("blur", blur);
  }, [update]);

  // «Talk to <role>» inside a chat asks the cockpit to open that role's chat.
  useEffect(() => {
    const on = (e: MessageEvent) => {
      const d = e.data as { zmina?: string; node?: string; crew?: string; role?: string } | null;
      if (e.origin !== location.origin || d?.zmina !== "talk" || !d.crew || !d.role) return;
      const s = seats.get([d.node, d.crew, d.role].filter(Boolean).join("/"));
      if (s) update((l) => open(l, { seat: s.at + "/" + s.role, kind: "chat" }));
    };
    addEventListener("message", on);
    return () => removeEventListener("message", on);
  }, [seats, update]);

  // What a tab's session did while he looked elsewhere: its state or its since changed with the tab behind. A frame cannot
  // be asked whether its terminal printed, so output the page has no word of stays unmarked.
  const sig = useRef(new Map<string, string>());
  const [unseen, setUnseen] = useState<Set<string>>(new Set());
  useEffect(() => {
    const front = new Set(panes.map((p) => p.tabs[p.active]).filter(Boolean).map(tabKey));
    const all = panes.flatMap((p) => p.tabs);
    setUnseen((u) => {
      const next = new Set(u);
      for (const t of all) {
        const k = tabKey(t);
        const s = seats.get(t.seat);
        const now = s ? s.state + "|" + (s.since || "") : "";
        const was = sig.current.get(k);
        sig.current.set(k, now);
        if (front.has(k)) next.delete(k);
        else if (was !== undefined && was !== now) next.add(k);
      }
      for (const k of next) if (!all.some((t) => tabKey(t) === k)) next.delete(k);
      return next.size === u.size && [...next].every((k) => u.has(k)) ? u : next;
    });
  }, [seats, panes]);

  // A tab's frame is made the first time the tab is in front, and kept (its terminal stays attached) while it is behind.
  const made = useRef(new Set<string>());

  const clearDrag = () => {
    setDrag(null);
    setOver(null);
  };
  const drop = (e: DragEvent) => {
    e.preventDefault();
    const from = drag;
    const to = over;
    clearDrag();
    if (!from || !to) return;
    if (to.kind === "strip") update((l) => move(l, from, { pane: to.pane, at: to.at }));
    else if (to.split) update((l) => split(l, from));
    else update((l) => move(l, from, { pane: to.pane, at: l.panes[to.pane]?.tabs.length ?? 0 }));
  };
  const overBody = (p: number, e: DragEvent<HTMLElement>) => {
    if (!drag) return;
    e.preventDefault();
    const r = e.currentTarget.getBoundingClientRect();
    if (panes.length === 1) {
      const after = orient === "row" ? e.clientX > r.left + r.width / 2 : e.clientY > r.top + r.height / 2;
      setOver(after && panes[0].tabs.length > 1 ? { kind: "body", pane: p, split: true } : null);
    } else setOver(p !== drag.pane ? { kind: "body", pane: p } : null);
  };

  const sizeTo = useCallback(
    (ratio: number) => {
      const r = room.current?.getBoundingClientRect();
      if (!r) return;
      const size = orient === "row" ? r.width : r.height;
      const lo = MIN_PANE / size;
      const hi = 1 - MIN_PANE / size;
      update((l) => setRatio(l, lo > hi ? 0.5 : Math.min(hi, Math.max(lo, ratio))));
    },
    [orient, update],
  );

  return (
    <main className={`${css.ws} ${phone ? css.phone : ""} ${sizing ? css.sizing : ""}`} aria-label={tr("Workspace")}>
      <div className={css.panes} ref={room} style={{ flexDirection: orient === "row" ? "row" : "column" }}>
        {panes.map((pane, p) => {
          const last = p === panes.length - 1;
          return (
            <Fragment key={p}>
              {p === 1 && (
                <Divider
                  orient={orient}
                  room={room}
                  onSize={sizeTo}
                  onSizing={setSizing}
                  onReset={() => sizeTo(0.5)}
                />
              )}
              <section
                className={css.pane}
                style={p === 0 && panes.length > 1 ? { flex: `0 0 calc(${layout.ratio * 100}% - .5px)` } : undefined}
                aria-label={tr("Pane") + " " + (p + 1)}
                onPointerDown={() => update((l) => focusPane(l, p))}
              >
                <Strip
                  pane={p}
                  tabs={pane.tabs}
                  active={pane.active}
                  focused={focus === p}
                  last={last}
                  phone={phone}
                  orient={orient}
                  seats={seats}
                  single={panes.length === 1}
                  hasEmptyPane={panes.some(p => !p.tabs.length)}
                  unseen={unseen}
                  pickable={pickable}
                  ready={ready}
                  drag={drag}
                  over={over?.kind === "strip" && over.pane === p ? over : null}
                  onDragStart={setDrag}
                  onDragEnd={clearDrag}
                  onOver={setOver}
                  onDrop={drop}
                  update={update}
                />
                <div className={css.body}>
                  {pane.tabs.length === 0 ? (
                    <div className={css.empty}>
                      {focus !== p && panes.every(other => !other.tabs.length) ? (
                        <button className={css.openHere} type="button" onClick={() => update(l => focusPane(l, p))}>{tr("Open here")}</button>
                      ) : <>
                      <h2>{tr("Open a role")}</h2>
                      <Picker
                        inline
                        seats={pickable}
                        ready={ready}
                        onPick={(s, kind) => update((l) => open(focusPane(l, p), { seat: s.at + "/" + s.role, kind }))}
                      />
                      </>}
                    </div>
                  ) : (
                    pane.tabs.map((t, i) => {
                      const k = tabKey(t);
                      const live = i === pane.active;
                      if (live) made.current.add(k);
                      if (!made.current.has(k)) return null;
                      const seat = seats.get(t.seat);
                      // Keep the tab when a crew disappears. Do not mount an addressed frame until the board knows it.
                      if (!seat) return live && (
                        <div key={k} className={css.empty}>
                          <h2 role="status">{ready ? t.seat + " " + tr("is unavailable") : tr("Reading crews…")}</h2>
                          {ready && <Picker inline seats={pickable} ready={ready}
                            onPick={(s, kind) => update(l => open(focusPane(l, p), { seat: s.at + "/" + s.role, kind }))} />}
                        </div>
                      );
                      return <Frame key={k} tab={t} seat={seat} pane={p} live={live} />;
                    })
                  )}
                  {drag && (
                    <div className={css.layer} onDragOver={(e) => overBody(p, e)} onDrop={drop}>
                      {over?.kind === "body" && over.pane === p && (
                        <div className={`${css.hint} ${over.split ? (orient === "row" ? css.right : css.below) : ""}`} />
                      )}
                    </div>
                  )}
                </div>
              </section>
            </Fragment>
          );
        })}
      </div>
    </main>
  );
}

// Frame is one tab's page. Chat and Terminal are the pages zmina serves, framed by the cockpit itself.
function Frame({ tab, seat, pane, live }: { tab: Tab; seat: Seat; pane: number; live: boolean }) {
  return <iframe className={live ? css.frame : css.off} data-pane={pane} src={frameSrc(tab, seat)}
    title={tr(tab.kind === "chat" ? "Chat with" : "Terminal of") + " " + tab.seat} />;
}

// The team filter applies to the picker only. The tab always names its own team and crew.
function team(seat: Seat): string {
  return seat.org && seat.org !== seat.at ? seat.org + " · " + seat.at : seat.at;
}

interface StripProps {
  pane: number;
  tabs: Tab[];
  active: number;
  focused: boolean;
  last: boolean;
  phone: boolean;
  orient: Orient;
  seats: Map<string, Seat>;
  single: boolean;
  hasEmptyPane: boolean;
  unseen: Set<string>;
  pickable: Seat[];
  ready: boolean;
  drag: Where | null;
  over: Extract<Over, { kind: "strip" }> | null;
  onDragStart: (w: Where) => void;
  onDragEnd: () => void;
  onOver: (o: Over) => void;
  onDrop: (e: DragEvent) => void;
  update: (fn: (l: Layout) => Layout) => void;
}

function Strip(p: StripProps) {
  const { pane, tabs, active, update } = p;
  const strip = useRef<HTMLDivElement>(null);
  const [pick, setPick] = useState<{ top: number; left: number } | null>(null);
  const plus = useRef<HTMLButtonElement>(null);

  // The place a dragged tab would take: before the first tab whose middle is past the pointer.
  const place = (e: DragEvent) => {
    const els = [...(strip.current?.querySelectorAll<HTMLElement>("[data-tab]") || [])];
    let at = els.length;
    for (let i = 0; i < els.length; i++) {
      const r = els[i].getBoundingClientRect();
      if (e.clientX < r.left + r.width / 2) {
        at = i;
        break;
      }
    }
    const x = at < els.length ? els[at].offsetLeft : els.length ? els[els.length - 1].offsetLeft + els[els.length - 1].offsetWidth : 0;
    return { kind: "strip" as const, pane, at, x };
  };

  // The tab in front is kept in sight when the strip scrolls sideways (a phone's, or a pane with many tabs).
  useEffect(() => {
    const box = strip.current;
    const el = box?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!box || !el) return;
    const left = el.offsetLeft;
    const right = left + el.offsetWidth;
    if (left < box.scrollLeft) box.scrollLeft = left;
    else if (right > box.scrollLeft + box.clientWidth) box.scrollLeft = right - box.clientWidth;
  }, [active, tabs, p.seats]);

  const openPicker = () => {
    const r = plus.current?.getBoundingClientRect();
    if (!r) return;
    setPick((v) => (v ? null : { top: r.bottom + 4, left: Math.max(8, Math.min(r.left, innerWidth - 300 - 8)) }));
  };

  return (
    <div
      className={css.strip}
      onDragOver={(e) => {
        if (!p.drag) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "move";
        p.onOver(place(e));
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node)) p.onOver(null);
      }}
      onDrop={p.onDrop}
    >
      <div className={css.tabs} ref={strip} role="tablist" aria-label={tr("Tabs of pane") + " " + (pane + 1)}>
        {tabs.map((t, i) => (
          <TabItem
            key={tabKey(t)}
            tab={t}
            seat={p.seats.get(t.seat)}
            active={i === active}
            focused={p.focused}
            unseen={p.unseen.has(tabKey(t))}
            dragging={p.drag?.pane === pane && p.drag.at === i}
            draggable={!p.phone}
            onSelect={() => update((l) => activate(l, pane, i))}
            onClose={() => update((l) => close(l, pane, i))}
            onDragStart={() => p.onDragStart({ pane, at: i })}
            onDragEnd={p.onDragEnd}
          />
        ))}
        {p.over && <i className={css.drop} style={{ left: Math.max(0, p.over.x - 1) }} />}
      </div>
      <button ref={plus} type="button" className={css.plus} data-open-role="" aria-label={tr("Open a role")} aria-expanded={!!pick} title={tr("Open a role")} onClick={openPicker}>
        +
      </button>
      {!p.phone && <div className={css.gap} />}
      {pick && (
        <Popover at={pick} onClose={() => setPick(null)}>
          <Picker
            seats={p.pickable}
            ready={p.ready}
            onClose={() => setPick(null)}
            onPick={(s, kind) => {
              setPick(null);
              update((l) => open(focusPane(l, pane), { seat: s.at + "/" + s.role, kind }));
            }}
          />
        </Popover>
      )}
      {p.last && !p.phone && (p.single || p.hasEmptyPane) && (
        <button type="button" className={css.split} onClick={() => update(splitView)}>
          <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" aria-hidden="true">
            <rect x="1.5" y="2.5" width="13" height="11" rx="2" /><path d="M8 3v10" />
          </svg>
          {tr(p.single ? "Split" : "Close split")}
        </button>
      )}
      {p.last && !p.phone && !p.single && (
        <button
          type="button"
          className={css.toggle}
          title={tr(p.orient === "row" ? "Stack panes" : "Side by side")}
          aria-label={tr(p.orient === "row" ? "Stack panes" : "Side by side")}
          onClick={() => update((l) => setOrient(l, l.orient === "row" ? "col" : "row"))}
        >
          {p.orient === "row" ? "⇆" : "⇅"}
        </button>
      )}
    </div>
  );
}

interface TabItemProps {
  tab: Tab;
  seat?: Seat;
  active: boolean;
  focused: boolean;
  unseen: boolean;
  dragging: boolean;
  draggable: boolean;
  onSelect: () => void;
  onClose: () => void;
  onDragStart: () => void;
  onDragEnd: () => void;
}

function TabItem(p: TabItemProps) {
  const { role, at } = parts(p.tab.seat);
  const s = p.seat;
  const where = s ? team(s) : at;
  const kind = tr(p.tab.kind === "chat" ? "Chat" : "Terminal");
  const mark = s?.state === "you" ? "you" : p.unseen ? "unseen" : "";
  return (
    <div
      role="tab"
      tabIndex={0}
      data-tab=""
      aria-selected={p.active}
      className={`${css.tab} ${p.active ? css.active : ""} ${p.active && p.focused ? css.focused : ""} ${p.dragging ? css.dragging : ""} ${mark === "you" ? css.waits : ""}`}
      title={where + " / " + role + " · " + kind}
      aria-label={role + " · " + where + ", " + kind}
      draggable={p.draggable}
      onClick={p.onSelect}
      onMouseDown={(e) => e.button === 1 && e.preventDefault()}
      onAuxClick={(e) => {
        if (e.button === 1) {
          e.preventDefault();
          p.onClose();
        }
      }}
      onKeyDown={(e: ReactKeyboardEvent) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          p.onSelect();
        }
      }}
      onDragStart={(e) => {
        e.dataTransfer.setData(MIME, p.tab.seat);
        e.dataTransfer.setData("text/plain", role);
        e.dataTransfer.effectAllowed = "move";
        // The page changes under a drag that has just begun: after it has.
        setTimeout(p.onDragStart);
      }}
      onDragEnd={p.onDragEnd}
    >
      <span className={`${css.face} ${s?.state === "off" ? css.stopped : ""}`}>
        <Face seat={s || { role }} size={22} state={s?.state} still />
      </span>
      {mark && <span className={`${css.mark} ${mark === "you" ? css.you : ""}`} title={tr(mark === "you" ? "Waits on you" : "New since you looked")} />}
      {/* One line that ends in an ellipsis: the crew, after the name, is cut first. */}
      <span className={css.label}>
        <b>{role}</b>
        <span className={css.crew}> · {where}</span>
      </span>
      <KindGlyph kind={p.tab.kind} />
      <button
        type="button"
        className={css.x}
        aria-label={tr("Close tab") + " " + role}
        title={tr("Close tab · the session keeps running")}
        onClick={(e) => {
          e.stopPropagation();
          p.onClose();
        }}
      >
        ×
      </button>
    </div>
  );
}

// KindGlyph is what a tab shows: a chat (Lucide message-square) or a terminal (Lucide terminal), 14px, in --faint.
function KindGlyph({ kind }: { kind: Kind }) {
  return (
    <svg className={css.kind} viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {kind === "chat" ? (
        <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
      ) : (
        <>
          <polyline points="4 17 10 11 4 5" />
          <line x1="12" x2="20" y1="19" y2="19" />
        </>
      )}
    </svg>
  );
}

// Divider is the line between two panes: it is dragged to share the room, a double click makes them equal.
function Divider({ orient, room, onSize, onSizing, onReset }: { orient: Orient; room: RefObject<HTMLDivElement | null>; onSize: (ratio: number) => void; onSizing: (on: boolean) => void; onReset: () => void }) {
  const [on, setOn] = useState(false);
  const at = (e: { clientX: number; clientY: number }) => {
    const r = room.current?.getBoundingClientRect();
    if (!r) return null;
    return orient === "row" ? (e.clientX - r.left) / r.width : (e.clientY - r.top) / r.height;
  };
  const start = (e: ReactPointerEvent) => {
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      // A pointer that is gone already: the drag still follows the window's own moves.
    }
    setOn(true);
    onSizing(true);
  };
  const stop = () => {
    setOn(false);
    onSizing(false);
  };
  const nudge = (e: ReactKeyboardEvent) => {
    const back = orient === "row" ? "ArrowLeft" : "ArrowUp";
    const fwd = orient === "row" ? "ArrowRight" : "ArrowDown";
    if (e.key !== back && e.key !== fwd) return;
    e.preventDefault();
    const r = room.current?.getBoundingClientRect();
    const first = room.current?.firstElementChild?.getBoundingClientRect();
    if (!r || !first) return;
    const size = orient === "row" ? r.width : r.height;
    const now = (orient === "row" ? first.width : first.height) / size;
    onSize(now + (e.key === fwd ? 0.02 : -0.02));
  };
  return (
    <div
      className={`${css.divider} ${orient === "row" ? css.vert : css.horiz} ${on ? css.on : ""}`}
      role="separator"
      aria-orientation={orient === "row" ? "vertical" : "horizontal"}
      aria-label={tr("Resize panes")}
      tabIndex={0}
      onPointerDown={start}
      onPointerMove={(e) => {
        if (!on) return;
        const v = at(e);
        if (v !== null) onSize(v);
      }}
      onPointerUp={stop}
      onPointerCancel={stop}
      onDoubleClick={onReset}
      onKeyDown={nudge}
    />
  );
}

// Popover holds the picker at the plus: fixed to the screen, closed by Esc or a press anywhere else.
function Popover({ at, onClose, children }: { at: { top: number; left: number }; onClose: () => void; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const off = (e: PointerEvent) => {
      const t = e.target as Element;
      if (!box.current?.contains(t) && !t.closest("[data-open-role]")) onClose();
    };
    document.addEventListener("pointerdown", off);
    return () => document.removeEventListener("pointerdown", off);
  }, [onClose]);
  return (
    <div ref={box} className={css.pop} style={{ top: at.top, left: at.left, display: "flex", flexDirection: "column" }}>
      {children}
    </div>
  );
}

// Picker lists the roles to open: those waiting on him, then those at work, then the rest. Enter opens the highlighted
// one's Terminal, ⌘Enter its Chat.
function Picker({ seats, ready, inline, onPick, onClose }: { seats: Seat[]; ready: boolean; inline?: boolean; onPick: (s: Seat, kind: Kind) => void; onClose?: () => void }) {
  const [q, setQ] = useState("");
  const [hi, setHi] = useState(0);
  const field = useRef<HTMLInputElement>(null);
  const items = useRef<HTMLUListElement>(null);
  useEffect(() => {
    if (!inline) field.current?.focus();
  }, [inline]);
  const rows = useMemo(() => {
    const w = q.trim().toLowerCase();
    return seats
      .filter((s) => !w || (s.role + " " + s.crew + " " + team(s)).toLowerCase().includes(w))
      .sort((a, b) => RANK[a.state] - RANK[b.state] || a.role.localeCompare(b.role, undefined, { numeric: true }) || a.crew.localeCompare(b.crew));
  }, [seats, q]);
  const at = Math.min(hi, Math.max(0, rows.length - 1));
  const key = (e: ReactKeyboardEvent) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = Math.max(0, Math.min(rows.length - 1, at + (e.key === "ArrowDown" ? 1 : -1)));
      setHi(next);
      items.current?.children[next]?.scrollIntoView({ block: "nearest" });
    } else if (e.key === "Enter" && rows[at]) {
      e.preventDefault();
      onPick(rows[at], e.metaKey || e.ctrlKey ? "chat" : "term");
    } else if (e.key === "Escape" && onClose) {
      e.stopPropagation();
      onClose();
    }
  };
  return (
    <div className={`${css.picker} ${inline ? css.inline : ""}`}>
      <input
        ref={field}
        className={css.find}
        type="text"
        placeholder={tr("Find a role")}
        aria-label={tr("Find a role")}
        value={q}
        onChange={(e) => {
          setQ(e.target.value);
          setHi(0);
        }}
        onKeyDown={key}
      />
      <ul ref={items} className={css.list} aria-label={tr("Roles")}>
        {rows.map((s, i) => (
          <li
            key={s.at + "/" + s.role}
            aria-current={i === at ? "true" : undefined}
            className={`${css.row} ${i === at ? css.hi : ""}`}
            onMouseMove={() => i !== at && setHi(i)}
            title={s.role + " · " + team(s)}
            onClick={() => onPick(s, "term")}
          >
            <Face seat={s} size={28} state={s.state} still />
            <span className={css.who}>
              <b>
                {s.role}
                <i> · {team(s)}</i>
              </b>
              <span className={s.state === "you" ? css.you : s.state === "work" ? css.work : ""}>{tr(STATE_WORDS[s.state])}</span>
            </span>
            <span className={css.pick}>
              <button
                type="button"
                aria-label={tr("Chat") + " · " + s.role + " · " + team(s)}
                onClick={(e) => {
                  e.stopPropagation();
                  onPick(s, "chat");
                }}
              >
                {tr("Chat")}
              </button>
              <button
                type="button"
                aria-label={tr("Terminal") + " · " + s.role + " · " + team(s)}
                onClick={(e) => {
                  e.stopPropagation();
                  onPick(s, "term");
                }}
              >
                {tr("Terminal")}
              </button>
            </span>
          </li>
        ))}
        {rows.length === 0 && <li className={css.none}>{tr(!ready ? "Reading crews…" : q ? "No role by that name" : "No roles")}</li>}
      </ul>
    </div>
  );
}
