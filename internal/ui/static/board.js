// zmina ui — the board. Every piece of work is a card in one of four columns: what waits on the owner, what a role is
// at now, what is handed and waits, what was done today. A card is a task, a talk (a role at work on a line about no
// task) or an ask no task carries. The organizations filter it; the choice stays in the address (#org=name).
"use strict";

const $ = (id) => document.getElementById(id);

function el(tag, cls, ...kids) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  for (const k of kids.flat()) if (k !== null && k !== undefined && k !== false) n.append(k);
  return n;
}
function attrs(n, a) {
  for (const [k, v] of Object.entries(a)) if (v !== undefined && v !== null && v !== "") n.setAttribute(k, v);
  return n;
}

function ago(t, now) {
  const s = Math.max(0, Math.round((now - new Date(t).getTime()) / 1000));
  if (s < 60) return s + "s";
  if (s < 3600) return Math.round(s / 60) + "m";
  if (s < 86400) return Math.round(s / 3600) + "h";
  return Math.round(s / 86400) + "d";
}

const place = (node) => (node || "").split("-")[0];

const COLUMNS = [
  { key: "you", name: "Waits on you", empty: "Nothing waits on you." },
  { key: "work", name: "At work", empty: "No role is at work." },
  { key: "queue", name: "Queued", empty: "Nothing waits its turn." },
  { key: "done", name: "Done today", empty: "Nothing done yet today." },
];

let board = null;
const opened = new Set(); // the folded groups the owner opened
let built = "";
let lost = false;
let only = new URLSearchParams(location.hash.slice(1)).get("org") || "";

const shown = () => (board?.cards || []).filter((c) => !only || c.org === only);

// who is where a talk's line came from: the owner reads it as "you".
const who = (from) => (from === "owner" ? "you" : from);

// subject is a review task's subject: "Review of T-12: …" reads "review: …".
const subject = (t) => (t || "").replace(/^Review of T-\d+:\s*/, "review: ");

// clock is a time of today as the owner reads it: 14:02.
const clock = (t) => new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

// STALE is how long an ask may wait before its age is marked.
const STALE = 3 * 86400 * 1000;

// card is one piece of work: what kind it is when it is no task, its title, then who holds it, where, its id and age.
// The role leads the line, as the answer to who is doing what; values every card shares are left out.
function card(c, now) {
  if (c.column === "done") {
    return attrs(el("div", "line", el("span", "age", clock(c.since)), el("span", "lt", subject(c.title)), el("span", "m-role", c.role)),
      { "data-k": c.key, title: (c.id ? c.id + " · " : "") + c.title });
  }
  const n = attrs(el("article", "card in-" + c.column + " k-" + c.kind), { "data-k": c.key, title: c.title });
  let tag = null;
  if (c.kind === "talk") tag = el("span", "tag talk", "talk");
  n.append(el("p", "title", tag, tag ? " " : null, subject(c.title)));
  const meta = [];
  if (c.kind === "talk") meta.push(el("span", "m-role", c.role), el("span", "", "from " + who(c.from)));
  else if (c.role) meta.push(el("span", "m-role", c.role));
  const where = [];
  // A crew named after its organization (acme-office in acme) says both.
  const named = c.crew && c.org && (c.crew === c.org || c.crew.startsWith(c.org + "-"));
  if (named) where.push(c.crew);
  else {
    if (!only && c.org) where.push(c.org);
    if (c.crew && c.crew !== "default") where.push(c.crew);
  }
  if (where.length) meta.push(el("span", "", where.join(" · ")));
  if (c.node && place(c.node) !== place(board?.self || "")) meta.push(attrs(el("span", "m-where", place(c.node)), { title: c.node }));
  const end = [];
  if (c.on) end.push(attrs(el("span", "m-on", "→ " + c.on), { title: "waits on " + c.on }));
  if (c.id && c.kind === "task") end.push(el("span", "tid", c.id));
  if (c.since) {
    const old = c.column === "you" && now - new Date(c.since).getTime() > STALE;
    end.push(el("span", "age" + (old ? " old" : ""), c.column === "done" ? clock(c.since) : ago(c.since, now)));
  }
  n.append(el("div", "meta", meta, el("span", "end", end)));
  return n;
}

