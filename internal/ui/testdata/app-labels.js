// Renders rows of the real static/app.js against a minimal fake DOM, under Node (no browser, no network):
//   node internal/ui/testdata/app-labels.js internal/ui/static/app.js [phone]
// Prints one JSON object: each case's rows as their visible text (with «phone»: the phone tabs' cases).
// app_labels_test.go reads it.
"use strict";

const fs = require("fs");
const vm = require("vm");

class FakeElement {
  constructor(tag) {
    this.tagName = tag;
    this.children = [];
    this.dataset = {};
    this.style = {};
    this.attrs = {};
    this.className = "";
    this.text = "";
    this.value = "";
    const self = this;
    this.classList = {
      add: (...c) => { self.className = [...new Set([...self.className.split(" ").filter(Boolean), ...c])].join(" "); },
      remove: (...c) => { self.className = self.className.split(" ").filter((x) => x && !c.includes(x)).join(" "); },
      toggle: (c, on) => { (on ?? !self.className.split(" ").includes(c)) ? self.classList.add(c) : self.classList.remove(c); },
      contains: (c) => self.className.split(" ").includes(c),
    };
  }
  set textContent(v) { this.text = String(v); this.children = []; }
  get textContent() { return this.text + this.children.map((c) => (typeof c === "string" ? c : c.textContent)).join(""); }
  set innerHTML(v) { this.text = ""; this.children = []; }
  get childNodes() { return this.children; }
  get lastElementChild() { return this.children[this.children.length - 1] || new FakeElement("span"); }
  append(...xs) { for (const x of xs) if (x !== null && x !== undefined) this.children.push(typeof x === "string" ? x : x); }
  prepend(...xs) { this.children.unshift(...xs.filter((x) => x !== null && x !== undefined)); }
  replaceChildren(...xs) { this.text = ""; this.children = []; this.append(...xs); }
  appendChild(x) { this.append(x); return x; }
  remove() {}
  before() {}
  insertBefore(x) { this.append(x); return x; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k] ?? null; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener() {}
  removeEventListener() {}
  querySelector() { return null; }
  querySelectorAll() { return []; }
  closest() { return null; }
  focus() {}
  getBoundingClientRect() { return { left: 0, top: 0, width: 0, height: 0 }; }
}

// cls is every descendant (and the node) that carries the class, depth first.
function cls(node, c, out = []) {
  if (typeof node === "string") return out;
  if (node.className.split(" ").includes(c)) out.push(node);
  for (const ch of node.children) cls(ch, c, out);
  return out;
}

const byId = {};
const document = {
  getElementById: (id) => (byId[id] = byId[id] || new FakeElement("div")),
  createElement: (tag) => new FakeElement(tag),
  createElementNS: (_, tag) => new FakeElement(tag),
  addEventListener() {},
  querySelector: () => null,
  querySelectorAll: () => [],
  documentElement: new FakeElement("html"),
  body: new FakeElement("body"),
  activeElement: null,
  hidden: false,
};
const store = {};
const phone = process.argv[3] === "phone";
const counts = process.argv[3] === "counts";
const listeners = {};
const media = { matches: phone, addEventListener() {} };
const ctx = vm.createContext({
  addEventListener: (name, fn) => { (listeners[name] = listeners[name] || []).push(fn); },
  document,
  window: {},
  localStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = String(v); }, removeItem: (k) => { delete store[k]; } },
  setInterval: () => 0,
  setTimeout: () => 0,
  clearTimeout: () => {},
  fetch: () => new Promise(() => {}),
  EventSource: class { addEventListener() {} },
  matchMedia: () => media,
  location: { hash: "", search: "", origin: "http://127.0.0.1" },
  history: { pushState() {}, replaceState() {} },
  requestAnimationFrame: () => 0,
  scrollTo() {},
  scrollY: 0,
  innerHeight: 844,
  console,
  Date,
  JSON,
  Math,
  Promise,
});

// patch.js stands in as plain replacement: these cases read what is drawn, not how it is patched.
if (phone || counts || process.argv[3] === "now") Object.assign(ctx, { patch: (el, kids) => el.replaceChildren(...kids), setText: (el, t) => { el.textContent = t; }, focusMark: () => null, refocus() {} });
vm.runInContext(fs.readFileSync(process.argv[2], "utf8"), ctx, { filename: "app.js" });

