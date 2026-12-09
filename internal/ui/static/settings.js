"use strict";
// The cockpit's settings: the language work is said to the owner in, and what the plain text of the records may cost a
// day. Saved on the server (~/.zmina/ui-settings.json), so every browser that opens the cockpit sees the same choice.

// LANGS are the languages offered, each named in itself; "" is automatic.
const LANGS = [
  ["", "Automatic", "each crew's owner_lang, else this browser's language"],
  ["ru", "Русский"], ["uk", "Українська"], ["en", "English"], ["pl", "Polski"],
  ["de", "Deutsch"], ["es", "Español"], ["fr", "Français"], ["pt", "Português"],
];

const box = document.getElementById("langs");
const saved = document.getElementById("saved");

function draw(current) {
  box.replaceChildren(...LANGS.map(([code, name, note]) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "lang" + (code === current ? " on" : "");
    b.setAttribute("role", "radio");
    b.setAttribute("aria-checked", String(code === current));
    const n = document.createElement("span");
    n.className = "name";
    n.textContent = name;
    b.append(n);
    const c = document.createElement("span");
    c.className = "code";
    c.textContent = note || code;
    b.append(c);
    b.onclick = () => save(code);
    return b;
  }));
}

async function save(lang) {
  saved.textContent = "";
  const r = await fetch("api/settings", { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" }, body: JSON.stringify({ lang }) });
  if (!r.ok) { saved.textContent = "Not saved: " + (await r.text()).trim(); return; }
  const s = await r.json();
  draw(s.lang || "");
  drawCap(s);
  saved.textContent = "Saved. The board is said again in this language over the next minutes.";
}

const capForm = document.getElementById("cap");
const capIn = document.getElementById("cap-v");
const capSaved = document.getElementById("cap-saved");
const spent = document.getElementById("spent");

function drawCap(s) {
  capIn.value = s.plain_cap ?? s.plain_cap_default ?? 3;
  spent.textContent = s.plain_spent != null ? "spent today: $" + Number(s.plain_spent).toFixed(2) : "";
}

capForm.onsubmit = async (e) => {
  e.preventDefault();
  capSaved.textContent = "";
  const v = Number(capIn.value);
  const r = await fetch("api/settings", { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" }, body: JSON.stringify({ plain_cap: v }) });
  if (!r.ok) { capSaved.textContent = "Not saved: " + (await r.text()).trim(); return; }
  drawCap(await r.json());
  capSaved.textContent = v === 0 ? "Saved. No plain text is made." : "Saved.";
};

fetch("api/settings", { cache: "no-store" }).then((r) => r.json()).then((s) => { draw(s.lang || ""); drawCap(s); }).catch(() => draw(""));