// GROUPS split the owner's column: what holds a role, the decisions asked, the looks.
const GROUPS = [
  { name: "Holds a role", has: (c) => c.kind === "task" },
  { name: "Decide", has: (c) => c.kind === "ask" && c.decide },
  { name: "Look", has: (c) => c.kind === "ask" && !c.decide, fold: true },
];

function column(col, cards, now) {
  const mine = cards.filter((c) => c.column === col.key);
  const sec = attrs(el("section", "col " + col.key), { "data-k": "col:" + col.key, "aria-label": col.name });
  sec.append(el("header", "col-h", el("h2", "", col.name), el("b", mine.length ? "" : "zero", String(mine.length))));
  let body = mine.map((c) => card(c, now));
  if (col.key === "you" && mine.length) {
    body = GROUPS.flatMap((g) => {
      const of = mine.filter(g.has);
      if (!of.length) return [];
      const head = attrs(el("h3", "group", g.name, el("b", "", String(of.length))), { "data-k": "g:" + g.name });
      if (!g.fold) return [head, ...of.map((c) => card(c, now))];
      const open = opened.has(g.name);
      const newest = of.reduce((t, c) => Math.max(t, new Date(c.since || 0).getTime()), 0);
      const b = attrs(el("button", "fold", el("span", "", g.name), el("b", "", String(of.length)),
        el("span", "fold-n", newest ? "newest " + ago(newest, now) : ""), el("span", "fold-w", open ? "hide" : "show")),
        { type: "button", "data-k": "g:" + g.name, "aria-expanded": String(open) });
      b.onclick = () => { open ? opened.delete(g.name) : opened.add(g.name); render(); };
      return [b, ...(open ? of.map((c) => card(c, now)) : [])];
    });
  }
  sec.append(el("div", "cards", mine.length ? body : el("p", "empty", board ? col.empty : "reading")));
  return sec;
}

function renderFilter() {
  const all = board?.cards || [];
  const orgs = [...(board?.orgs || [])];
  for (const c of all) if (c.org && !orgs.includes(c.org)) orgs.push(c.org);
  const chip = (name, label) => {
    const n = all.filter((c) => (!name || c.org === name) && c.column !== "done").length;
    const b = attrs(el("button", "chip" + (only === name ? " on" : ""), label, el("b", "", String(n))),
      { type: "button", "data-k": "org:" + name, "aria-pressed": String(only === name) });
    b.onclick = () => { only = name; history.replaceState(null, "", name ? "#org=" + encodeURIComponent(name) : "#"); render(); };
    return b;
  };
  patch($("filter"), board ? [chip("", "All"), ...orgs.map((o) => chip(o, o))] : []);
}

function renderLive() {
  const live = $("live");
  live.className = "live" + (lost ? " lost" : board ? " on" : "");
  live.querySelector(".word").textContent = lost ? "connection lost" : board ? "live" : "reading crews";
}

function render() {
  const now = board ? new Date(board.now).getTime() : Date.now();
  document.body.classList.toggle("loading", !board);
  const cards = shown();
  patch($("board"), COLUMNS.map((col) => column(col, cards, now)));
  renderFilter();
  renderLive();
}

function newVersion() {
  if ($("reload")) return;
  const b = attrs(el("button", "reload", "New version: reload"), { id: "reload", type: "button" });
  b.onclick = () => location.reload();
  document.querySelector(".top").append(b);
}

function connect() {
  const es = new EventSource("api/board/stream");
  es.addEventListener("state", (e) => {
    board = JSON.parse(e.data);
    lost = false;
    if (!built) built = board.version || "";
    else if (board.version && board.version !== built) { if (document.hidden) location.reload(); else newVersion(); }
    render();
  });
  es.onerror = () => { lost = true; renderLive(); };
}

window.addEventListener("hashchange", () => { only = new URLSearchParams(location.hash.slice(1)).get("org") || ""; render(); });
render();
connect();
