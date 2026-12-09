import { useCallback, useState } from "react";

// useStoredSet is a set of names the page keeps between visits (localStorage), starting as first.
export function useStoredSet(name: string, first: string[]): [Set<string>, (key: string) => void] {
  const [set, setSet] = useState(() => {
    try {
      const v = localStorage.getItem(name);
      if (v !== null) return new Set<string>(JSON.parse(v));
    } catch {
      // the default
    }
    return new Set(first);
  });
  const toggle = useCallback(
    (key: string) =>
      setSet((s) => {
        const next = new Set(s);
        if (next.has(key)) next.delete(key);
        else next.add(key);
        try {
          localStorage.setItem(name, JSON.stringify([...next]));
        } catch {
          // the choice lives in the page
        }
        return next;
      }),
    [name],
  );
  return [set, toggle];
}
