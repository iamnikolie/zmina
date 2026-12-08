// zmina ui — the map. Every organization is a column; in it its crews, and in each crew every role that is up, with
// what it is doing and where it runs, then the roles that are off in one line. The organizations come at once from
// /api/orgs, so the frame stands before the first snapshot; the roles come from /api/map/stream every tick.
"use strict";

const $ = (id) => document.getElementById(id);

// el makes an element: class names, then children (strings are text). Attributes through attrs.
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

// A role's state, as a word and a class. The classes are a closed set, each one a colour: you (waits on the owner),
// warn (stuck, held by a limit), work (busy), duty (up and free), off (down).
function stateOf(r) {
  if (r.state !== "up") return { cls: "off", word: "off", rank: 5 };
  if (r.limit === "limit") return { cls: "warn", word: "at limit", rank: 1 };
  if (r.limit) return { cls: "warn", word: "account error", rank: 1 };
  if (r.status === "waiting") return { cls: "you", word: r.waiting_for === "permission" ? "asks permission" : "asks you", rank: 0 };
  if (r.stuck) return { cls: "warn", word: "stuck", rank: 1 };
  // shell: its turn runs a command; working: the screen says so. Both are at work.
  if (r.status === "busy" || r.status === "shell" || r.status === "working") return { cls: "work", word: "working", rank: 2 };
  return { cls: "duty", word: "idle", rank: 3 };
}

// place is where a node is, as the map names it: the machine, not the user on it. Nodes of one machine are named
// <machine>-<user> (box-ops, box-dev), so the machine is the name up to its first dash.
const place = (node) => (node || "").split("-")[0];
// side is the chip's class: here (this machine) or away.
const side = (node) => (place(node) === place(snap?.self || "") ? "here" : "away");

// ago is a short age: 40s, 5m, 3h, 2d.
function ago(t, now) {
  const s = Math.max(0, Math.round((now - new Date(t).getTime()) / 1000));
  if (s < 60) return s + "s";
  if (s < 3600) return Math.round(s / 60) + "m";
  if (s < 86400) return Math.round(s / 3600) + "h";
  return Math.round(s / 86400) + "d";
}

let orgs = [];       // from /api/orgs, then from each snapshot
let snap = null;     // the last map snapshot
let built = "";      // the version the page was loaded with
let lost = false;

// groups is the map's model: one entry per organization in order, each with its crews by name, each crew with its
// instances (one per node it was read on). Crews no organization names go last, under "No organization".
function groups() {
  const out = orgs.map((o) => ({ name: o.name, crews: o.crews.map((c) => ({ name: c, at: [], nodes: o.nodes?.[c] || [] })) }));
  const byOrg = new Map(out.map((g) => [g.name, g]));
  const loose = { name: "", crews: [] };
  for (const c of snap?.crews || []) {
    const g = byOrg.get(c.org) || loose;
    let crew = g.crews.find((x) => x.name === c.name);
    if (!crew) { crew = { name: c.name, at: [], nodes: [] }; g.crews.push(crew); }
    crew.at.push(c);
  }
  if (loose.crews.length) out.push(loose);
  return out;
}

// count sums the roles of a set of crews by state class, and the asks waiting on the owner.
function count(crews) {
  const n = { work: 0, you: 0, warn: 0, duty: 0, off: 0, asks: 0 };
  for (const crew of crews) {
    for (const c of crew.at) {
      n.asks += c.waiting || 0;
      for (const r of c.roles) if (r.state === "up") n[stateOf(r).cls]++;
    }
    n.off += offRoles(crew).length;
  }
  return n;
}

// offRoles are the roles of a crew that are up on none of its nodes.
function offRoles(crew) {
  const up = new Set(), all = [];
  for (const c of crew.at) for (const r of c.roles) {
    if (r.state === "up") up.add(r.role);
    if (!all.includes(r.role)) all.push(r.role);
  }
  return all.filter((r) => !up.has(r)).sort();
}

function readout(n, label, cls) {
  return el("div", "ro " + cls + (n ? "" : " zero"), el("b", "", String(n)), el("span", "", label));
}

