import { useCallback, useEffect, useState } from "react";

// Place is what the address keeps: the view, the organization shown and the open card (#view=today&org=imn&card=…).
export interface Place {
  view: "board" | "todo" | "today";
  org: string;
  card: string;
}

// The organization last chosen is kept between visits: an address that names none opens on it ("" is all of them).
const ORG = "zmina.org";

function stored(): string {
  try {
    return localStorage.getItem(ORG) || "";
  } catch {
    return "";
  }
}

function read(): Place {
  const h = new URLSearchParams(location.hash.slice(1));
  const v = h.get("view");
  const org = h.has("org") ? h.get("org") || "" : stored();
  return { view: v === "today" || v === "todo" ? v : "board", org, card: h.get("card") || "" };
}

function write(p: Place) {
  const h = new URLSearchParams();
  if (p.view !== "board") h.set("view", p.view);
  if (p.org) h.set("org", p.org);
  if (p.card) h.set("card", p.card);
  history.replaceState(null, "", "#" + h.toString());
  try {
    localStorage.setItem(ORG, p.org);
  } catch {
    // A browser that keeps nothing opens on all of them.
  }
}

export function useHashState(): [Place, (change: Partial<Place>) => void] {
  const [place, setPlace] = useState(read);
  useEffect(() => {
    const on = () => setPlace(read());
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  const change = useCallback((c: Partial<Place>) => {
    setPlace((p) => {
      const next = { ...p, ...c };
      write(next);
      return next;
    });
  }, []);
  return [place, change];
}
