import { useEffect, useState } from "react";
import { get } from "../api";
import type { CostState, PeopleState } from "../types";

// usePeople reads what the People view knows beyond the board, every minute while it is open: each seat's money, day
// and finished tasks on this machine, and every crew's spend (peers' included) from the cost the page already reads.
export function usePeople(on: boolean) {
  const [people, setPeople] = useState<PeopleState | null>(null);
  const [cost, setCost] = useState<CostState | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!on) return;
    let live = true;
    let soon = 0;
    // The server reads its figures in the background on the first ask: until both are read, ask again every few seconds.
    const read = () => {
      clearTimeout(soon);
      Promise.all([
        get<PeopleState>("api/people").then((p) => (live && setPeople(p), p.ready), () => null),
        get<CostState>("api/cost").then((c) => (live && setCost(c), c.ready), () => null),
      ]).then(([a, b]) => {
        if (live) setFailed(a === null || b === null);
        if (live && !(a && b)) soon = window.setTimeout(read, 3000);
      });
    };
    read();
    const t = window.setInterval(read, 60_000);
    return () => {
      live = false;
      clearTimeout(soon);
      clearInterval(t);
    };
  }, [on]);
  return { people, cost, failed };
}