if (phone) {
  // D-09: whom Talk opens after the scope changes, Back to the entry the page opened on; D-12: the Agents and Later tabs.
  ctx.fire = (name, e) => (listeners[name] || []).forEach((fn) => fn(e || {}));
  ctx.media = media;
  ctx.byId = byId;
  const out = vm.runInContext(`
    const role = (r) => ({ role: r, state: "up", status: "idle" });
    snap = {
      self: "node-a", nodes: [{ name: "node-a", self: true }, { name: "node-b" }], tints: {}, alarms: [],
      crews: [{ key: "default", name: "default", node: "node-a", dispatcher: "dispatcher", roles: [role("dispatcher"), role("dev")] },
        { key: "node-b/ops", name: "ops", node: "node-b", remote: true, dispatcher: "dispatcher", roles: [role("dispatcher")] }],
    };
    const res = {};
    filter = "all";
    lastTalk = { kind: "talk", crew: "default", role: "dev", scope: "all" };
    res.sameScope = phoneTalk();
    filter = "node-b/ops";
    res.otherScope = phoneTalk();

    // D-12: the Agents tab, a row per role in three groups, every crew (the phone has no switch); Later's by-hand list
    // and an item's sheet.
    const now = Date.now(), at = (min) => new Date(now - min * 60000).toISOString();
    const r = (role, o) => Object.assign({ role, state: "up", status: "idle", since: at(5), icon: "generic" }, o);
    snap = {
      now: new Date(now).toISOString(), self: "node-a", nodes: [{ name: "node-a", self: true }, { name: "node-b" }], tints: {},
      crews: [{ key: "default", name: "default", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), done_today: 3, roles: [
          r("dispatcher", { icon: "dispatcher" }), r("dev", { status: "busy", since: at(11), tasks: ["T-7"] }),
          r("designer", { prompt: true, dialog: { question: "Which palette?\\nA or B", options: [] } }),
          r("devops", { state: "down", tasks: ["T-2"] }), r("seo", { state: "down" }), r("reviewer"), r("scribe", { since: at(40) }), r("tester", { status: "busy", since: at(3) })] },
        { key: "node-b/ops", name: "ops", node: "node-b", remote: true, dispatcher: "dispatcher", last_tick: at(30), roles: [r("dispatcher")] },
        { key: "node-b/spare", name: "spare", node: "node-b", remote: true, spare: true, last_tick: at(0), roles: [r("dev")] }],
      todo: [{ crew: "default", id: "A-1", kind: "decision", title: "Ship it?", text: "Ship it?", role: "dispatcher", created: at(60) },
        { crew: "default", id: "T-5", kind: "waiting", title: "Check the copy", text: "Check the copy", role: "reviewer", blocks: "reviewer", created: at(4 * 24 * 60) },
        { crew: "default", id: "A-3", kind: "decision", title: "Which font?", text: "Which font?", role: "reviewer", created: at(30) },
        { crew: "default", id: "A-2", kind: "check", title: "Sign in and publish", text: "Sign in and publish the test board", role: "dispatcher", created: at(8 * 24 * 60) }],
      later: [], alarms: [], log: [], tasks: [],
      work: [{ crew: "default", id: "T-7", role: "dev", state: "open", lane: "go", title: "Build the login page" }],
    };
    got = now;
    filter = "all"; // render() sets it so on the phone
    idleOpen.add("default"); idleOpen.add("ops");
    renderPhone();
    const text = (n) => (typeof n === "string" ? n : n.textContent);
    res.readout = byId.pagents.children[0].children.map((b) => b.children.map(text).join(" "));
    // Each numeral of the readout has its way, also when one crew has all three (D-12 a): the element that carries it.
    const anchors = {};
    const walk = (n) => { if (typeof n === "string") return; if (n.id) anchors[n.id] = (n.dataset?.k || "") + " " + n.className; (n.children || []).forEach(walk); };
    walk(byId.pagents);
    res.anchors = anchors;
    res.agents = byId.pagents.children.slice(1).map((sec) => ({ cls: sec.className, text: text(sec.children[0] || sec),
      rows: (sec.children[1]?.children || []).map((row) => ({ cls: row.className, text: text(row) })) }));
    // D-19 g1, g2: the same crew name on another machine is the same block; its rows name their machine.
    snap.crews.push({ key: "node-b/default", name: "default", node: "node-b", remote: true, dispatcher: "dispatcher", last_tick: at(0),
      roles: [r("builder", { status: "busy", since: at(2) }), r("dispatcher", { since: at(9) })] });
    renderPhone();
    const merged = byId.pagents.children.find((sec) => sec.dataset && sec.dataset.k === "crew:default");
    res.merged = { head: text(merged.children[0]), rows: merged.children[1].children.map(text) };
    snap.crews.pop();
    renderPhone();
    // A crew's dispatcher both down with a task and over a stopped ticker says both.
    Object.assign(snap.crews[1].roles[0], { state: "down", tasks: ["T-9"] });
    res.bothRed = agents(phoneLists()).waiting.find((x) => x.crew === "node-b/ops").line;
    Object.assign(snap.crews[1].roles[0], { state: "up", tasks: undefined });
    tab = "later";
    laterSub = "hand";
    renderPhone();
    res.hand = byId.plater.children.map(text);
    res.head = byId["phead-h"].textContent;
    sheet = { kind: "hand", crew: "default", id: "A-2" };
    renderPhone();
    res.sheet = byId.psheet.children.map(text);
    res.sheetHidden = byId.psheet.hidden;
    tab = "agents";
    laterSub = "";
    sheet = null;

    const s = snap;
    snap = null; // the tab switches below draw nothing
    goTab("later");
    location.hash = "";
    fire("popstate");
    res.back = { tab, body: document.body.dataset.tab };
    // The conversation's field says the keyboard is up: the bar steps aside on the phone, never on the desktop.
    const typing = (on) => fire("message", { origin: location.origin, source: undefined, data: on ? "zmina:typing" : "zmina:typed" });
    typing(true);
    res.keyboardPhone = document.body.className;
    typing(false);
    media.matches = false;
    typing(true);
    res.keyboardDesktop = document.body.className;
    typing(false);
    media.matches = true;
    snap = s;
    JSON.stringify(res);
  `, ctx);
  process.stdout.write(out + "\n");
  process.exit(0);
}

