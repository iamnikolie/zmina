// zmina ui — the board. Every piece of work is a card in one of four columns: what waits on the owner, what a role is
// at now, what is handed and waits, what was done today. A card is a work (an outcome the owner receives, its steps and
// parts folded in it), a task of no work, a talk (a role at work on a line about no task) or an ask no task carries. The organizations filter it; the choice stays in the address (#org=name).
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
let view = hashed().get("view") === "today" ? "today" : "board"; // the four columns, or the day's map
const remember = () => {
  const h = new URLSearchParams();
  if (view === "today") h.set("view", view);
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
// DONE_SHOWN is how many of today's finished pieces show before the rest fold.
const DONE_SHOWN = 12;

// card is one piece of work, said as a tracker says it: a status mark and the title, then one quiet line of who holds
// it (and its organization while all are shown), whom it waits on, and its age only once an ask has waited too long.
// The id, crew and place are in the panel.
function card(c, now) {
  if (c.column === "done") {
    return attrs(el("div", "line" + (c.kind === "work" ? " w-line" : "") + (c.key === openKey ? " sel" : ""), el("span", "age", clock(c.since)), el("span", "lt", subject(c.title)), el("span", "m-role", c.kind === "work" ? (c.of ? (c.done || 0) + "/" + c.of : "work") : c.role)),
      { "data-k": c.key, title: (c.id ? c.id + " · " : "") + c.title });
  }
  if (c.kind === "work") return workCard(c, now);
  const n = attrs(el("article", "card in-" + c.column + " k-" + c.kind + (c.key === openKey ? " sel" : "")), { "data-k": c.key, title: c.title });
  n.append(el("div", "c-top", attrs(el("span", "st st-" + (c.kind === "talk" ? "talk" : c.column)), { "aria-hidden": "true" }),
    el("p", "title", subject(c.title))));
  const meta = [];
  if (c.role) meta.push(el("span", "m-role", c.role));
  if (c.kind === "talk") meta.push(el("span", "", "talk with " + who(c.from)));
  if (!only && c.org) meta.push(el("span", "m-org", c.org));
  if (c.on) meta.push(attrs(el("span", "m-on", "→ " + c.on), { title: "waits on " + c.on }));
  if (c.since && c.column === "you" && now - new Date(c.since).getTime() > STALE) meta.push(el("span", "age old", ago(c.since, now)));
  n.append(el("div", "meta", meta));
  return n;
}

// workCard is a work: what changes for the owner, how far it is (steps and parts done of all), what happens now, and in
// the owner's column what it asks of him.
function workCard(c, now) {
  const n = attrs(el("article", "card wcard in-" + c.column + " k-work" + (c.key === openKey ? " sel" : "")), { "data-k": c.key, title: c.title });
  n.append(el("div", "c-top", attrs(el("span", "st st-" + c.column), { "aria-hidden": "true" }), el("p", "title", c.title)));
  const line = c.column === "you" && c.asked ? c.asked : c.now;
  if (line) n.append(el("p", "w-now" + (c.column === "you" ? " ask" : ""), line));
  const meta = [];
  if (c.of) meta.push(attrs(el("span", "w-prog", el("i", "", attrs(el("b"), { style: "width:" + Math.round((100 * (c.done || 0)) / c.of) + "%" })), (c.done || 0) + "/" + c.of),
    { title: (c.done || 0) + " of " + c.of + " steps and parts done" }));
  if (!only && c.org) meta.push(el("span", "m-org", c.org));
  if (c.on) meta.push(attrs(el("span", "m-on", "→ " + c.on), { title: "waits on " + c.on }));
  if (c.since && c.column === "you" && now - new Date(c.since).getTime() > STALE) meta.push(el("span", "age old", ago(c.since, now)));
  n.append(el("div", "meta", meta));
  return n;
}

// GROUPS split the owner's column: what holds a role, the decisions asked, the looks.
const GROUPS = [
  { name: "Works", has: (c) => c.kind === "work" },
  { name: "Holds a role", has: (c) => c.kind === "task" },
  { name: "Decide", has: (c) => c.kind === "ask" && c.decide },
  { name: "Look", has: (c) => c.kind === "ask" && !c.decide, fold: true },
];

function column(col, cards, now) {
  const mine = cards.filter((c) => c.column === col.key);
  const sec = attrs(el("section", "col " + col.key), { "data-k": "col:" + col.key, "aria-label": col.name });
  sec.append(el("header", "col-h", el("h2", "", col.name), el("b", mine.length ? "" : "zero", String(mine.length))));
  let body = mine.map((c) => card(c, now));
  if (col.key === "done" && mine.length > DONE_SHOWN) {
    const open = opened.has("done");
    const b = attrs(el("button", "fold", el("span", "", open ? "Show fewer" : "Earlier today"), open ? null : el("b", "", String(mine.length - DONE_SHOWN)),
      el("span", "fold-w", open ? "hide" : "show")), { type: "button", "data-k": "g:done", "aria-expanded": String(open) });
    b.onclick = () => { open ? opened.delete("done") : opened.add("done"); render(); };
    body = [...(open ? body : body.slice(0, DONE_SHOWN)), b];
  }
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
async function explainInto(box, c, title, fresh) {
  box.replaceChildren(el("p", "d-wait", fresh ? "Explaining again…" : "Explaining…"));
  try {
    const q = { at: c.at, id: c.id || "", column: c.column };
    if (fresh) q.fresh = "1";
    const r = await fetch("api/board/explain?" + new URLSearchParams(q), { cache: "no-store" });
    if (!r.ok) throw new Error(await r.text());
    const x = await r.json();
    if (shownKey !== c.key) return;
    if (x.title) title.textContent = x.title;
    const row = (name, text, cls) => (text ? el("div", "d-row" + (cls ? " " + cls : ""), el("span", "d-k", name), el("p", "d-v", text)) : null);
    const again = attrs(el("button", "d-again", "Explain again"), { type: "button" });
    again.onclick = () => explainInto(box, c, title, true);
    const lang = el("a", "d-lang", "Language");
    lang.href = "settings.html";
    box.replaceChildren(...[row("What", x.gist), row("Now", x.now), row("From you", x.you, x.needs_you ? "need" : "none"), row("Next", x.next)].filter(Boolean),
      el("div", "d-plain-foot", again, lang));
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
  if (c.kind === "work") return openWork(c, []);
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
  body.replaceChildren(...[plain, raw.length ? el("details", "d-raw", el("summary", "", "Details"), raw) : null].filter(Boolean));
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

// ---- the work page: what changes and why, the done check, what happens now and what it asks of the owner (answered
// here), the works it is made of, every step in order (when, who, how long, what it cost, what it handed over), totals.

const money = (v) => "$" + (v >= 100 ? Math.round(v) : v.toFixed(2));
function took(sec) {
  if (sec < 60) return sec + "s";
  if (sec < 3600) return Math.round(sec / 60) + "m";
  if (sec < 86400) return (sec / 3600).toFixed(sec < 36000 ? 1 : 0).replace(/\.0$/, "") + "h";
  return (sec / 86400).toFixed(1).replace(/\.0$/, "") + "d";
}
// when is a time as the owner reads it: today's as 14:02, another day's as 3 Dec 14:02.
function when(t) {
  const d = new Date(t);
  if (d.toDateString() === new Date().toDateString()) return clock(t);
  return d.toLocaleDateString([], { day: "numeric", month: "short" }) + " " + clock(t);
}
const STATE_WORDS = { going: "going", waiting: "waiting", done: "done", dropped: "dropped" };
const HANDOFF_WORDS = { summary: "Summary", done: "Done", remaining: "Left", open_questions: "Open questions", artifacts: "Result is in", next_step: "Next" };

async function post(path, body) {
  const r = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" }, body: JSON.stringify(body) });
  if (!r.ok) throw new Error(await r.text());
  return r.json();
}

// needBox is one thing the work asks of the owner, with the answers it can take: the recommended one, the offered ones,
// or his own words.
function needBox(n, crew, reload) {
  const box = el("div", "w-need");
  box.append(el("p", "w-need-t", n.title || n.text));
  if (n.title && n.text && n.text !== n.title) box.append(el("p", "w-need-x", n.note || n.text));
  if (n.rec) box.append(el("p", "w-need-r", "Recommended: " + n.rec + (n.reason ? " — " + n.reason : "")));
  const bar = el("div", "w-need-a");
  const status = el("span", "w-need-s");
  const send = async (action, text) => {
    for (const b of bar.querySelectorAll("button, input")) b.disabled = true;
    status.textContent = "sending…";
    try {
      await post("api/todo", { crew, id: n.id, action, text: text || "" });
      status.textContent = "sent";
      setTimeout(reload, 400);
    } catch (e) {
      status.textContent = "not sent: " + e.message.trim();
      for (const b of bar.querySelectorAll("button, input")) b.disabled = false;
    }
  };
  if (n.rec) { const b = attrs(el("button", "w-yes", "Yes"), { type: "button", title: "Take the recommendation" }); b.onclick = () => send("yes"); bar.append(b); }
  for (const o of n.options || []) { const b = attrs(el("button", "w-opt", o), { type: "button" }); b.onclick = () => send("answer", o); bar.append(b); }
  const input = attrs(el("input", "w-ans"), { type: "text", placeholder: "Your answer", "aria-label": "Your answer" });
  const go = attrs(el("button", "w-go", "Answer"), { type: "button" });
  go.onclick = () => { if (input.value.trim()) send("answer", input.value.trim()); };
  input.onkeydown = (e) => { if (e.key === "Enter") go.onclick(); };
  bar.append(input, go, status);
  box.append(bar);
  return box;
}

function partRow(p, open) {
  const r = attrs(el(p.here || p.crew ? "button" : "div", "w-part"), { type: "button" });
  r.append(attrs(el("span", "st st-" + (p.status.state === "done" ? "done" : p.status.state === "waiting" ? (p.status.waits_on === "owner" ? "you" : "queue") : "work")), { "aria-hidden": "true" }),
    el("span", "w-part-t", p.title),
    el("span", "w-part-n", p.status.now || ""),
    el("span", "w-part-m", (p.status.steps + p.status.parts ? (p.status.steps_done + p.status.parts_done) + "/" + (p.status.steps + p.status.parts) : "") +
      (p.totals?.cost ? " · " + money(p.totals.cost) : "")));
  r.onclick = () => open(p);
  const kids = (p.parts || []).map((k) => partRow(k, open));
  return kids.length ? el("div", "w-branch", r, el("div", "w-kids", kids)) : r;
}

function stepRow(st, now) {
  const row = el("li", "w-step k-" + st.kind + " s-" + st.state);
  const kind = st.kind === "review" ? "review" + (st.verdict ? ": " + (st.verdict === "accept" ? "ok" : "back") : "") : st.kind === "verify" ? "check of a review" : "";
  row.append(el("div", "w-step-h",
    el("span", "w-when", when(st.start) + (st.end ? " – " + (new Date(st.end).toDateString() === new Date(st.start).toDateString() ? clock(st.end) : when(st.end)) : " – now")),
    el("span", "m-role", st.role),
    el("span", "w-took", took(st.took)),
    el("span", "w-cost", st.cost ? money(st.cost) : "")));
  row.append(el("p", "w-step-t", (kind ? kind + " · " : "") + st.title));
  const h = st.handoff;
  if (h && Object.keys(h).length) {
    const keys = (st.keys && st.keys.length ? st.keys : Object.keys(h)).filter((k) => (h[k] || "").trim());
    row.append(el("dl", "w-hand", keys.flatMap((k) => [el("dt", "", HANDOFF_WORDS[k] || k.replace(/_/g, " ")), el("dd", "", h[k])])));
  } else if (st.state === "open" || st.state === "waiting") {
    if (st.note) row.append(el("p", "w-step-n", st.note));
  }
  return row;
}

// openWork draws work c's page in the panel; trail are the works opened before it here, for the way back.
async function openWork(c, trail) {
  talkAbout = { crew: c.at, id: c.id, title: c.title };
  renderAbout();
  const d = $("drawer");
  const back = trail.length ? attrs(el("button", "w-back", "← " + trail[trail.length - 1].title), { type: "button" }) : null;
  if (back) back.onclick = () => { shownKey = trail[trail.length - 2]?.key || trail[0].key; openWork(trail[trail.length - 1], trail.slice(0, -1)); };
  const head = el("header", "d-head",
    el("div", "d-id", back || "work"),
    el("h2", "", c.title),
    el("div", "d-meta", el("span", "", [c.org, c.crew !== c.org && c.crew !== "default" ? c.crew : ""].filter(Boolean).join(" · ")),
      c.node && place(c.node) !== place(board?.self || "") ? el("span", "", place(c.node)) : null),
    attrs(el("button", "d-close", "×"), { type: "button", "aria-label": "Close", title: "Close (Esc)" }));
  head.querySelector(".d-close").onclick = closeCard;
  const body = el("div", "d-body", el("p", "d-wait", "reading…"));
  d.classList.remove("talking");
  d.replaceChildren(head, body);
  const mine = c.key;
  let p;
  try {
    const r = await fetch("api/work?" + new URLSearchParams({ crew: c.at, id: c.id }), { cache: "no-store" });
    if (!r.ok) throw new Error(await r.text());
    p = await r.json();
  } catch (e) {
    if (shownKey === mine) body.replaceChildren(el("p", "d-wait", "Could not read it: " + e.message));
    return;
  }
  if (shownKey !== mine) return;
  const w = p.work, st = p.status, now = Date.now();
  head.querySelector("h2").textContent = w.title;
  head.querySelector(".d-meta").prepend(el("span", "w-state s-" + st.state, STATE_WORDS[st.state] || st.state));
  const reload = () => { if (shownKey === mine) { shownKey = ""; shownKey = mine; openWork(c, trail); } };
  const row = (k, v, cls) => (v ? el("div", "d-row" + (cls ? " " + cls : ""), el("span", "d-k", k), el("p", "d-v", v)) : null);
  const top = el("div", "d-plain",
    row("Why", w.why), row("Done when", w.done_when),
    row("Now", st.now + (st.state === "waiting" && st.waits_on && st.waits_on !== "owner" ? " (waits on " + (st.waits_what || st.waits_on) + ")" : "")),
    w.closed ? row("Closed", (w.closed.state === "done" ? "done" : "dropped") + " " + when(w.closed.at) + (w.closed.note ? " — " + w.closed.note : "")) : null);
  const parts = [top];
  if (p.needs.length) parts.push(el("section", "d-sec need", el("h3", "", "From you"), p.needs.map((n) => needBox(n, p.crew, reload))));
  const plain = el("div", "w-plain");
  const ex = attrs(el("button", "d-again", "Explain plainly"), { type: "button" });
  ex.onclick = () => { ex.remove(); explainInto(plain, { ...c, column: c.column || "" }, el("span")); };
  parts.push(el("div", "d-plain-foot", ex), plain);
  if (w.out?.length) {
    parts.push(el("section", "d-sec", el("h3", "", "Went out"), el("ul", "w-out", w.out.map((o) =>
      el("li", "", el("span", "w-when", when(o.at)), el("span", "", o.what + " → " + o.to), el("span", "w-yes-by", "your yes" + (o.answer ? ": " + o.answer : "")))))));
  }
  if (p.parts.length) {
    const open = (q) => {
      const next = { key: (q.crew || p.crew) + "/" + q.id, at: q.crew || p.crew, id: q.id, kind: "work", title: q.title, org: c.org, crew: c.crew, node: c.node };
      shownKey = next.key;
      openWork(next, [...trail, c]);
    };
    parts.push(el("section", "d-sec", el("h3", "", "Made of (" + st.parts_done + "/" + st.parts + " done)"), el("div", "w-parts", p.parts.map((q) => partRow(q, open)))));
  }
  parts.push(el("section", "d-sec", el("h3", "", "Steps (" + st.steps_done + "/" + st.steps + " done)"),
    p.steps.length ? el("ol", "w-steps", p.steps.map((x) => stepRow(x, now))) : el("p", "d-wait", "No step yet.")));
  const t = p.totals, o = p.own;
  const tot = [t.steps + " steps", took(t.took), t.cost ? money(t.cost) : "cost not known"].join(" · ");
  parts.push(el("section", "d-sec w-tot", el("h3", "", "Total" + (p.parts.length ? " with its parts" : "")), el("p", "", tot),
    p.parts.length && o.steps ? el("p", "w-own", "its own steps: " + [o.steps, took(o.took), o.cost ? money(o.cost) : ""].filter(Boolean).join(" · ")) : null));
  body.replaceChildren(...parts);
}

function closeCard() {
  talkAbout = null;
  renderAbout();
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
  $("board").hidden = view !== "board";
  $("today").hidden = view !== "today";
  for (const b of $("views").children) b.setAttribute("aria-selected", String(b.dataset.view === view));
  if (view === "board") patch($("board"), COLUMNS.map((col) => column(col, shown(), now)));
  else loadToday();
  renderFilter();
  renderLive();
}

$("views").addEventListener("click", (e) => {
  const v = e.target.closest?.("[data-view]")?.dataset.view;
  if (!v || v === view) return;
  view = v;
  if (view === "today") closeCard();
  remember();
  render();
});

// ---- the day's map: the roles that worked today, the projects they worked in, what came out of each; lines join them.

let today = null;
let todayAt = 0;
let todayFor = null; // the filter the map was read for
let todayOpen = ""; // the project whose card shows its tasks
const TODAY_EVERY = 15000;

async function loadToday() {
  if (today && todayFor === only && Date.now() - todayAt < TODAY_EVERY) return;
  todayAt = Date.now();
  try {
    const r = await fetch("api/board/today?" + new URLSearchParams(only ? { org: only } : {}), { cache: "no-store" });
    if (!r.ok) throw new Error(await r.text());
    today = await r.json();
    todayFor = only;
    drawToday();
  } catch (err) {
    patch($("today"), [el("p", "empty", "The day's map did not load: " + err.message)]);
  }
}

// hue is a role's colour, the same for the same role everywhere on the map: the roles of the top row take the eight in
// their order, so no two of the first eight share one; a role past them, or off the row, takes one by its name.
let hues = new Map();
function hue(role) {
  if (hues.has(role)) return hues.get(role);
  let h = 0;
  for (const ch of role || "") h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return "r" + (h % 8);
}
const roleOf = (key) => key.slice(key.lastIndexOf("/") + 1);

function drawToday() {
  const d = today;
  const now = new Date(d.now).getTime();
  if (!d.projects.length) {
    patch($("today"), [el("p", "empty today-empty", "Nothing done yet today.")]);
    return;
  }
  hues = new Map();
  for (const r of d.roles) if (!hues.has(r.role)) hues.set(r.role, "r" + (hues.size % 8));
  const roles = el("div", "t-row t-roles", d.roles.map((r) => attrs(el("div", "t-role " + hue(r.role) + (r.busy ? " busy" : ""),
    el("span", "t-dot", ""), el("span", "t-name", r.role), el("span", "t-sub", (r.done ? r.done + " done" : "at work") + (only ? "" : " · " + r.crew))),
  { "data-k": r.key, title: r.crew + " / " + r.role + (r.busy ? " · at work now" : "") })));
  const cols = { style: "--n:" + d.projects.length };
  const projects = attrs(el("div", "t-row t-grid"), cols);
  const outs = attrs(el("div", "t-row t-grid"), cols);
  for (const p of d.projects) {
    const marks = el("div", "t-marks", Array.from({ length: 16 }, (_, i) => {
      const k = p.marks[p.marks.length - 16 + i];
      return el("i", k ? hue(roleOf(k)) : "");
    }));
    const open = todayOpen === p.key;
    const card = attrs(el("article", "t-proj" + (open ? " open" : ""),
      el("header", "t-ph", el("b", "", p.name), el("span", "t-sub", only ? "" : p.crew)),
      el("div", "t-last", el("span", "t-who " + hue(p.last.role), p.last.role), el("span", "", p.last.text)),
      marks,
      el("footer", "t-pf", el("span", "t-dots", p.roles.map((k) => attrs(el("i", hue(roleOf(k))), { title: roleOf(k) }))),
        el("span", "", p.done + (p.done === 1 ? " task" : " tasks") + " · " + ago(p.at, now) + " ago")),
      open ? el("ol", "t-items", p.items.map((it) => el("li", "", el("span", "age", clock(it.at)), el("span", "lt", subject(it.text)), el("span", "m-role", it.role)))) : null),
    { "data-k": p.key, "data-roles": p.roles.join(" "), "data-last": p.last.role, tabindex: "0", role: "button", "aria-expanded": String(open) });
    projects.append(card);
    const kinds = { mr: "merge requests", commit: "commits", branch: "branches", link: "links", file: "files" };
    const first = p.out[0];
    outs.append(attrs(el("div", "t-out" + (p.outs ? "" : " none"),
      el("span", "t-folder", ""),
      el("div", "", el("b", "", p.outs ? (first ? kinds[first.kind] || "outputs" : "outputs") : "no output named"),
        el("span", "t-sub", p.outs ? p.out.map((o) => o.text).join(" · ") + (p.outs > p.out.length ? " · +" + (p.outs - p.out.length) : "") : "the handoffs name none"))),
    { "data-k": p.key }));
  }
  const more = d.more ? el("p", "t-more", "+" + d.more + " more projects worked in today") : null;
  const wires = attrs(document.createElementNS("http://www.w3.org/2000/svg", "svg"), { class: "t-wires", "aria-hidden": "true" });
  patch($("today"), [el("div", "t-map", wires, roles, projects, outs, more)]);
  requestAnimationFrame(wire);
}

// wire draws the lines. At rest each project hangs from the role that did its last step, and down to what came of it; a
// role or a project under the pointer shows every line it has, and the rest of the map steps back.
let focusKey = "";
function wire() {
  const map = $("today").querySelector(".t-map");
  const svg = map?.querySelector(".t-wires");
  if (!svg) return;
  const box = map.getBoundingClientRect();
  svg.setAttribute("width", box.width);
  svg.setAttribute("height", map.scrollHeight);
  const at = (n, edge) => { const r = n.getBoundingClientRect(); return [r.left + r.width / 2 - box.left, (edge === "top" ? r.top : r.bottom) - box.top]; };
  const roleList = [...map.querySelectorAll(".t-role")];
  const roleNodes = new Map(roleList.map((n) => [n.dataset.k, n]));
  const lane = new Map(roleList.map((n, i) => [n.dataset.k, roleList.length > 1 ? i / (roleList.length - 1) : .5]));
  const paths = [];
  const lit = new Set(); // the roles and projects the focus touches
  for (const p of map.querySelectorAll(".t-proj")) {
    const [px, py] = at(p, "top");
    const keys = p.dataset.roles.split(" ");
    const mine = focusKey === p.dataset.k;
    const drawn = focusKey ? keys.filter((k) => mine || k === focusKey) : keys.filter((k) => roleOf(k) === p.dataset.last).slice(0, 1);
    for (const k of drawn) {
      const r = roleNodes.get(k);
      if (!r) continue;
      lit.add(k); lit.add(p.dataset.k);
      const [rx, ry] = at(r, "bottom");
      const mid = ry + (py - ry) * (focusKey ? .5 : .2 + .6 * lane.get(k));
      paths.push(["M" + rx + " " + ry + " V" + mid + " H" + px + " V" + py, hue(roleOf(k)) + (focusKey ? " on" : "")]);
    }
    const o = map.querySelector('.t-out[data-k="' + CSS.escape(p.dataset.k) + '"]');
    if (o) { const [ax, ay] = at(p, "bottom"); const [, by] = at(o, "top"); paths.push(["M" + ax + " " + ay + " V" + by, "plain"]); }
  }
  map.classList.toggle("focus", !!focusKey);
  for (const n of map.querySelectorAll(".t-role, .t-proj, .t-out")) n.classList.toggle("lit", !focusKey || lit.has(n.dataset.k) || n.dataset.k === focusKey);
  svg.replaceChildren(...paths.map(([d, c]) => attrs(document.createElementNS("http://www.w3.org/2000/svg", "path"), { d, class: c })));
}
$("today").addEventListener("pointerover", (e) => {
  const k = e.target.closest?.(".t-role, .t-proj")?.dataset.k || "";
  if (k !== focusKey) { focusKey = k; wire(); }
});
$("today").addEventListener("pointerleave", () => { if (focusKey) { focusKey = ""; wire(); } });
window.addEventListener("resize", () => { if (view === "today") wire(); });

$("today").addEventListener("click", (e) => {
  const n = e.target.closest?.(".t-proj");
  if (!n) return;
  todayOpen = todayOpen === n.dataset.k ? "" : n.dataset.k;
  drawToday();
});
$("today").addEventListener("keydown", (e) => {
  if ((e.key === "Enter" || e.key === " ") && e.target.classList?.contains("t-proj")) { e.preventDefault(); e.target.click(); }
});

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

// ---- the talker, docked on the board: the owner asks about the works, or has one filed or changed. The page keeps the
// last lines of the talk and sends them with each message; the talker keeps nothing.

let talkAbout = null; // the work open in the panel, which a message is about
const TALK_KEEP = 8;
let talkLog = [];
try { talkLog = JSON.parse(sessionStorage.getItem("zmina-talk") || "[]"); } catch { talkLog = []; }

function renderAbout() {
  const a = $("dock-about");
  if (a) a.textContent = talkAbout ? "about: " + talkAbout.title : "";
}

function renderTalk() {
  const log = $("dock-log");
  if (!log) return;
  log.replaceChildren(...(talkLog.length ? talkLog.map((l) => {
    const n = el("div", "t-line t-" + l.who, el("p", "", l.text));
    if (l.done?.length) n.append(el("ul", "t-done", l.done.map((x) => el("li", "", x))));
    if (l.failed?.length) n.append(el("ul", "t-failed", l.failed.map((x) => el("li", "", x))));
    return n;
  }) : [el("p", "d-wait", "Ask what a work is at, why it waits, what it cost; or say what to file, trim or drop.")]));
  log.scrollTop = log.scrollHeight;
}

function openDock(open) {
  $("dock").hidden = !open;
  $("ask-open").setAttribute("aria-expanded", String(open));
  document.body.classList.toggle("dock-open", open);
  if (open) { renderAbout(); renderTalk(); $("dock-in").focus(); }
}

$("ask-open").onclick = () => openDock($("dock").hidden);
$("dock-x").onclick = () => openDock(false);
$("dock-in").addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); $("dock-f").requestSubmit(); } });
$("dock-f").onsubmit = async (e) => {
  e.preventDefault();
  const text = $("dock-in").value.trim();
  if (!text || $("dock-go").disabled) return;
  const history = talkLog.slice(-TALK_KEEP).map((l) => ({ who: l.who, text: l.text }));
  talkLog.push({ who: "owner", text });
  $("dock-in").value = "";
  $("dock-go").disabled = true;
  const wait = el("p", "d-wait t-wait", "thinking…");
  renderTalk();
  $("dock-log").append(wait);
  try {
    const r = await fetch("api/talk", { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" },
      body: JSON.stringify({ text, history, crew: talkAbout?.crew || "", id: talkAbout?.id || "" }) });
    if (!r.ok) throw new Error(await r.text());
    const x = await r.json();
    talkLog.push({ who: "talker", text: x.reply, done: x.done, failed: x.failed });
    // What the talker changed shows on the open work's page at once.
    if (x.done?.length && talkAbout) { const c = board?.cards.find((y) => y.key === openKey); if (c) { shownKey = ""; openCard(c); } }
  } catch (err) {
    talkLog.push({ who: "talker", text: "Could not answer: " + err.message.trim() });
  } finally {
    talkLog = talkLog.slice(-2 * TALK_KEEP);
    try { sessionStorage.setItem("zmina-talk", JSON.stringify(talkLog)); } catch { /* full or off: the talk lives in the page */ }
    $("dock-go").disabled = false;
    renderTalk();
  }
};

window.addEventListener("hashchange", () => { only = hashed().get("org") || ""; view = hashed().get("view") === "today" ? "today" : "board"; render(); });
render();
connect();