function renderTop() {
  const all = groups().flatMap((g) => g.crews);
  const n = count(all);
  patch($("readouts"), snap ? [
    readout(n.you, n.you === 1 ? "asks you now" : "ask you now", "you"),
    readout(n.work, "working", "work"),
    readout(n.duty, "idle", "duty"),
    n.warn ? readout(n.warn, "need a look", "warn") : null,
    readout(n.asks, "open asks", "asks"),
    readout(n.off, "off", "off"),
  ] : []);
}

function renderLive() {
  const live = $("live");
  live.className = "live" + (lost ? " lost" : snap ? " on" : "");
  live.querySelector(".word").textContent = lost ? "connection lost" : snap ? "live" : "reading crews";
}

// roleRow is one role, up on the nodes given, in one state: lamp, name, state word, what it does, where it runs.
// A review task's title opens with what it reviews ("Review of T-12: …"): the map shows the subject.
const subject = (t) => t.replace(/^Review of T-\d+:\s*/, "review: ");
// who is where a talk's line came from: the owner reads it as "you".
const who = (from) => (from === "owner" ? "you" : from) + ":";

function roleRow(crew, x, now, showPlace) {
  const { r, s, nodes } = x;
  const row = attrs(el("li", "r " + s.cls), { "data-k": crew.name + "/" + r.role + "@" + nodes.join("+"), title: r.about || "" });
  let what = null;
  if (r.task) what = attrs(el("span", "task", el("span", "tid", r.task.id), " ", subject(r.task.title)), { title: r.task.title });
  else if (s.cls === "work" && r.on) what = attrs(el("span", "task", el("span", "who", who(r.on.from)), " ", r.on.head), { title: r.on.head });
  else if (s.cls === "work" && r.since) what = el("span", "task quiet", "for " + ago(r.since, now));
  row.append(el("span", "lamp"), el("span", "rn", r.role), el("span", "sw", s.word), what || el("span", "task"),
    !showPlace ? el("span", "places") : el("span", "places", nodes.map((n) => attrs(el("span", "where " + side(n), place(n)), { title: n }))));
  return row;
}

// ups are a crew's roles that are up, one entry per role and state: a role up on two nodes alike is one entry with
// both places; one that does different things on each is two.
function ups(crew) {
  const out = [];
  for (const c of crew.at) for (const r of c.roles) {
    if (r.state !== "up") continue;
    const s = stateOf(r);
    const same = !r.task && !r.on && out.find((x) => x.r.role === r.role && x.s.cls === s.cls && !x.r.task && !x.r.on);
    if (same) same.nodes.push(c.node || "");
    else out.push({ r, s, nodes: [c.node || ""] });
  }
  return out.sort((a, b) => a.s.rank - b.s.rank || a.r.role.localeCompare(b.r.role) || a.nodes.join().localeCompare(b.nodes.join()));
}

// missing are the nodes the declaration puts a crew on that no read has brought yet, each with why: a node never
// reached yet is being read, one with an error is not reached.
function missing(crew) {
  const read = new Set(crew.at.map((c) => c.node || snap?.self || ""));
  return crew.nodes.filter((n) => !read.has(n)).map((n) => {
    const node = (snap?.nodes || []).find((x) => x.name === n);
    return { node: n, why: node?.error ? "not reached" : "reading" };
  });
}

// crewBlock is one crew: its notes (stopped, asleep, not read, seen long ago), its roles up, its roles off.
function crewBlock(crew, now) {
  // A crew stopped on one node and running on another (a spare copy) is running: stopped or asleep is said only
  // when it is so on every node it was read on.
  const notes = [];
  const resting = (c) => c.stopped || c.dormant;
  const away = snap ? missing(crew) : [];
  for (const m of away) notes.push(attrs(el("span", "note" + (m.why === "reading" ? "" : " bad"), m.why + " " + place(m.node)), { title: m.node }));
  const allRest = !away.length && crew.at.length > 0 && crew.at.every(resting);
  if (allRest) notes.push(el("span", "note", crew.at.some((c) => c.dormant) ? "asleep" : "stopped"));
  for (const c of crew.at) {
    const where = c.node ? " on " + place(c.node) : "";
    if (c.error) notes.push(el("span", "note bad", "not read" + where));
    else if (resting(c)) continue;
    else if (c.silent) notes.push(el("span", "note bad", "ticker silent" + where));
    if (c.stale) notes.push(el("span", "note", place(c.node) + " not current"));
  }
  const asks = crew.at.reduce((s, c) => s + (c.waiting || 0), 0);
  const up = ups(crew);
  const off = offRoles(crew);
  // A crew up on one machine names it once, by its name; one up on two names it on every row.
  const machines = [...new Set(up.flatMap((x) => x.nodes.map(place)))];
  const one = machines.length === 1 ? up[0].nodes[0] : "";
  const block = attrs(el("div", "crew" + (up.length ? "" : " idle")), { "data-k": "crew:" + crew.name });
  block.append(el("div", "crew-h",
    el("span", "crew-name", crew.name),
    one ? attrs(el("span", "where " + side(one), "on " + machines[0]), { title: one }) : null,
    asks ? el("span", "asks", asks + (asks === 1 ? " open ask" : " open asks")) : null,
    ...notes));
  if (!crew.at.length && !away.length) block.append(el("div", "wait", snap ? "not on any node read" : "reading"));
  if (up.length) block.append(el("ul", "roles", up.map((x) => roleRow(crew, x, now, machines.length > 1))));
  if (off.length) block.append(el("div", "off", el("span", "lbl", "Off:"), " ", off.join(", ")));
  return block;
}

