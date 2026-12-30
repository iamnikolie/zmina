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
  set("#bypass-h", "Запросы разрешений");
  set("#bypass-h + p", "Спрашивают ли роли на этом устройстве, прежде чем выполнить команду или изменить файл. Занятая роль перейдёт в новый режим, когда закончит ход, и сохранит разговор.");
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

// The permission mode of each crew on this machine: what zmina bypass shows and switches.
const bypassBox = document.getElementById("bypass");
const bypassSaved = document.getElementById("bypass-saved");
const MODES = [
  ["on", ui("Do not ask", "Не спрашивать")],
  ["off", ui("Ask", "Спрашивать")],
  ["clear", ui("As the crew file says", "Как в файле команды")],
];

function bypassSays(c) {
  if (c.error) return c.error;
  const names = (list) => list.map((r) => r.role).join(", ");
  const asks = c.roles.filter((r) => r.mode === "off");
  const own = c.roles.filter((r) => r.mode === "own");
  const stale = c.roles.filter((r) => r.stale);
  const parts = [];
  if (asks.length === c.roles.length) parts.push(ui("Every role asks.", "Спрашивают все роли."));
  else if (asks.length) parts.push(ui("Ask: ", "Спрашивают: ") + names(asks) + ".");
  if (own.length) parts.push(ui("Keep their own mode: ", "В своём режиме: ") + names(own) + ".");
  if (stale.length) parts.push(ui("Still in the old mode until their turn ends: ", "До конца хода в старом режиме: ") + names(stale) + ".");
  return parts.join(" ") || ui("No role asks.", "Ни одна роль не спрашивает.");
}

function bypassRow(c) {
  const row = document.createElement("div");
  row.className = "crew-mode";
  const name = document.createElement("h3");
  name.textContent = c.key;
  const group = document.createElement("div");
  group.className = "modes";
  group.setAttribute("role", "group");
  group.setAttribute("aria-label", c.key);
  for (const [to, label] of MODES) {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = label;
    b.disabled = Boolean(c.error);
    b.setAttribute("aria-pressed", String(!c.error && (c.machine || "clear") === to));
    b.onclick = () => switchBypass(row, c.key, to);
    group.append(b);
  }
  const says = document.createElement("p");
  says.className = "hint";
  says.textContent = bypassSays(c);
  row.append(name, group, says);
  return row;
}

async function switchBypass(row, crew, to) {
  for (const b of row.querySelectorAll("button")) b.disabled = true;
  bypassSaved.textContent = ui("Switching. Idle roles start again now.", "Переключаю. Свободные роли сейчас перезапустятся.");
  try {
    const r = await fetch("api/bypass", { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" }, body: JSON.stringify({ crew, to }) });
    if (!r.ok) throw new Error((await r.text()).trim());
    row.replaceWith(bypassRow(await r.json()));
    bypassSaved.textContent = ui("Saved.", "Сохранено.");
  } catch (e) {
    for (const b of row.querySelectorAll("button")) b.disabled = false;
    bypassSaved.textContent = ui("Not switched: ", "Не переключено. ") + e.message;
  }
}

fetch("api/bypass", { cache: "no-store" }).then((r) => { if (!r.ok) throw new Error(r.statusText); return r.json(); })
  .then((crews) => {
    if (crews.length) bypassBox.replaceChildren(...crews.map(bypassRow));
    else bypassBox.textContent = ui("No crew on this machine.", "На этом устройстве нет команд.");
  })
  .catch((e) => { bypassBox.textContent = ui("Could not read it: ", "Не удалось прочитать. ") + e.message; });
