// The Workspace's layout: up to two panes, each a strip of tabs, a tab being one role's Chat or Terminal. Plain functions
// over a plain value, so the page keeps it as state and the browser keeps it between visits (D-24 w1-w8).
import { createContext, useCallback, useEffect, useState } from "react";

export type Kind = "chat" | "term";
// seat is a role as the board names it (seatKey: `${crew key}/${role}`), kind what the tab shows of it.
export interface Tab {
  seat: string;
  kind: Kind;
}
export interface Pane {
  tabs: Tab[];
  active: number;
}
export type Orient = "row" | "col";
export interface Layout {
  orient: Orient;
  ratio: number; // the first pane's share of the room
  panes: Pane[];
  focus: number; // the pane that takes a tab opened from elsewhere
}

export const PHONE = 860; // a screen this wide or less shows one pane (D-24 w8)
export const MIN_PANE = 320;
const KEY = "zmina.workspace.v1";
const KEY_NARROW = KEY + ".narrow";
const MAX_TABS = 24;

export const tabKey = (t: Tab) => t.seat + "|" + t.kind;
export const sameTab = (a: Tab, b: Tab) => a.seat === b.seat && a.kind === b.kind;
const blank = (): Pane => ({ tabs: [], active: 0 });

export const initial = (panes: number): Layout => ({ orient: "row", ratio: 0.5, panes: Array.from({ length: panes }, blank), focus: 0 });

// read takes what the browser kept, and anything that is not a layout is the start.
function read(key: string, panes: number): Layout {
  try {
    const v = JSON.parse(localStorage.getItem(key) || "null");
    if (!v || !Array.isArray(v.panes)) return initial(1);
    const seen = new Set<string>();
    const ps: Pane[] = v.panes.slice(0, panes).map((p: { tabs?: unknown[]; active?: unknown }) => {
      const tabs = (Array.isArray(p?.tabs) ? p.tabs : [])
        .filter((t): t is Tab => !!t && typeof (t as Tab).seat === "string" && ((t as Tab).kind === "chat" || (t as Tab).kind === "term"))
        .map((t) => ({ seat: t.seat, kind: t.kind }))
        .filter((t) => {
          const k = tabKey(t);
          if (seen.has(k)) return false;
          seen.add(k);
          return true;
        })
        .slice(0, MAX_TABS);
      const active = typeof p?.active === "number" ? Math.min(Math.max(0, Math.floor(p.active)), Math.max(0, tabs.length - 1)) : 0;
      return { tabs, active };
    });
    while (ps.length < Math.min(panes, 1)) ps.push(blank());
    const ratio = typeof v.ratio === "number" && v.ratio > 0.05 && v.ratio < 0.95 ? v.ratio : 0.5;
    const focus = typeof v.focus === "number" && v.focus >= 0 && v.focus < ps.length ? Math.floor(v.focus) : 0;
    return { orient: v.orient === "col" ? "col" : "row", ratio, panes: ps, focus };
  } catch {
    return initial(1);
  }
}

function write(key: string, l: Layout) {
  try {
    localStorage.setItem(key, JSON.stringify(l));
  } catch {
    // The layout lives in the page.
  }
}

export interface Where {
  pane: number;
  at: number;
}

export function find(l: Layout, t: Tab): Where | null {
  for (let p = 0; p < l.panes.length; p++) {
    const at = l.panes[p].tabs.findIndex((x) => sameTab(x, t));
    if (at >= 0) return { pane: p, at };
  }
  return null;
}

const withPane = (l: Layout, p: number, pane: Pane): Layout => ({ ...l, panes: l.panes.map((x, i) => (i === p ? pane : x)) });

// activate brings a tab to the front of its pane and gives the pane the focus.
export function activate(l: Layout, pane: number, at: number): Layout {
  const p = l.panes[pane];
  if (!p || at < 0 || at >= p.tabs.length) return l;
  if (p.active === at && l.focus === pane) return l;
  return { ...withPane(l, pane, { ...p, active: at }), focus: pane };
}

export const focusPane = (l: Layout, pane: number): Layout => (l.focus === pane || !l.panes[pane] ? l : { ...l, focus: pane });

// open puts a tab at the end of the focused pane, or brings it forward where it already is.
export function open(l: Layout, t: Tab): Layout {
  const at = find(l, t);
  if (at) return activate(l, at.pane, at.at);
  const pane = l.panes[l.focus] ? l.focus : 0;
  const p = l.panes[pane];
  if (p.tabs.length >= MAX_TABS) return l;
  return { ...withPane(l, pane, { tabs: [...p.tabs, t], active: p.tabs.length }), focus: pane };
}