if (process.argv[3] === "decided") {
  // A decided item reads like a check on the page (Done, an answer in words, no No); a decision has its No.
  ctx.cls = cls;
  const out = vm.runInContext(`
    snap = { self: "", nodes: [], crews: [{ key: "default", name: "default" }], tints: {} };
    filter = "all";
    const at = new Date().toISOString();
    const rows = {};
    for (const kind of ["check", "decided", "decision"]) {
      const it = { crew: "default", id: "A-1", kind, title: "Keep the old name", text: "Keep the old name", reason: "links point at it",
        instead: "rename the flag", created: at };
      const row = askRow(it);
      rows[kind] = { buttons: cls(row, "q").map((b) => b.textContent), panel: cls(itemPanel(it, false), "pn").map((p) => p.textContent) };
    }
    // Done on a decided item is only reviewed: nobody is sent anything; on a check it is sent to the dispatcher.
    const acted = [];
    act = (it, action, text, toast) => acted.push(it.kind + " " + action + ": " + toast);
    for (const kind of ["decided", "check"]) done({ crew: "default", id: "A-1", kind });
    JSON.stringify({ rows, acted, checks: [isCheck({ kind: "decided" }), isCheck({ kind: "decision" })] });
  `, ctx);
  process.stdout.write(out + "\n");
  process.exit(0);
}

