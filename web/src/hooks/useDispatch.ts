import { useEffect, useState } from "react";

// A crew's dispatcher as the People page shows it on the dispatcher's own page (D-26): where work goes, its standing
// orders, the owner's notes, its limits, and its day. Read-only: a rule changes by the owner's word to the session.
// The rules' texts come in the owner's language once they are said (lang set), each with the crew file's English beside
// it (said, why_said, what_said, notes_said); until then, or at a spent cap, they are the English alone.
export interface DispatchInfo {
  crew: string;
  say: string;
  org: string;
  dispatcher: string;
  runtime: string;
  applies: boolean;
  routes: { group: string; what: string; what_said?: string; roles: string[]; today?: number }[];
  busy?: string;
  orders: { id: string; says: string; said?: string; why?: string; why_said?: string; week: number }[];
  notes: string[];
  notes_said?: string[];
  lang?: string;
  limits: { nudges: number; owner: number; window: string };
  day: { at: string; by: string; text: string; cost?: number }[];
  by_order: number;
  by_model: number;
  cost: number;
  runs: number;
  asks_today: number;
  nudged: number;
  // which node dispatches the crew now in its organization: "home alpha", "standing in on beta since 14:05, home unreachable"
  dispatches?: string;
  err?: string;
}

// useDispatch reads every local crew's dispatcher while on is set (a crew or a seat of People is open), every 30s.
export function useDispatch(on: boolean): DispatchInfo[] {
  const [list, setList] = useState<DispatchInfo[]>([]);
  useEffect(() => {
    if (!on) return;
    let live = true;
    const read = () =>
      fetch("api/dispatch")
        .then((r) => (r.ok ? r.json() : []))
        .then((d: DispatchInfo[]) => live && setList(d || []))
        .catch(() => {});
    read();
    const t = window.setInterval(read, 30_000);
    return () => {
      live = false;
      window.clearInterval(t);
    };
  }, [on]);
  return list;
}