// tidy takes empty panes away, once there is another to take the room; the focus stays on the pane it was on.
function tidy(l: Layout): Layout {
  if (l.panes.length < 2) return l;
  const keep = l.panes.filter((p) => p.tabs.length > 0);
  if (keep.length === l.panes.length || keep.length === 0) return l;
  const was = l.panes[l.focus];
  return { ...l, panes: keep, focus: Math.max(0, keep.indexOf(was)) };
}

export function close(l: Layout, pane: number, at: number): Layout {
  const p = l.panes[pane];
  if (!p || !p.tabs[at]) return l;
  const tabs = p.tabs.filter((_, i) => i !== at);
  const active = Math.max(0, Math.min(tabs.length - 1, at < p.active ? p.active - 1 : at === p.active ? Math.min(at, tabs.length - 1) : p.active));
  return tidy(withPane(l, pane, { tabs, active }));
}

// move takes a tab out of its pane and puts it into `to` before the tab at index `at` (the end when at is the length).
export function move(l: Layout, from: Where, to: Where): Layout {
  const src = l.panes[from.pane];
  const dst = l.panes[to.pane];
  const tab = src?.tabs[from.at];
  if (!tab || !dst) return l;
  if (from.pane === to.pane) {
    let at = to.at;
    if (at > from.at) at -= 1;
    if (at === from.at) return activate(l, from.pane, from.at);
    const tabs = src.tabs.filter((_, i) => i !== from.at);
    tabs.splice(at, 0, tab);
    return { ...withPane(l, from.pane, { tabs, active: at }), focus: from.pane };
  }
  const left = src.tabs.filter((_, i) => i !== from.at);
  const right = [...dst.tabs];
  right.splice(Math.min(to.at, right.length), 0, tab);
  const out: Pane = { tabs: left, active: Math.min(src.active > from.at ? src.active - 1 : src.active, Math.max(0, left.length - 1)) };
  const into: Pane = { tabs: right, active: Math.min(to.at, right.length - 1) };
  return tidy({ ...l, panes: l.panes.map((x, i) => (i === from.pane ? out : i === to.pane ? into : x)), focus: to.pane });
}

// A deliberate split shares the space with a new picker when only one tab is open.
// With multiple tabs, move the active one to the new pane. Closing an unused split never loses a tab.
export function splitView(l: Layout): Layout {
  if (l.panes.length === 2) {
    const keep = l.panes.find(p => p.tabs.length);
    return l.panes.every(p => p.tabs.length) ? l : { ...l, panes: [keep || blank()], focus: 0 };
  }
  const first = l.panes[0];
  return first.tabs.length > 1
    ? split(l, { pane: 0, at: first.active })
    : { ...l, panes: [first, blank()], focus: 1 };
}

// split makes a second pane of one tab of the only pane, after it (to the right, or below).
export function split(l: Layout, from: Where): Layout {
  const src = l.panes[from.pane];
  const tab = src?.tabs[from.at];
  if (l.panes.length !== 1 || !tab || src.tabs.length < 2) return l;
  const left = src.tabs.filter((_, i) => i !== from.at);
  return { ...l, panes: [{ tabs: left, active: Math.min(src.active > from.at ? src.active - 1 : src.active, left.length - 1) }, { tabs: [tab], active: 0 }], focus: 1 };
}

export const setOrient = (l: Layout, orient: Orient): Layout => (l.orient === orient ? l : { ...l, orient });
export const setRatio = (l: Layout, ratio: number): Layout => (l.ratio === ratio ? l : { ...l, ratio });

// useWorkspace keeps the two layouts (wide, and the phone's one pane) and writes each when it changes.
export function useWorkspace(phone: boolean) {
  const [both, setBoth] = useState(() => ({ wide: read(KEY, 2), narrow: read(KEY_NARROW, 1) }));
  useEffect(() => write(KEY, both.wide), [both.wide]);
  useEffect(() => write(KEY_NARROW, both.narrow), [both.narrow]);
  const layout = phone ? both.narrow : both.wide;
  const update = useCallback(
    (fn: (l: Layout) => Layout) =>
      setBoth((b) => {
        const k = phone ? "narrow" : "wide";
        const next = fn(b[k]);
        return next === b[k] ? b : { ...b, [k]: next };
      }),
    [phone],
  );
  return { layout, update };
}

// WorkspaceContext lets a session's head open that role in the Workspace (⧉): it opens the tab and goes there.
export const WorkspaceContext = createContext<((seat: string, kind: Kind) => void) | null>(null);
