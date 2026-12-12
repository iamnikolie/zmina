// The sign-in page (D-10): a one-time code, sent to the owner by zmina ui's --code-command when the page asks, or
// printed by zmina ui connect in the owner's terminal; then enter it. With no code command the page opens on the
// code step. A right code sets the same device cookie as the ?token= link, and the page it stood for opens. The step
// survives a reload while the code lives: iOS may reload a home-screen app left for Telegram.
"use strict";
(() => {
  const $ = (id) => document.getElementById(id);
  let ru = false;
  try { ru = localStorage.getItem("zmina.ui.lang") === "ru"; } catch { /* English */ }
  const ui = (en, russian) => ru ? russian : en;
  if (ru) {
    document.documentElement.lang = "ru";
    document.title = "Вход · zmina";
    $("head").textContent = "Вход на этом устройстве";
    $("lead").replaceChildren("Zmina пришлёт одноразовый код. Можно получить его командой ", $("lead").querySelector("code"), " на машине, где работает Zmina.");
    $("send").textContent = "Получить код";
    $("have").textContent = "У меня есть код";
    document.querySelector("label[for=code]").textContent = "Код";
    $("go").textContent = "Войти";
    $("again").textContent = "Получить новый код";
  }
  const KEY = "zmina.signin", TTL = 5 * 60e3, GAP = 60;
  const keep = (v) => { try { v ? localStorage.setItem(KEY, JSON.stringify(v)) : localStorage.removeItem(KEY); } catch (_) { /* this visit only */ } };
  const kept = () => { try { return JSON.parse(localStorage.getItem(KEY) || "null"); } catch (_) { return null; } };
  const post = (path, body) => fetch(path, { method: "POST", headers: { "Content-Type": "application/json", "X-Zmina": "1" }, body: JSON.stringify(body || {}), cache: "no-store" });
  const field = $("code");
  let timer = 0;

  function say(id, text, bad) { $(id).textContent = text; $(id).classList.toggle("bad", !!bad); }
  function invalid(on) { field.setAttribute("aria-invalid", on ? "true" : "false"); }

  // Show the remaining wait until another code can be sent.
  function countdown(s) {
    clearInterval(timer);
    const b = $("again");
    let left = Math.max(0, Math.ceil(s));
    const tick = () => {
      if (left <= 0) { clearInterval(timer); b.disabled = false; b.textContent = ui("Send a new code", "Получить новый код"); return; }
      b.disabled = true;
      b.textContent = ui("New code in ", "Новый код через ") + left + ui(" s", " с");
      left--;
    };
    tick();
    timer = setInterval(tick, 1000);
  }

  // step2 is the code step: what happened, the field, the countdown to a new code.
  function step2(wait) {
    $("ask").hidden = true;
    $("enter").hidden = false;
    $("head").textContent = ui("Code sent", "Код отправлен");
    $("lead").textContent = ui("Enter the 6 digits. The code works once, for 5 minutes.", "Введите 6 цифр. Одноразовый код действует 5 минут.");
    field.value = "";
    invalid(false);
    field.focus();
    countdown(wait);
  }

  // typing is the code step for a code from zmina ui connect: nothing was sent; with no code command, nothing can be.
  function typing(sends) {
    $("ask").hidden = true;
    $("enter").hidden = false;
    $("head").textContent = ui("Sign in on this device", "Вход на этом устройстве");
    $("lead").textContent = ui("On the machine where zmina runs, run zmina ui connect and enter the 6 digits it prints. ", "Выполните zmina ui connect на машине, где работает Zmina, и введите 6 цифр. ") +
      ui("The code works once, for 5 minutes.", "Одноразовый код действует 5 минут.");
    $("again").hidden = !sends;
    if (sends) { clearInterval(timer); $("again").disabled = false; $("again").textContent = ui("Send a code instead", "Получить код"); }
    field.value = "";
    invalid(false);
    field.focus();
  }

  async function ask(status) {
    const button = status === "ask-status" ? $("send") : $("again");
    button.disabled = true;
    say(status, ui("Sending…", "Отправка…"));
    try {
      const r = await post("/api/signin/code");
      const data = await r.json().catch(() => ({}));
      if (r.status === 429) {
        // A code went out a moment ago (this page reloaded, or another one asked): its field is the way on.
        if (status === "ask-status") { button.disabled = false; step2(data.wait || GAP); }
        else countdown(data.wait || GAP);
        say("status", ui("A code was sent a moment ago. Use it, or wait for a new one.", "Код уже отправлен. Введите его или дождитесь нового."), true);
        return;
      }
      if (!r.ok) { say(status, ui("The code could not be sent. Try again in a minute.", "Не удалось отправить код. Повторите через минуту."), true); button.disabled = false; return; }
      keep({ sentAt: Date.now() });
      say("ask-status", "");
      say("status", "");
      step2(GAP);
    } catch (_) {
      say(status, ui("No connection. Try again.", "Нет связи. Повторите попытку."), true);
      button.disabled = false;
    }
  }

  // open loads the page this one stood for. A ?token= in its address (a wrong one is how this page came up) would be
  // tried again and counted as a wrong try, so it goes; with the same address a reload, since a navigation to it
  // with a #tab in it would only scroll.
  function open() {
    const u = new URL(location.href);
    if (!u.searchParams.has("token")) { location.reload(); return; }
    u.searchParams.delete("token");
    location.replace(u.pathname + u.search + u.hash);
  }

  $("ask").addEventListener("submit", (e) => { e.preventDefault(); ask("ask-status"); });
  $("have").addEventListener("click", () => typing(true));
  $("again").addEventListener("click", () => ask("status"));
  field.addEventListener("input", () => {
    field.value = field.value.replace(/\D/g, "").slice(0, 6);
    if (field.getAttribute("aria-invalid") === "true") { invalid(false); say("status", ""); }
    if (field.value.length === 6) $("enter").requestSubmit();
  });
  $("enter").addEventListener("submit", async (e) => {
    e.preventDefault();
    const code = field.value;
    if (!/^\d{6}$/.test(code)) { invalid(true); say("status", ui("The code is 6 digits.", "Код состоит из 6 цифр."), true); return; }
    $("go").disabled = true;
    say("status", ui("Checking…", "Проверка…"));
    try {
      const r = await post("/api/signin/verify", { code });
      if (r.ok) { keep(null); say("status", ui("Signed in. Opening…", "Вход выполнен. Открываем…")); open(); return; }
      if (r.status === 429) {
        const data = await r.json().catch(() => ({}));
        say("status", ui("Too many wrong tries. Wait ", "Слишком много попыток. Подождите ") + (data.wait || 60) + ui(" seconds and try again.", " с и повторите попытку."), true);
        field.value = "";
        $("go").disabled = false;
        return;
      }
      invalid(true);
      say("status", $("again").hidden ? ui("Wrong or expired code. Check it, or run zmina ui connect again.", "Код неверный или устарел. Проверьте код или повторите zmina ui connect.") :
        ui("Wrong or expired code. Check it, or send a new one.", "Код неверный или устарел. Проверьте код или запросите новый."), true);
      field.value = "";
      field.focus();
    } catch (_) {
      say("status", ui("No connection. Try again.", "Нет связи. Повторите попытку."), true);
    }
    $("go").disabled = false;
  });

  // A code asked for less than five minutes ago: open on its step, with what is left of the wait. With no code
  // command, on the step for a code from zmina ui connect.
  const was = kept();
  if (was && Date.now() - was.sentAt < TTL) step2(GAP - (Date.now() - was.sentAt) / 1000);
  else keep(null);
  fetch("/api/signin", { cache: "no-store" }).then((r) => r.ok ? r.json() : null).then((info) => {
    if (info && !info.send) typing(false);
  }).catch(() => { /* the page stays as it is */ });
})();