if (counts) {
  // Decided items wait on nobody: with only those the title, the favicon and the readouts say nothing waits, they are
  // their own last group, newest first, and on the phone they are not "yours by hand" nor counted among the waiting.
  ctx.cls = cls;
  ctx.byId = byId;
  const out = vm.runInContext(`
    const now = Date.now(), at = (min) => new Date(now - min * 60000).toISOString();
    const text = (n) => (typeof n === "string" ? n : n.textContent);
    const role = (r) => ({ role: r, state: "up", status: "idle", since: at(5), icon: "generic" });
    const dec = (id, min) => ({ crew: "default", id, kind: "decided", title: "Call " + id, text: "Call " + id, reason: "why", role: "dev", created: at(min) });
    const ask = { crew: "default", id: "A-9", kind: "decision", title: "Ship it?", text: "Ship it?", rec: "yes", role: "dispatcher", created: at(30) };
    const check = { crew: "default", id: "A-8", kind: "check", title: "Sign in", text: "Sign in", role: "dispatcher", created: at(50) };
    const draw = (todo) => {
      snap = {
        now: new Date(now).toISOString(), self: "", nodes: [], tints: {}, later: [], alarms: [], log: [], tasks: [], work: [], todo,
        crews: [{ key: "default", name: "default", dispatcher: "dispatcher", last_tick: at(0), roles: [role("dispatcher"), role("dev")] }],
      };
      got = now;
      filter = "all";
      render();
      const lists = phoneLists();
      return {
        title: document.title,
        amber: byId.favicon.href.includes("circle"),
        say: byId.say.children.map(text).join(""),
        askHead: text(byId["ask-h"]),
        decidedHidden: byId.decided.hidden,
        decidedHead: text(byId["decided-h"]),
        decidedRows: byId["decided-rows"].children.map((r) => r.dataset.k),
        moveAsks: byId["move-asks"].children.map((r) => r.dataset.k),
        moveDecHead: text(byId["move-dec-h"]),
        moveDec: byId["move-dec"].children.map((r) => r.dataset.k),
        phone: { waiting: lists.waiting.map((i) => i.id), hand: lists.hand.map((i) => i.id), decided: lists.decided.map((i) => i.id) },
      };
    };
    JSON.stringify({ only: draw([dec("A-2", 90), dec("A-3", 10)]), mixed: draw([dec("A-2", 90), ask, check, dec("A-3", 10)]) });
  `, ctx);
  process.stdout.write(out + "\n");
  process.exit(0);
}

