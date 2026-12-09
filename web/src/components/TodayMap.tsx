// The day's map: the roles that worked today, the projects they worked in, what came out of each; lines join them. At
// rest each project hangs from the role that did its last step, and down to what came of it; a role or a project under
// the pointer shows every line it has, and the rest of the map steps back. A project opens to its tasks.
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { ago, clock, subject } from "../format";
import { errText, get } from "../api";
import type { Today } from "../types";
import css from "./TodayMap.module.css";

const EVERY = 15000;
const roleOf = (key: string) => key.slice(key.lastIndexOf("/") + 1);
const KINDS: Record<string, string> = { mr: "merge requests", commit: "commits", branch: "branches", link: "links", file: "files" };

export function TodayMap({ org }: { org: string }) {
  const [day, setDay] = useState<Today | null>(null);
  const [failed, setFailed] = useState("");
  const [open, setOpen] = useState("");
  const [focus, setFocus] = useState("");
  const map = useRef<HTMLDivElement>(null);
  const [paths, setPaths] = useState<{ d: string; cls: string }[]>([]);
  const [lit, setLit] = useState<Set<string> | null>(null);
  const [box, setBox] = useState({ w: 0, h: 0 });

  useEffect(() => {
    let gone = false;
    const load = () =>
      get<Today>("api/board/today", org ? { org } : undefined).then(
        (d) => !gone && (setDay(d), setFailed("")),
        (e) => !gone && setFailed(errText(e)),
      );
    load();
    const t = setInterval(load, EVERY);
    return () => {
      gone = true;
      clearInterval(t);
    };
  }, [org]);

  // hue is a role's colour, the same for the same role everywhere on the map: the roles of the top row take the eight
  // in their order, so no two of the first eight share one; a role past them, or off the row, takes one by its name.
  const hues = new Map<string, string>();
  for (const r of day?.roles || []) if (!hues.has(r.role)) hues.set(r.role, css["r" + (hues.size % 8)]);
  const hue = (role: string) => {
    const h = hues.get(role);
    if (h) return h;
    let n = 0;
    for (const ch of role) n = (n * 31 + ch.charCodeAt(0)) >>> 0;
    return css["r" + (n % 8)];
  };

  const wire = useCallback(() => {
    const m = map.current;
    if (!m) return;
    const b = m.getBoundingClientRect();
    const at = (n: Element, edge: "top" | "bottom") => {
      const r = n.getBoundingClientRect();
      return [r.left + r.width / 2 - b.left, (edge === "top" ? r.top : r.bottom) - b.top];
    };
    const roleList = [...m.querySelectorAll<HTMLElement>("[data-role]")];
    const roleNodes = new Map(roleList.map((n) => [n.dataset.role!, n]));
    const lane = new Map(roleList.map((n, i) => [n.dataset.role!, roleList.length > 1 ? i / (roleList.length - 1) : 0.5]));
    const out: { d: string; cls: string }[] = [];
    const on = new Set<string>();
    for (const p of m.querySelectorAll<HTMLElement>("[data-proj]")) {
      const key = p.dataset.proj!;
      const [px, py] = at(p, "top");
      const keys = p.dataset.roles!.split(" ");
      const mine = focus === key;
      const drawn = focus ? keys.filter((k) => mine || k === focus) : keys.filter((k) => roleOf(k) === p.dataset.last).slice(0, 1);
      for (const k of drawn) {
        const r = roleNodes.get(k);
        if (!r) continue;
        on.add(k);
        on.add(key);
        const [rx, ry] = at(r, "bottom");
        const mid = ry + (py - ry) * (focus ? 0.5 : 0.2 + 0.6 * lane.get(k)!);
        out.push({ d: `M${rx} ${ry} V${mid} H${px} V${py}`, cls: hue(roleOf(k)) + (focus ? " " + css.on : "") });
      }
      const o = m.querySelector(`[data-out="${CSS.escape(key)}"]`);
      if (o) {
        const [ax, ay] = at(p, "bottom");
        const [, by] = at(o, "top");
        out.push({ d: `M${ax} ${ay} V${by}`, cls: css.plain });
      }
    }
    setBox({ w: b.width, h: m.scrollHeight });
    setPaths(out);
    setLit(focus ? (on.add(focus), on) : null);
    // hue reads the roles of the day drawn, which the day already names.
  }, [focus, day]);

  useLayoutEffect(() => {
    wire();
  }, [wire, open]);
  useEffect(() => {
    const m = map.current;
    if (!m) return;
    const ro = new ResizeObserver(() => wire());
    ro.observe(m);
    return () => ro.disconnect();
  }, [wire, day]);

  if (failed && !day) return <p className={css.empty}>The day's map did not load: {failed}</p>;
  if (!day) return <p className={css.empty}>reading</p>;
  if (!day.projects.length) return <p className={css.empty}>Nothing done yet today.</p>;

  const now = new Date(day.now).getTime();
  const dim = (k: string) => (lit && !lit.has(k) ? css.dim : "");
  const cols = { "--n": day.projects.length } as React.CSSProperties;
  return (
    <main className={css.today} aria-label="Today">
      <div className={css.map} ref={map} onPointerLeave={() => setFocus("")}>
        <svg className={css.wires} width={box.w} height={box.h} aria-hidden="true">
          {paths.map((p, i) => (
            <path key={i} d={p.d} className={p.cls} />
          ))}
        </svg>
        <div className={css.roles}>
          {day.roles.map((r) => (
            <div
              key={r.key}
              data-role={r.key}
              className={`${css.role} ${hue(r.role)} ${r.busy ? css.busy : ""} ${dim(r.key)}`}
              title={r.crew + " / " + r.role + (r.busy ? " · at work now" : "")}
              onPointerEnter={() => setFocus(r.key)}
            >
              <span className={css.dot} />
              <span className={css.name}>{r.role}</span>
              <span className={css.sub}>
                {r.done ? r.done + " done" : "at work"}
                {org ? "" : " · " + r.crew}
              </span>
            </div>
          ))}
        </div>
        <div className={css.grid} style={cols}>
          {day.projects.map((p) => {
            const isOpen = open === p.key;
            return (
              <article
                key={p.key}
                data-proj={p.key}
                data-roles={p.roles.join(" ")}
                data-last={p.last.role}
                className={`${css.proj} ${isOpen ? css.open : ""} ${dim(p.key)}`}
                tabIndex={0}
                role="button"
                aria-expanded={isOpen}
                onPointerEnter={() => setFocus(p.key)}
                onClick={() => setOpen(isOpen ? "" : p.key)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    setOpen(isOpen ? "" : p.key);
                  }
                }}
              >
                <header className={css.ph}>
                  <b>{p.name}</b>
                  <span className={css.sub}>{org ? "" : p.crew}</span>
                </header>
                <div className={css.last}>
                  <span className={`${css.who} ${hue(p.last.role)}`}>{p.last.role}</span>
                  <span>{p.last.text}</span>
                </div>
                <div className={css.marks}>
                  {Array.from({ length: 16 }, (_, i) => {
                    const k = p.marks[p.marks.length - 16 + i];
                    return <i key={i} className={k ? hue(roleOf(k)) : ""} />;
                  })}
                </div>
                <footer className={css.pf}>
                  <span className={css.dots}>
                    {p.roles.map((k) => (
                      <i key={k} className={hue(roleOf(k))} title={roleOf(k)} />
                    ))}
                  </span>
                  <span>
                    {p.done + (p.done === 1 ? " task" : " tasks")} · {ago(p.at, now)} ago
                  </span>
                </footer>
                {isOpen && (
                  <ol className={css.items}>
                    {p.items.map((it, i) => (
                      <li key={i}>
                        <span className={css.age}>{clock(it.at)}</span>
                        <span className={css.lt}>{subject(it.text)}</span>
                        <span className={css.age}>{it.role}</span>
                      </li>
                    ))}
                  </ol>
                )}
              </article>
            );
          })}
        </div>
        <div className={css.grid} style={cols}>
          {day.projects.map((p) => (
            <div key={p.key} data-out={p.key} className={`${css.out} ${p.outs ? "" : css.none} ${dim(p.key)}`}>
              <span className={css.folder} />
              <div>
                <b>{p.outs ? KINDS[p.out[0]?.kind] || "outputs" : "no output named"}</b>
                <span className={css.sub}>
                  {p.outs ? p.out.map((o) => o.text).join(" · ") + (p.outs > p.out.length ? " · +" + (p.outs - p.out.length) : "") : "the handoffs name none"}
                </span>
              </div>
            </div>
          ))}
        </div>
        {!!day.more && <p className={css.more}>+{day.more} more projects worked in today</p>}
      </div>
    </main>
  );
}
