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
const hashed = () => new URLSearchParams(location.hash.slice(1));
let only = hashed().get("org") || "";
let openKey = hashed().get("card") || ""; // the card whose panel is open
const remember = () => {
  const h = new URLSearchParams();
  if (only) h.set("org", only);
  if (openKey) h.set("card", openKey);
  history.replaceState(null, "", "#" + h.toString());
};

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
    return attrs(el("div", "line" + (c.key === openKey ? " sel" : ""), el("span", "age", clock(c.since)), el("span", "lt", subject(c.title)), el("span", "m-role", c.role)),
      { "data-k": c.key, title: (c.id ? c.id + " · " : "") + c.title });
  }
  const n = attrs(el("article", "card in-" + c.column + " k-" + c.kind + (c.key === openKey ? " sel" : "")), { "data-k": c.key, title: c.title });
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
    b.onclick = () => { only = name; remember(); render(); };
    return b;
  };
  patch($("filter"), board ? [chip("", "All"), ...orgs.map((o) => chip(o, o))] : []);
}

function renderLive() {
  const live = $("live");
  live.className = "live" + (lost ? " lost" : board ? " on" : "");
  live.querySelector(".word").textContent = lost ? "connection lost" : board ? "live" : "reading crews";
}


// ---- the panel: a card opens to what was asked and what it needs of the owner, over a talk with its role. A line
// sent there goes as a reply to the task (the chat's ?about), so the role reads which task it is about.

let shownKey = ""; // the card the panel was drawn for

// explainInto fills a panel with the card said plainly: the server has a small model write it once for each state
// of the card. Its title replaces the card's.
async function explainInto(box, c, title) {
  try {
    const r = await fetch("api/board/explain?" + new URLSearchParams({ at: c.at, id: c.id || "", column: c.column }), { cache: "no-store" });
    if (!r.ok) throw new Error(await r.text());
    const x = await r.json();
    if (shownKey !== c.key) return;
    if (x.title) title.textContent = x.title;
    const row = (name, text, cls) => (text ? el("div", "d-row" + (cls ? " " + cls : ""), el("span", "d-k", name), el("p", "d-v", text)) : null);
    const nothing = /^ничего\.?$/i.test((x.you || "").trim());
    box.replaceChildren(...[row("What", x.gist), row("Now", x.now), row("From you", x.you, nothing ? "none" : "need"), row("Next", x.next)].filter(Boolean));
  } catch (e) {
    if (shownKey === c.key) box.replaceChildren(el("p", "d-wait", "Could not explain it: " + e.message.trim()));
  }
}

function section(name, text, cls) {
  if (!text) return null;
  return el("section", "d-sec" + (cls ? " " + cls : ""), el("h3", "", name), el("div", "d-text", text));
}

async function openCard(c) {
  openKey = c.key;
  remember();
  render();
  const d = $("drawer");
  d.hidden = false;
  document.body.classList.add("drawer-open");
  if (shownKey === c.key) return;
  shownKey = c.key;
  const head = el("header", "d-head",
    el("div", "d-id", c.kind === "task" ? c.id : c.kind === "talk" ? "talk" : c.decide ? "decide" : "look"),
    el("h2", "", subject(c.title)),
    el("div", "d-meta", c.role ? el("span", "m-role", c.role) : null, el("span", "", [c.org, c.crew !== c.org && c.crew !== "default" ? c.crew : ""].filter(Boolean).join(" · ")),
      c.node && place(c.node) !== place(board?.self || "") ? el("span", "", place(c.node)) : null),
    attrs(el("button", "d-close", "×"), { type: "button", "aria-label": "Close", title: "Close (Esc)" }));
  head.querySelector(".d-close").onclick = closeCard;
  const body = el("div", "d-body", el("p", "d-wait", "reading…"));
  d.replaceChildren(head, body);
  let info = null;
  try {
    const r = await fetch("api/board/card?" + new URLSearchParams({ at: c.at, id: c.id || "" }), { cache: "no-store" });
    if (!r.ok) throw new Error(await r.text());
    info = await r.json();
  } catch (e) {
    if (shownKey === c.key) body.replaceChildren(el("p", "d-wait", "Could not read it: " + e.message));
    return;
  }
  if (shownKey !== c.key) return;
  const n = info.needs;
  const need = n ? [n.note || n.text, n.rec ? "Recommended: " + n.rec + (n.reason ? " — " + n.reason : "") : "",
    n.options?.length ? "Options: " + n.options.join(" · ") : ""].filter(Boolean).join("\n\n") : "";
  const t = info.talk, about = info.kind !== "talk" && info.id;
  // First the card said plainly (the model's five lines), then what was written for the role, folded.
  const plain = el("div", "d-plain", el("p", "d-wait", "Explaining…"));
  const raw = [
    section("Asked of you", need),
    section(info.kind === "talk" ? "The line it is on" : "As written for the role", info.kind === "talk" ? info.title : info.asked),
    section("Latest note", info.note),
    info.url ? el("p", "d-link", attrs(el("a", "", info.url), { href: info.url, target: "_blank", rel: "noopener" })) : null,
  ].filter(Boolean);
  body.replaceChildren(plain, raw.length ? el("details", "d-raw", el("summary", "", "Details"), raw) : null);
  explainInto(plain, c, head.querySelector("h2"));
  // The talk with the role is there when it is wanted, not before: a button opens it under the text.
  if (t?.role) {
    const q = { embed: "1", node: t.node || "", crew: t.crew, role: t.role };
    if (about) { q.about = info.id; q.about_title = info.title || ""; }
    let frame = null;
    const talk = () => {
      if (!frame) {
        frame = attrs(el("iframe", "d-talk"), { src: "chat.html?" + new URLSearchParams(q), title: "Talk with " + t.role });
        d.append(frame);
        d.classList.add("talking");
        open.remove();
      }
      return frame;
    };
    const open = attrs(el("button", "d-open", "Talk with " + t.role), { type: "button" });
    open.onclick = () => talk();
    body.append(el("div", "d-actions", open));
  }
}

function closeCard() {
  openKey = shownKey = "";
  remember();
  $("drawer").hidden = true;
  $("drawer").replaceChildren();
  document.body.classList.remove("drawer-open");
  render();
}

$("board").addEventListener("click", (e) => {
  const n = e.target.closest?.(".card, .line");
  if (!n) return;
  const c = (board?.cards || []).find((x) => x.key === n.dataset.k);
  if (c) (c.key === openKey ? closeCard : openCard)(c);
});
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && openKey) closeCard(); });
window.addEventListener("message", (e) => { if (e.origin === location.origin && e.data === "zmina:close") closeCard(); });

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
    if (openKey && !shownKey) { const c = board.cards.find((x) => x.key === openKey); if (c) openCard(c); }
  });
  es.onerror = () => { lost = true; renderLive(); };
}

window.addEventListener("hashchange", () => { only = hashed().get("org") || ""; render(); });
render();
connect();