if (process.argv[3] === "now") {
  // The first screen: the sentence, the cards in their order, the checks with a deadline as one, the organizations.
  ctx.byId = byId;
  const out = vm.runInContext(`
    const now = new Date(2030, 0, 3, 12, 0).getTime(), at = (min) => new Date(now - min * 60000).toISOString();
    const r = (role, o) => Object.assign({ role, state: "up", status: "idle", since: at(5), icon: "generic" }, o);
    snap = {
      now: new Date(now).toISOString(), self: "node-a", nodes: [{ name: "node-a", self: true }], tints: {},
      crews: [
        { key: "shop", name: "shop", org: "acme", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), roles: [
          r("dispatcher"), r("dev", { status: "busy" }), r("ops", { state: "down", tasks: ["T-2"] })] },
        { key: "default", name: "default", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), roles: [r("dispatcher")] },
        { key: "lab", name: "lab", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), roles: [r("dispatcher")] }],
      todo: [
        { crew: "default", id: "A-1", kind: "check", title: "Sign in on the server", text: "The login runs out 2030-01-03 22:50.", role: "dispatcher", created: at(600) },
        { crew: "default", id: "A-2", kind: "check", title: "Sign in on the laptop", text: "The login runs out 4 January at 11:47.", role: "dispatcher", created: at(500) },
        { crew: "shop", id: "T-9", kind: "waiting", title: "Grant the report role", text: "Grant the report role", role: "dispatcher", blocks: "dispatcher", holds: true, created: at(9000) },
        { crew: "shop", id: "A-4", kind: "decision", title: "May dev ask the customer?", text: "May dev ask the customer?", rec: "Yes, ask", role: "dispatcher", blocks: "dev", holds: true, created: at(3000) },
        { crew: "shop", id: "A-5", kind: "decision", title: "Which font?", text: "Which font?", role: "dev", created: at(30) },
        { crew: "shop", id: "A-6", kind: "decision", title: "Old one", text: "It ran out 2029-11-01 10:00.", role: "dev", created: at(90000) },
        { crew: "shop", id: "A-7", kind: "decided", title: "Renamed a file", text: "Renamed a file", role: "dev", created: at(10) }],
      later: [], alarms: [], log: [], tasks: [], work: [],
    };
    got = Date.now();
    const text = (n) => (typeof n === "string" ? n : n.textContent);
    const kids = (n, c) => n.children.filter((x) => typeof x !== "string" && x.className.split(" ").includes(c));
    render();
    const box = byId.now.children, cols = box[2].children;
    const res = {
      on: document.body.classList.contains("v-now"),
      say: text(box[0]), sub: text(box[1]),
      cards: kids(cols[0], "ncard").map((c) => ({ title: c.children[0].hidden ? "" : text(kids(c.children[0], "nt")[0]), when: c.children[0].hidden ? "" : (kids(c.children[0], "nwhen")[0] || { textContent: "" }).textContent,
        buttons: kids(c, "nact")[0].children.map((b) => b.textContent + (b.className.includes(" p") ? "*" : "")), also: kids(c, "nalso").map((a) => a.children.map(text).join(" | ")).join("; ") })),
      orgs: kids(cols[1], "norg").map((b) => text(b)),
      links: kids(cols[1], "nlnk").map((b) => text(b)),
    };
    // A role stopped at a question on its screen, with nothing on the list: it is what the page says first.
    const keep = snap.todo;
    snap.todo = [];
    snap.crews[0].roles[2] = r("ops");
    snap.crews[2].roles.push(r("writer", { prompt: true, since: at(4), dialog: { id: "d1", question: "Approve this command?", tool: "Bash", subject: "make test", subject_checked: true,
      options: [{ n: 1, label: "Yes" }, { n: 2, label: "No" }] } }));
    render();
    const pb = byId.now.children, pc = pb[2].children;
    res.prompt = { say: text(pb[0]), sub: text(pb[1]), buttons: kids(kids(pc[0], "ncard")[0], "nact")[0].children.map((b) => b.textContent + (b.className.includes(" p") ? "*" : "")),
      orgs: kids(pc[1], "norg").map((b) => text(b)) };
    res.prompt.where = text(kids(kids(pc[0], "ncard")[0], "nl2")[0]);
    // A choice pressed after the question left the role's screen: the page says so in plain words and the card goes.
    const lab = snap.crews[2], writer = lab.roles[lab.roles.length - 1];
    res.other = chooseFailed(lab, writer, new Error("peer: boom"));
    res.over = chooseFailed(lab, writer, new Error("peer: no question on its screen now"));
    render();
    res.afterOver = text(byId.now.children[0]);
    // A dialog's id is made of its words. A snapshot that still carries the question keeps it away (it may have been
    // taken before the answer landed); one without it releases it, and the same question asked again is shown. Both
    // ways a question ends here (the stale error, a choice that went through), for a local crew and a remote one.
    const nowSays = () => text(byId.now.children[0]);
    const again = (crew, role, mark) => {
      const d = role.dialog, out = [];
      mark();
      releaseAsked(); render(); out.push(nowSays());
      role.prompt = false; role.dialog = null;
      releaseAsked(); render(); out.push(nowSays());
      role.prompt = true; role.dialog = d;
      releaseAsked(); render(); out.push(nowSays());
      return out;
    };
    res.sameStale = again(lab, writer, () => {});
    res.sameSent = again(lab, writer, () => asked.add(askKey(lab, writer)));
    writer.prompt = false; writer.dialog = null;
    const far = { key: "node-b/far", name: "far", node: "node-b", remote: true, dispatcher: "dispatcher", last_tick: at(0), roles: [r("dispatcher")] };
    snap.crews.push(far);
    far.roles.push(r("clerk", { prompt: true, since: at(2), dialog: { id: "d1", question: "Send the letter?", options: [{ n: 1, label: "Yes" }] } }));
    const clerk = far.roles[far.roles.length - 1];
    res.farStale = again(far, clerk, () => chooseFailed(far, clerk, new Error("peer: no question on its screen now")));
    res.farSent = again(far, clerk, () => asked.add(askKey(far, clerk)));
    snap.crews.pop();
    snap.todo = keep;
    setHome(false);
    render();
    res.off = !document.body.classList.contains("v-now") && byId.now.children.length === 0;
    JSON.stringify(res);
  `, ctx);
  console.log(out);
  process.exit(0);
}

