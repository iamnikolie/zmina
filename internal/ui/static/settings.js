"use strict";
// The cockpit's settings: the language work is said to the owner in, and what the plain text of the records may cost a
// day. Saved on the server (~/.zmina/ui-settings.json), so every browser that opens the cockpit sees the same choice.

let ru = false;
try { ru = localStorage.getItem("zmina.ui.lang") === "ru"; } catch { /* English */ }
const ui = (en, russian) => ru ? russian : en;
if (ru) {
  document.documentElement.lang = "ru";
  const set = (selector, text) => { document.querySelector(selector).textContent = text; };
  set("h1", "Настройки");
  set(".links a:first-child", "Доска");
  set(".links a:nth-child(2)", "Чат");
  set(".links a:last-child", "Терминалы");
  set("#interface-h", "Язык интерфейса");
  set("#interface-h + p", "Только в этом браузере.");
  set("#lang-h", "Язык пояснений");
  set("#lang-h + p", "На этом языке доска объясняет вам задачи. Для общения между агентами действуют настройки команды.");
  set("#cap-h", "Дневной бюджет на пояснения");
  set("#cap-h + p", "Модель объясняет каждую задачу, шаг и вопрос после изменения. Когда на этом устройстве исчерпан дневной бюджет, пояснения откладываются до завтра. Ноль отключает их.");
  set("label[for=cap-v]", "Долларов в день");
  set("#cap button", "Сохранить");
}
for (const button of document.querySelectorAll("#interface button")) {
  const active = button.lang === (ru ? "ru" : "en");
  button.classList.toggle("on", active);
  button.setAttribute("aria-pressed", String(active));
  button.onclick = () => {
    try {
      localStorage.setItem("zmina.ui.lang", button.lang);
      location.reload();
    } catch {
      document.getElementById("interface-error").textContent = ui("Could not save this browser preference.", "Браузер не сохранил настройку.");
    }
  };
}

// LANGS are the languages offered, each named in itself; "" is automatic.
const LANGS = [
  ["", ui("Automatic", "Автоматически"), ui("each crew’s owner_lang, else this browser’s language", "Язык владельца команды или язык браузера")],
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
  if (!r.ok) { saved.textContent = ui("Not saved: ", "Не сохранено. ") + (await r.text()).trim(); return; }
  const s = await r.json();
  draw(s.lang || "");
  drawCap(s);
  saved.textContent = ui("Saved. Explanations will update in a few minutes.", "Сохранено. Пояснения обновятся через несколько минут.");
}

const capForm = document.getElementById("cap");
const capIn = document.getElementById("cap-v");
const capSaved = document.getElementById("cap-saved");
const spent = document.getElementById("spent");

function drawCap(s) {
  capIn.value = s.plain_cap ?? s.plain_cap_default ?? 3;
  spent.textContent = s.plain_spent != null ? ui("spent today: $", "сегодня потрачено $") + Number(s.plain_spent).toFixed(2) : "";
}

capForm.onsubmit = async (e) => {
  e.preventDefault();
  capSaved.textContent = "";
  const v = Number(capIn.value);
  const r = await fetch("api/settings", { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" }, body: JSON.stringify({ plain_cap: v }) });
  if (!r.ok) { capSaved.textContent = ui("Not saved: ", "Не сохранено. ") + (await r.text()).trim(); return; }
  drawCap(await r.json());
  capSaved.textContent = v === 0 ? ui("Saved. Explanations are off.", "Сохранено. Пояснения отключены.") : ui("Saved.", "Сохранено.");
};

fetch("api/settings", { cache: "no-store" }).then((r) => r.json()).then((s) => { draw(s.lang || ""); drawCap(s); }).catch(() => draw(""));
