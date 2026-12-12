import { useEffect, useMemo, useRef, useState } from "react";
import type { BoardState, Card } from "../types";

type Visit = { at: string; cards: Record<string, string> };

function read(name: string): Visit | null {
  try {
    const v = JSON.parse(localStorage.getItem(name) || "null");
    if (v && typeof v.at === "string" && Number.isFinite(Date.parse(v.at)) &&
        v.cards && typeof v.cards === "object" && !Array.isArray(v.cards) &&
        Object.values(v.cards).every(x => typeof x === "string")) return v;
  } catch { /* No comparison if the browser forgot it. */ }
  return null;
}

function status(c: Card) {
  return JSON.stringify([c.column, c.waits, c.need_at, c.need_id, c.need_kind, c.impact?.revision,
    c.asks?.id, c.done, c.of, c.since, c.role, c.roles?.slice().sort()]);
}

// Only save identities and status, never titles, questions, notes or document contents.
// A hidden tab keeps its last *visible* reading until the owner returns.
export function useBoardChanges(board: BoardState | null, org: string) {
  const name = "zmina.board.visit.v1." + encodeURIComponent(org);
  const [visit, setVisit] = useState(0);
  const previous = useMemo(() => read(name), [name, visit]);
  const current = useMemo(() => {
    if (!board) return;
    const cards = board.cards.filter(c => !org || c.org === org);
    const snapshot = { at: board.now, cards: Object.fromEntries(cards.map(c => [c.key, status(c)])) };
    return { cards, snapshot };
  }, [board, org]);
  const last = useRef<Visit | undefined>(undefined);
  useEffect(() => {
    last.current = undefined;
    function save() {
      const reading = last.current;
      if (!reading) return;
      try {
        const old = read(name);
        if (!old || Date.parse(old.at) <= Date.parse(reading.at)) localStorage.setItem(name, JSON.stringify(reading));
      } catch { /* Private browsing is supported. */ }
    }
    function visibility() {
      if (document.hidden) save();
      else setVisit(n => n + 1);
    }
    document.addEventListener("visibilitychange", visibility);
    window.addEventListener("pagehide", save);
    return () => {
      save();
      document.removeEventListener("visibilitychange", visibility);
      window.removeEventListener("pagehide", save);
    };
  }, [name]);
  useEffect(() => {
    if (!document.hidden && current) last.current = current.snapshot;
  }, [current, visit]);
  if (!previous || !current) return null;
  const added = current.cards.filter(c => !Object.hasOwn(previous.cards, c.key));
  const changed = current.cards.filter(c => Object.hasOwn(previous.cards, c.key) && previous.cards[c.key] !== current.snapshot.cards[c.key]);
  const left = Object.keys(previous.cards).filter(k => !Object.hasOwn(current.snapshot.cards, k)).length;
  return { at: previous.at, added, changed, left };
}
