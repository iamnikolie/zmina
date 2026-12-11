import { useCallback, useEffect, useState } from "react";

// Place is what the address keeps: the view, the organization shown, the open card, on People the crew and the seat
// looked at (#view=people&org=imn&crew=default&seat=dev%233; a seat ending in * is a role's family, dev*), and on Docs
// the document open as <crew>/<name> (#view=docs&doc=default/plan). #view=workspace is the Workspace: its panes and
// tabs are kept in the browser, not in the address.
export type View = "board" | "todo" | "people" | "docs" | "workspace";

export interface Place {
  view: View;
  org: string;
  card: string;
  crew: string;
  seat: string;
  doc: string;
  list: "requests" | "checks" | "results";
  item: string;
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
  const view = v === "todo" || v === "people" || v === "docs" || v === "workspace" ? v : "board";
  const people = view === "people";
  const list = h.get("list");
  return {
    view,
    org,
    list: list === "results" || list === "checks" ? list : "requests",
    item: h.get("item") || "",
    card: view === "docs" ? "" : h.get("card") || "",
    crew: people ? h.get("crew") || "" : "",
    seat: people ? h.get("seat") || "" : "",
    doc: view === "docs" ? h.get("doc") || "" : "",
  };
}

// write keeps the place in the address. A step between views or People's levels is a step of the browser's history, so
// Back returns to where he was; a change inside one (the organization, an open card) replaces it.
function write(p: Place, was: Place) {
  const h = new URLSearchParams();
  if (p.view !== "board") h.set("view", p.view);
  if (p.org) h.set("org", p.org);
  if (p.view === "todo") {
    if (p.list !== "requests") h.set("list", p.list);
    if (p.item) h.set("item", p.item);
  }
  if (p.card) h.set("card", p.card);
  if (p.view === "people" && p.crew) h.set("crew", p.crew);
  if (p.view === "people" && p.seat) h.set("seat", p.seat);
  if (p.view === "docs" && p.doc) h.set("doc", p.doc);
  const step = p.view !== was.view || p.crew !== was.crew || p.seat !== was.seat || p.doc !== was.doc;
  if (step) history.pushState(null, "", "#" + h.toString());
  else history.replaceState(null, "", "#" + h.toString());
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
    addEventListener("popstate", on);
    return () => {
      removeEventListener("hashchange", on);
      removeEventListener("popstate", on);
    };
  }, []);
  const change = useCallback((c: Partial<Place>) => {
    setPlace((p) => {
      const next = { ...p, ...c };
      if (next.org !== p.org) next.item = "";
      if (next.view !== "people") {
        next.crew = "";
        next.seat = "";
      }
      if (next.view !== "docs") next.doc = "";
      else next.card = "";
      write(next, p);
      return next;
    });
  }, []);
  return [place, change];
}
