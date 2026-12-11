import { useEffect, useMemo } from "react";
import type { Card } from "../types";

// Store only stable action identities and opaque revisions. The comparison
// stays fixed while this Todo visit receives updates from the board stream.
export function useDecisionVisit(items: Card[], org: string, ready: boolean) {
  const name = "zmina.todo.visit.v1." + encodeURIComponent(org);
  const old = useMemo((): Record<string, string> | null => {
    try {
      const record = JSON.parse(localStorage.getItem(name) || "null");
      return record && typeof record === "object" && !Array.isArray(record) ? record : null;
    } catch { return null; }
  }, [name]);
  const current: Record<string, string> = Object.create(null);
  const changed = new Set<string>();
  let added = 0;
  for (const c of items) {
    const key = JSON.stringify([c.at, c.key, c.need_at, c.need_id || c.id, c.column]);
    current[key] = c.impact?.revision || c.since || "";
    if (!old || old[key] === current[key]) continue;
    if (!(key in old)) added++;
    changed.add(c.key);
  }
  const left = old ? Object.keys(old).filter(k => !(k in current)).length : 0;
  const snapshot = JSON.stringify(current);
  useEffect(() => {
    if (!ready) return;
    try { localStorage.setItem(name, snapshot); } catch { /* Visiting still works without storage. */ }
  }, [ready, name, snapshot]);
  return { previous: !!old, changed, added, edited: changed.size - added, left };
}
