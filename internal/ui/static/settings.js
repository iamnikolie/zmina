"use strict";
// The cockpit's settings: for now the language work is explained to the owner in. Saved on the server
// (~/.zmina/ui-settings.json), so every browser that opens the cockpit sees the same choice.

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
  draw((await r.json()).lang || "");
  saved.textContent = "Saved. Open a card again to read it in this language.";
}

fetch("api/settings", { cache: "no-store" }).then((r) => r.json()).then((s) => draw(s.lang || "")).catch(() => draw(""));