if (process.argv[3] === "map") {
  // The map: a lane per organization, an organization opened as its crews with a column per machine.
  ctx.byId = byId;
  ctx.cls = cls;
  const out = vm.runInContext(`
    const now = Date.now(), at = (min) => new Date(now - min * 60000).toISOString();
    const r = (role, o) => Object.assign({ role, state: "up", status: "idle", since: at(5), icon: "generic", dir: "/home/alex/work/" + role }, o);
    snap = {
      now: new Date(now).toISOString(), self: "node-a", nodes: [{ name: "node-a", self: true }, { name: "node-b" }], tints: {},
      crews: [
        { key: "shop", name: "shop", org: "acme", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), roles: [
          r("dispatcher"), r("dev", { status: "busy", tasks: ["T-7"] }), r("ops", { state: "down", place: "node-b", tasks: ["T-2"] }),
          r("seo", { state: "down", tasks: ["T-3"] })] },
        { key: "node-b/shop", name: "shop", org: "acme", node: "node-b", remote: true, dispatcher: "dispatcher", last_tick: at(0), roles: [
          r("dispatcher"), r("ops")] },
        { key: "office", name: "office", org: "acme", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), roles: [r("dispatcher")] },
        { key: "default", name: "default", node: "node-a", dispatcher: "dispatcher", last_tick: at(0), roles: [r("dispatcher"), r("writer")] }],
      todo: [{ crew: "office", id: "A-1", kind: "decision", title: "Ship it?", text: "Ship it?", role: "dispatcher", created: at(60) },
        { crew: "shop", id: "A-4", kind: "decision", title: "Which host?", text: "Which host?", role: "ops", created: at(20) },
        { crew: "default", id: "A-2", kind: "decision", title: "Which font?", text: "Which font?", role: "writer", created: at(30) }],
      later: [], alarms: [], log: [], tasks: [{ crew: "shop", id: "T-2", title: "Move the database" }, { crew: "shop", id: "T-3", title: "Write the page titles" }],
      work: [{ crew: "shop", id: "T-7", role: "dev", state: "open", lane: "go", title: "Build the login page" },
        { crew: "shop", id: "T-8", role: "dispatcher", state: "open", lane: "others", on: "alex", title: "Sign the contract" }],
    };
    got = now;
    const text = (n) => (typeof n === "string" ? n : n.textContent);
    const res = {};
    const draw = (f) => {
      store["zmina.crew"] = f;
      render();
      return byId.map.children[1];
    };
    let body = draw("all");
    res.on = byId.deck.className.split(" ").includes("map-on");
    res.lanes = cls(body, "mp-lane").slice(1).map((l) => ({ k: l.dataset.k, want: text(l.children[0]), org: text(l.children[1]), work: text(l.children[2]), others: text(l.children[3]),
      dots: cls(l, "mp-m").map((m) => text(m.children[0]) + ":" + m.children.slice(1).map((d) => d.className.split(" ")[1]).join("")) }));
    body = draw("org:acme");
    res.head = text(byId.map.children[0]);
    res.crews = cls(body, "mp-crew").map((c) => ({ head: text(c.children[0]),
      machines: cls(c, "mp-mc").map((m) => text(m.children[0]) + ": " + cls(m, "mp-a").map((a) => a.className.split(" ")[1] + " " + text(a)).join(" | ")) }));
    res.moveAsks = byId["move-asks"].children.map((row) => row.dataset.k);
    res.dispatcher = scopeDispatcher();
    // The reviewer's cases, each on a small snapshot of its own.
    const lanes = (crews, todo, work) => {
      Object.assign(snap, { crews, todo: todo || [], work: work || [] });
      const b = draw("all");
      return cls(b, "mp-lane").slice(1).map((l) => l.dataset.k + " | " + text(l.children[0]) + " | " + text(l.children[1]) + " | " + text(l.children[2]));
    };
    const crew = (key, o, roles) => Object.assign({ key, name: key.split("/").pop(), node: key.includes("/") ? key.split("/")[0] : "node-a", remote: key.includes("/"),
      dispatcher: "dispatcher", last_tick: at(0), roles }, o);
    // Two crews of one name in two organizations stay two lanes.
    res.sameName = lanes([crew("default", { org: "acme" }, [r("dev")]), crew("node-b/default", { org: "example" }, [r("dev")])]);
    // A copy that is not started never turns a running role into one that is down.
    res.running = lanes([crew("shop", {}, [r("dev", { state: "down", place: "node-b", tasks: ["T-1"] })]), crew("node-b/shop", {}, [r("dev", { status: "busy" })]),
      crew("other", {}, [r("dev")])]);
    // Two copies that both run are two roles.
    res.bothUp = lanes([crew("shop", {}, [r("dispatcher")]), crew("node-b/shop", {}, [r("dispatcher")]), crew("other", {}, [r("dev")])]);
    // A crew with nobody up and only a check, or only work that waits on someone, is still on the map.
    res.quiet = lanes([crew("shop", {}, [r("dispatcher", { state: "down" })]), crew("office", {}, [r("dev")]), crew("lab", {}, [r("dev", { state: "down" })])],
      [{ crew: "shop", id: "A-1", kind: "check", title: "Inspect the service", text: "Inspect the service", role: "dispatcher", created: at(5) }],
      [{ crew: "lab", id: "T-1", role: "dev", state: "open", lane: "others", on: "alex", title: "Wait for the keys" }]);
    // The oldest wait of the organization leads, whichever crew it is in.
    res.oldest = lanes([crew("a", { org: "acme" }, [r("dev-a")]), crew("z", { org: "acme" }, [r("dev-z")]), crew("other", {}, [r("dev")])],
      [{ crew: "a", id: "A-1", kind: "decision", title: "NEW", text: "NEW", role: "dev-a", created: at(1) },
        { crew: "z", id: "A-1", kind: "decision", title: "OLD", text: "OLD", role: "dev-z", created: at(24 * 60) }]);
    // Crews retired into each other in a ring do not stop the map; a chain ends at the crew it went on as.
    res.ring = lanes([crew("a", { retired: true, moved_to: "node-a/b" }, [r("dev", { state: "down" })]), crew("b", { retired: true, moved_to: "node-a/a" }, [r("dev", { state: "down" })]),
      crew("other", {}, [r("dev")])], [{ crew: "a", id: "A-1", kind: "decision", title: "Ship it?", text: "Ship it?", role: "dev", created: at(5) }]);
    res.chain = [orgOf("a"), (snap.crews = [crew("a", { retired: true, moved_to: "node-a/b" }, []), crew("b", { retired: true, moved_to: "node-a/c" }, []), crew("c", { org: "acme" }, [r("dev")])], orgOf("a"))];
    // A copy that is not started does not hide that the running copy's crew lost its ticker.
    res.ticker = lanes([crew("shop", { last_tick: at(10) }, [r("dispatcher")]), crew("node-b/shop", {}, [r("dispatcher", { state: "down" })]), crew("other", {}, [r("dev")])],
      [{ crew: "node-b/shop", id: "A-1", kind: "decision", title: "Ship it?", text: "Ship it?", role: "dispatcher", created: at(5) }]);
    store["zmina.crew"] = "org:gone";
    render();
    res.goneFilter = filter;
    view = "board";
    render();
    res.board = !byId.deck.className.split(" ").includes("map-on") && byId.map.children.length === 0;
    JSON.stringify(res);
  `, Object.assign(ctx, { store, patch: (el, kids) => el.replaceChildren(...kids), setText: (el, t) => { el.textContent = t; }, focusMark: () => null, refocus() {} }));
  process.stdout.write(out + "\n");
  process.exit(0);
}

// Two nodes, each with its default crew, each asking the same question as A-1.
const ask = (crew) => ({ crew, id: "A-1", kind: "decision", title: "Approve release", text: "Approve release", rec: "yes", reason: "Ready", created: new Date().toISOString() });
ctx.cases = { asks: [ask("default"), ask("node-b/default")] };
ctx.cls = cls;
const out = vm.runInContext(`
  snap = {
    self: "node-a",
    nodes: [{ name: "node-a", self: true }, { name: "node-b" }],
    crews: [{ key: "default", name: "default", node: "node-a" }, { key: "node-b/default", name: "default", node: "node-b", remote: true }],
    tints: {},
  };
  const words = (row) => cls(row, "words")[0].textContent;
  const labels = (row) => cls(row, "cl").map((e) => e.textContent);
  const views = {};
  for (const f of ["all", "node:node-b", "node-b/default"]) {
    filter = f;
    views[f] = {
      cockpit: cases.asks.map((it) => ({ words: words(moveRow(it, false)), labels: labels(moveRow(it, false)) })),
      lean: cases.asks.map((it) => ({ words: words(askRow(it)), labels: labels(askRow(it)) })),
    };
  }
  JSON.stringify(views);
`, ctx);
process.stdout.write(out + "\n");