// placesOf counts the roles up of an organization by the machine they run on: box 3 · lab 12.
function placesOf(crews) {
  const n = new Map();
  for (const crew of crews) for (const c of crew.at) for (const r of c.roles) {
    if (r.state === "up") n.set(place(c.node), (n.get(place(c.node)) || 0) + 1);
  }
  return [...n.entries()].sort((a, b) => b[1] - a[1]);
}

function orgColumn(g, now) {
  const n = count(g.crews);
  const parts = [];
  if (n.work) parts.push(el("span", "c work", n.work + " working"));
  if (n.duty) parts.push(el("span", "c duty", n.duty + " idle"));
  if (n.you) parts.push(el("span", "c you", n.you + (n.you === 1 ? " asks you now" : " ask you now")));
  if (n.warn) parts.push(el("span", "c warn", n.warn + " need a look"));
  if (!parts.length && snap) parts.push(el("span", "c", g.crews.some((c) => missing(c).length) ? "reading" : "nobody up"));
  const where = placesOf(g.crews);
  const col = attrs(el("section", "org" + (n.work + n.you + n.warn + n.duty ? "" : " still")), { "data-k": "org:" + g.name });
  col.append(el("header", "org-h",
    el("h2", "", g.name || "No organization"),
    n.asks ? el("span", "org-asks", el("b", "", String(n.asks)), n.asks === 1 ? " open ask" : " open asks") : null,
    el("div", "org-n", parts),
    where.length ? el("div", "org-w", where.map(([p, k]) => el("span", "w", el("b", "", String(k)), " on " + p))) : null));
  col.append(el("div", "crews", g.crews.map((c) => crewBlock(c, now))));
  return col;
}

// weight is how wide an organization's column is: by its roles up, so the busy one gets the room.
const weight = (g) => {
  const up = g.crews.reduce((s, crew) => s + ups(crew).length, 0);
  return Math.min(3, Math.max(1, up / 8));
};

function render() {
  const now = snap ? new Date(snap.now).getTime() : Date.now();
  const gs = groups();
  document.body.classList.toggle("loading", !snap && !orgs.length);
  $("map").style.gridTemplateColumns = gs.map((g) => "minmax(0, " + weight(g).toFixed(2) + "fr)").join(" ") || "1fr";
  patch($("map"), gs.map((g) => orgColumn(g, now)));
  renderTop();
  renderLive();
}

function newVersion() {
  if ($("reload")) return;
  const b = attrs(el("button", "reload", "New version: reload"), { id: "reload", type: "button" });
  b.onclick = () => location.reload();
  document.querySelector(".top").append(b);
}

function connect() {
  const es = new EventSource("api/map/stream");
  es.addEventListener("state", (e) => {
    snap = JSON.parse(e.data);
    lost = false;
    if (snap.orgs) orgs = snap.orgs;
    if (!built) built = snap.version || "";
    else if (snap.version && snap.version !== built) { if (document.hidden) location.reload(); else newVersion(); }
    render();
  });
  es.onerror = () => { lost = true; renderLive(); };
}

fetch("api/orgs").then((r) => (r.ok ? r.json() : [])).then((o) => { if (!snap) { orgs = o || []; render(); } }).catch(() => {});
render();
connect();
