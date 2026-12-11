// What the owner looks at, told to the session (cmd/ui_seat_view.go): the view, the organization, the open card and its
// open parts, the Todo card in front of him, the cards in sight, the text he selected and his last steps. The page says it
// when it changes and every 25 seconds while it is in front; the session's hook reads it with each of his messages.
import type { Card, Part } from "./types";

export interface ScreenCard {
  id?: string;
  kind?: string;
  crew?: string;
  org?: string;
  role?: string;
  column?: string;
  title?: string;
  now?: string;
  on?: string;
  done?: number;
  of?: number;
}

export interface ScreenColumn {
  name: string;
  count: number;
  folded?: boolean;
  shown?: ScreenCard[];
}

interface Said {
  view?: string;
  org?: string;
  narrow?: boolean;
  open?: ScreenCard;
  todo?: { at: number; of: number; card: ScreenCard };
  doc?: { crew: string; name: string; title?: string; rev?: number; of?: number };
  columns?: ScreenColumn[];
  selection?: string;
  trail?: { t: number; what: string }[];
}

export const screenCard = (c: Card): ScreenCard => ({
  id: c.id,
  kind: c.kind,
  crew: c.at, // the crew as zmina names it here: <crew>, or <node>/<crew> for another node's
  org: c.org,
  role: c.role,
  column: c.column,
  title: c.title,
  now: c.now,
  on: c.on,
  done: c.done,
  of: c.of,
});

export const partCard = (p: Part, crew: string): ScreenCard => ({
  id: p.id,
  kind: "work",
  crew: p.crew || crew,
  title: p.gets || p.title,
  now: p.status.state === "done" ? "done" : p.now_plain || p.status.now,
  done: p.status.steps_done + p.status.parts_done,
  of: p.status.steps + p.status.parts,
});

const tab = globalThis.crypto?.randomUUID?.() || Math.random().toString(36).slice(2) + Date.now().toString(36);
const said: Said = {};
const parts = new Map<string, ScreenCard>();
const TRAIL = 8;
let moved = Date.now();
let timer = 0;
let last = "";
let started = false;

function send(force = false, closed = false) {
  const what = JSON.stringify({ ...said, parts: [...parts.values()] });
  if (!force && !closed && what === last) return;
  last = what;
  const body = {
    ...JSON.parse(what),
    tab,
    closed,
    hidden: document.visibilityState !== "visible",
    idle: Math.round((Date.now() - moved) / 1000),
  };
  fetch("api/seat/view", {
    method: "POST",
    keepalive: true,
    headers: { "Content-Type": "application/json", "X-Zmina": "1" },
    body: JSON.stringify(body),
  }).catch(() => {
    // The session goes without it until the next change or beat.
    last = "";
  });
}

// tell changes what the page says it shows; it goes out a moment later, once, whatever changed meanwhile.
export function tell(change: Partial<Said>) {
  Object.assign(said, change);
  clearTimeout(timer);
  timer = window.setTimeout(send, 300);
}

// tellPart says a part of the open work is open under its row (a card) or closed (none).
export function tellPart(id: string, card?: ScreenCard) {
  if (card) parts.set(id, card);
  else parts.delete(id);
  tell({});
}

// step adds a place he went to his last steps.
export function step(what: string) {
  const trail = said.trail || [];
  if (trail.at(-1)?.what === what) return;
  tell({ trail: [...trail, { t: Date.now(), what }].slice(-TRAIL) });
}

// startScreen listens for his moves, the selection, the page going to the background or away; once a page.
export function startScreen() {
  if (started) return;
  started = true;
  const move = () => (moved = Date.now());
  for (const e of ["pointerdown", "keydown", "wheel", "scroll", "touchstart"]) addEventListener(e, move, { capture: true, passive: true });
  document.addEventListener("visibilitychange", () => send(true));
  addEventListener("pagehide", () => send(true, true));
  addEventListener("pageshow", () => send(true));
  window.setInterval(() => document.visibilityState === "visible" && send(true), 25_000);

  // A selection in the session's terminal is its own: the board's selection is kept until he selects or clicks there.
  let selTimer = 0;
  document.addEventListener("selectionchange", () => {
    clearTimeout(selTimer);
    selTimer = window.setTimeout(() => {
      const sel = document.getSelection();
      const at = sel?.anchorNode instanceof Element ? sel.anchorNode : sel?.anchorNode?.parentElement;
      if (at?.closest(".xterm")) return;
      const text = (sel?.toString() || "").trim();
      if (text !== (said.selection || "")) tell({ selection: text || undefined });
    }, 400);
  });
}
