import { useCallback, useState } from "react";
import type { Filter } from "../components/Bar";

const KEY = "zmina-filter";

// useStoredFilter is the board's quick filter, kept between visits (localStorage).
export function useStoredFilter(): [Filter, (f: Partial<Filter>) => void] {
  const [f, setF] = useState<Filter>(() => {
    try {
      const v = JSON.parse(localStorage.getItem(KEY) || "{}");
      return { project: String(v.project || ""), waits: String(v.waits || "") };
    } catch {
      return { project: "", waits: "" };
    }
  });
  const set = useCallback(
    (c: Partial<Filter>) =>
      setF((p) => {
        const next = { ...p, ...c };
        try {
          localStorage.setItem(KEY, JSON.stringify(next));
        } catch {
          // the choice lives in the page
        }
        return next;
      }),
    [],
  );
  return [f, set];
}
