/* Terminal bytes stay bytes: xterm renders output; nothing from a role becomes HTML. */
(() => {
  "use strict";
  const ui = window.zminaChatText;
  const params = new URLSearchParams(location.search);
  // Embedded (the cockpit's Workspace frames it): the page has no header of its own, takes the cockpit's colours and
  // attaches to the role the address names, again whenever the connection drops. ?embed=1&node=<node>&crew=<crew>&target=<role>.
  const embed = params.get("embed") === "1";
  if (!embed && params.get("view") !== "terminal") { location.replace("chat.html" + location.search); return; }
  const byId = id => document.getElementById(id);
  const node = byId("node"), target = byId("target"), status = byId("status");
  const connect = byId("connect"), disconnect = byId("disconnect");
  document.body.classList.toggle("term-embed", embed);
  // The cockpit's tokens (they follow its colour scheme), so the terminal and the page are one surface with the pane.
  const wear = () => {
    if (!embed || window.parent === window) return;
    try {
      const from = window.parent.getComputedStyle(window.parent.document.documentElement);
      for (const name of ["--bg", "--panel", "--panel2", "--line", "--line2", "--ink", "--muted", "--faint", "--work", "--you", "--bad"]) {
        const value = from.getPropertyValue(name).trim();
        if (value) document.documentElement.style.setProperty(name, value);
      }
    } catch (_) { /* not the cockpit's page */ }
  };
  wear();
  const historyView = byId("history-view"), historyText = byId("history-text"), historyToggle = byId("history-toggle");
  let historyRequest = null, historyReady = false, liveTarget = null, touchY = null, touchX = null;
  const settings = byId("session-settings"), title = byId("session-title");
  let connected = false, keyboard = false, currentSession = "", currentLabel = "", inputRuntime = "claude";
  const draft = byId("draft"), draftPanel = byId("draft-panel"), speechStatus = byId("speech-status"), mic = byId("dictate");
  const language = byId("speech-language"), sendDraft = byId("send-draft");
  const Recognition = window.SpeechRecognition || window.webkitSpeechRecognition;
  let recognition = null, listening = false, draftSession = "", draftLabel = "", baseDraft = "", clearedDraft = null;
  try { language.value = localStorage.getItem("zmina-speech-language") || "ru-RU"; } catch (_) { /* storage may be disabled */ }
  language.addEventListener("change", () => { try { localStorage.setItem("zmina-speech-language", language.value); } catch (_) { /* optional */ } });
  // The terminal's colours are the page's: the ANSI green, red, yellow, blue and cyan are the tokens (work, bad, you, muted),
  // so a tmux status line is in the system and not lime. Where the page has no such token (the standalone one) xterm's own stay.
  const ANSI = {green: "--work", brightGreen: "--work", red: "--bad", brightRed: "--bad", yellow: "--you", brightYellow: "--you", blue: "--muted", brightBlue: "--muted", cyan: "--muted", brightCyan: "--muted"};
  const theme = () => {
    const css = getComputedStyle(document.documentElement), token = name => css.getPropertyValue(name).trim();
    const colours = {background: token("--bg"), foreground: token("--ink"), cursor: token("--ink")};
    for (const [colour, name] of Object.entries(ANSI)) if (token(name)) colours[colour] = token(name);
    return colours;
  };
  const terminal = new Terminal({fontSize: embed ? 13 : 16, fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace", theme: theme(), scrollback: 5000, allowProposedApi: false});
  const fit = new FitAddon.FitAddon(); terminal.loadAddon(fit); terminal.open(byId("terminal"));
  let socket = null, targets = [], loading = 0;
  const encoder = new TextEncoder();
  function report(text, failed = false) { status.textContent = text; status.classList.toggle("failed", failed); status.hidden = connected && !failed; }
  function speechReport(text, failed = false) { speechStatus.hidden = !text; speechStatus.textContent = text; speechStatus.classList.toggle("failed", failed); }
  function draftState() {
    draftPanel.hidden = !listening && !draft.value;
    sendDraft.hidden = !draft.value.trim();
    byId("clear-draft").disabled = !draft.value && !clearedDraft;
    byId("clear-draft").textContent = clearedDraft ? ui("Undo clear") : ui("Clear message");
    sendDraft.disabled = !connected || listening || !draft.value.trim() || draftSession !== currentSession;
    byId("edit-draft").disabled = listening || !draft.value;
    byId("draft-destination").textContent = draft.value || listening ? `· ${draftLabel}` : "";
  }
  function setKeyboard(enabled) {
    keyboard = enabled;
    terminal.textarea.readOnly = !enabled; terminal.textarea.inputMode = enabled ? "text" : "none";
    byId("keyboard").setAttribute("aria-pressed", String(enabled));
    if (enabled) { showLive(); terminal.focus(); } else terminal.blur();
  }
  function micState(active) { mic.setAttribute("aria-label", active ? ui("Stop dictation") : ui("Dictate")); mic.setAttribute("title", active ? ui("Stop dictation") : ui("Dictate")); mic.setAttribute("aria-pressed", String(active)); }
  function finishSpeech(abort = false) {
    if (!recognition) return;
    if (abort) {
      const old = recognition; recognition = null; listening = false;
      micState(false); old.abort(); draftState();
    } else recognition.stop();
  }
  function keys(enabled) {
    connected = enabled;
    document.querySelectorAll(".term-keys button, [data-key], #keyboard").forEach(button => { button.disabled = !enabled; });
    mic.disabled = !enabled;
    historyToggle.disabled = !enabled;
    byId("restore-input").disabled = !enabled || inputRuntime === "codex";
    draftState();
  }
  setKeyboard(false);
  function stop() { showLive(); finishSpeech(true); setKeyboard(false); const old = socket; socket = null; if (old) old.close(); keys(false); disconnect.disabled = true; connect.disabled = !target.value; }
  function size() { fit.fit(); if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({type: "resize", cols: Math.max(2, Math.min(terminal.cols, 500)), rows: Math.max(2, Math.min(terminal.rows, 300))})); }
  new ResizeObserver(size).observe(byId("terminal"));
  window.visualViewport?.addEventListener("resize", () => { document.body.style.height = window.visualViewport.height + "px"; size(); });
  matchMedia("(prefers-color-scheme: light)").addEventListener("change", () => { wear(); terminal.options.theme = theme(); });
  terminal.onData(data => { if (socket?.readyState === WebSocket.OPEN) socket.send(encoder.encode(data)); });
  terminal.onBinary(data => { if (socket?.readyState === WebSocket.OPEN) socket.send(Uint8Array.from(data, char => char.charCodeAt(0))); });
  // An empty node means local. Preserve the requested name while a peer is unavailable.
  let nodeName = params.get("node") || "";
  const role = params.get("role") ?? params.get("target");
  let wanted = params.has("crew") || role !== null
    ? {crew: params.get("crew"), role: params.has("target") && params.get("target") !== role ? null : role}
    : null;
  function selected() {
    if (node.selectedIndex < 0 || !target.value) return null;
    const row = targets[Number(target.value)];
    return row?.state === "up" && row.crew && row.role ? row : null;
  }
  function save() {
    const state = new URLSearchParams();
    if (nodeName) state.set("node", nodeName);
    if (wanted) { state.set("crew", wanted.crew); state.set("role", wanted.role); }
    byId("chat-link").href = "chat.html?" + state;
    if (!embed) {
      state.set("view", "terminal");
      history.replaceState(null, "", location.pathname + "?" + state);
    }
  }
  async function loadTargets() {
    clearTimeout(retryTimer);
    stop();
    const generation = ++loading;
    targets = [];
    target.replaceChildren(new Option(ui("Loading roles…"), ""));
    connect.disabled = true;
    title.textContent = ui("Choose a role");
    if (wanted || nodeName) byId("chat-link").removeAttribute("href");
    report(ui("Loading roles…"));
    try {
      const response = await fetch("/api/terminal/nodes", {cache: "no-store"});
      if (!response.ok) throw new Error(ui("Nodes unavailable. Reload the page."));
      const nodes = await response.json();
      if (generation !== loading) return;
      node.replaceChildren();
      nodes.forEach(row => node.add(new Option(row.local ? `${row.name || ui("This node")}${ui(" · local")}` : row.name, row.local ? "" : row.name)));
      node.selectedIndex = nodes.findIndex(row => nodeName ? row.name === nodeName : row.local);
      if (node.selectedIndex < 0) {
        target.replaceChildren(new Option(ui("Choose a node"), ""));
        report((nodeName || ui("This node")) + ui(" is unavailable"), true);
        return;
      }
      const result = await fetch("/api/terminal/targets?" + new URLSearchParams({node: nodeName}), {cache: "no-store"});
      if (!result.ok) throw new Error(await result.text());
      const rows = await result.json();
      if (generation !== loading) return;
      targets = rows;
      target.replaceChildren(new Option(ui("Choose a role"), ""));
      rows.forEach((row, index) => {
        const option = new Option(`${row.crew} / ${row.role} · ${ui(row.state)}`, String(index));
        option.disabled = row.state !== "up";
        target.add(option);
      });
      if (!wanted) {
        if (nodeName) save();
        report(rows.some(row => row.state === "up") ? ui("Choose a role, then connect.") : ui("No running roles. Start a role, then refresh."));
        return;
      }
      if (!wanted.crew || !wanted.role) { report(ui("The link needs a crew and role."), true); return; }
      const index = rows.findIndex(row => row.crew === wanted.crew && row.role === wanted.role && row.state === "up");
      if (index < 0) { report(ui("Role unavailable") + " · " + wanted.crew + " / " + wanted.role, true); return; }
      target.value = String(index);
      connect.disabled = false;
      save();
      report(ui("Ready to connect."));
      if (embed) connect.click();
    } catch (error) {
      if (generation !== loading) return;
      target.replaceChildren(new Option(ui("Roles unavailable"), ""));
      report(error.message, true);
    } finally {
      // Only a complete address can recover automatically. Recheck both the node and the role.
      if (generation === loading && embed && wanted?.crew && wanted.role && !target.value)
        retryTimer = setTimeout(loadTargets, 5000);
    }
  }
  // A dropped connection is made again, a little later each time.
  let retries = 0, retryTimer = 0;
  function again(why) {
    clearTimeout(retryTimer);
    if (!embed || !target.value) return;
    retries = Math.min(retries + 1, 6);
    report((why || ui("Disconnected")) + ui(", again in ") + retries * 2 + ui("s"), true);
    retryTimer = setTimeout(loadTargets, retries * 2000);
  }
  connect.addEventListener("click", () => {
    clearTimeout(retryTimer);
    const chosen = selected();
    if (!chosen || chosen.crew !== wanted?.crew || chosen.role !== wanted.role) return;
    stop(); save(); terminal.reset(); fit.fit(); report(ui("Connecting…")); connect.disabled = true;
    currentSession = JSON.stringify([nodeName, chosen.crew, chosen.role]);
    inputRuntime = chosen.runtime || "claude";
    liveTarget = {node: nodeName, crew: chosen.crew, role: chosen.role};
    currentLabel = `${node.options[node.selectedIndex]?.textContent.replace(ui(" · local"), "") || "local"} / ${chosen.crew} / ${chosen.role}`;
    title.textContent = currentLabel;
    const query = new URLSearchParams({node: nodeName, crew: chosen.crew, role: chosen.role, cols: Math.max(2, Math.min(terminal.cols, 500)), rows: Math.max(2, Math.min(terminal.rows, 300))});
    const ws = new WebSocket(`${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/api/terminal/connect?${query}`);
    socket = ws; ws.binaryType = "arraybuffer";
    let lastError = "";
    ws.onmessage = event => {
      if (socket !== ws) return;
      if (typeof event.data !== "string") { terminal.write(new Uint8Array(event.data)); return; }
      const message = JSON.parse(event.data);
      if (message.error) { lastError = message.error; report(message.error, true); }
      if (message.status === "connected") { retries = 0; keys(true); disconnect.disabled = false; report(`${ui("Connected")} · ${chosen.crew} / ${chosen.role}`); size(); settings.open = false; if (keyboard) terminal.focus(); }
    };
    ws.onclose = () => { if (socket !== ws) return; stop(); report(lastError || ui("Disconnected. Reconnect to the same role; it keeps running."), true); again(lastError); };
    ws.onerror = () => { if (socket === ws) report(ui("Connection failed. Check this node’s connection, then reconnect."), true); };
  });
  disconnect.addEventListener("click", () => { stop(); report(ui("Disconnected. The role keeps running.")); });
  byId("refresh").addEventListener("click", loadTargets);
  node.addEventListener("change", () => {
    nodeName = node.value;
    wanted = null;
    save();
    loadTargets();
  });
  target.addEventListener("change", () => {
    stop();
    wanted = selected();
    connect.disabled = !wanted;
    title.textContent = ui("Choose a role");
    save();
    report(wanted ? ui("Ready to connect.") : ui("Choose a role, then connect."));
  });
  const sequences = {"clear-input": "\x05\x15", "restore-input": "\x19", escape: "\x1b", tab: "\t", interrupt: "\x03", up: "\x1b[A", down: "\x1b[B", enter: "\r"};
  document.querySelectorAll("[data-key]").forEach(button => button.addEventListener("click", () => { if (socket?.readyState === WebSocket.OPEN) { showLive(); socket.send(encoder.encode(sequences[button.dataset.key])); } if (keyboard) terminal.focus(); }));
  byId("keyboard").addEventListener("click", () => { finishSpeech(); setKeyboard(!keyboard); });
  mic.addEventListener("click", () => {
    if (recognition) { finishSpeech(); return; }
    if (!window.isSecureContext) { speechReport(ui("Dictation needs HTTPS. Open the private Tailscale HTTPS link."), true); return; }
    if (!Recognition) { speechReport(ui("Dictation is unavailable in this browser. Open this page in Safari, or use Keyboard."), true); return; }
    if (draft.value && draftSession !== currentSession) { speechReport(ui("A draft belongs to another role. Clear it before dictating here."), true); return; }
    setKeyboard(false); draft.readOnly = true; draft.blur();
    clearedDraft = null; draftSession = currentSession; draftLabel = currentLabel; baseDraft = draft.value.trim();
    const active = new Recognition(); recognition = active; listening = true; micState(true); draftState();
    active.lang = language.value; active.continuous = false; active.interimResults = true; active.maxAlternatives = 1;
    active.onstart = () => {
      if (recognition !== active) return;
      listening = true; micState(true); speechReport(ui("Listening… Tap Stop dictation when finished.")); draftState();
    };
    active.onresult = event => {
      if (recognition !== active) return;
      const words = Array.from(event.results, result => result[0].transcript).join(" ");
      draft.value = [baseDraft, words].filter(Boolean).join(" ").slice(0, 16000); draftState();
    };
    active.onerror = event => {
      if (recognition !== active) return;
      const errors = {"not-allowed": ui("Allow microphone and speech recognition in Safari’s website settings, then try again."), "service-not-allowed": ui("Enable Siri or Dictation in iPhone Settings, then try again."), "audio-capture": ui("Microphone unavailable. Check its permission, then try again."), "no-speech": ui("No speech heard. Tap Dictate to try again."), "network": ui("Speech recognition lost its connection. Your draft is kept; try again."), "language-not-supported": ui("This dictation language is unavailable. Choose another in Session.")};
      if (event.error !== "aborted") speechReport(errors[event.error] || ui("Dictation stopped. Your draft is kept; try again."), true);
    };
    active.onend = () => {
      if (recognition !== active) return;
      recognition = null; listening = false; micState(false);
      if (!speechStatus.classList.contains("failed")) speechReport("");
      draftState();
    };
    try { active.start(); } catch (_) { recognition = null; listening = false; micState(false); speechReport(ui("Could not start dictation. Check Safari’s microphone permission and try again."), true); draftState(); }
  });
  byId("edit-draft").addEventListener("click", () => { finishSpeech(); clearedDraft = null; draft.readOnly = false; draft.focus(); draftState(); });
  draft.addEventListener("input", () => { if (!draftSession) { draftSession = currentSession; draftLabel = currentLabel; } draftState(); });
  byId("clear-draft").addEventListener("click", () => {
    finishSpeech(true);
    if (clearedDraft) { draft.value = clearedDraft.text; draftSession = clearedDraft.session; draftLabel = clearedDraft.label; clearedDraft = null; }
    else { clearedDraft = draft.value ? {text: draft.value, session: draftSession, label: draftLabel} : null; draft.value = ""; baseDraft = ""; draftSession = ""; }
    draft.readOnly = true; draft.blur(); speechReport(""); draftState();
  });
  sendDraft.addEventListener("click", () => {
    if (!connected || listening || draftSession !== currentSession || socket?.readyState !== WebSocket.OPEN) return;
    const text = draft.value.replace(/[\x00-\x1f\x7f]/g, " ").replace(/\s+/g, " ").trim(); if (!text) return;
    showLive(); socket.send(encoder.encode(text + "\r")); clearedDraft = null; draft.value = ""; draftSession = ""; draft.readOnly = true; draft.blur(); speechReport(""); draftState();
  });
  document.addEventListener("keydown", event => { if (event.key === "Escape") { settings.open = false; byId("key-menu").open = false; } });
  document.addEventListener("pointerdown", event => { if (!settings.contains(event.target)) settings.open = false; if (!byId("key-menu").contains(event.target)) byId("key-menu").open = false; });
  window.addEventListener("beforeunload", event => { if (draft.value.trim()) { event.preventDefault(); event.returnValue = ""; } });
  function showLive() {
    historyRequest?.abort(); historyRequest = null; historyReady = false;
    historyView.hidden = true; historyToggle.setAttribute("aria-pressed", "false");
  }
  async function showHistory(distance = 120) {
    if (!connected || !liveTarget || !historyView.hidden) return;
    setKeyboard(false); historyView.hidden = false; historyToggle.setAttribute("aria-pressed", "true");
    historyReady = false; historyText.textContent = ui("Loading terminal history…");
    const request = new AbortController(); historyRequest = request;
    const forSession = currentSession;
    try {
      const response = await fetch("/api/terminal/history?" + new URLSearchParams(liveTarget), {signal: request.signal, cache: "no-store"});
      if (!response.ok) throw new Error(await response.text());
      const snapshot = await response.json();
      if (request.signal.aborted || forSession !== currentSession) return;
      historyText.textContent = snapshot.text || ui("No terminal history has been retained yet.");
      historyText.scrollTop = Math.max(0, historyText.scrollHeight - historyText.clientHeight - distance);
      requestAnimationFrame(() => { if (!historyView.hidden && forSession === currentSession) historyReady = true; });
    } catch (error) {
      if (request.signal.aborted) return;
      historyText.textContent = ui("History unavailable: ") + error.message + ui("\n\nReturn to Latest, then try History again.");
    }
  }
  historyToggle.addEventListener("click", () => { historyView.hidden ? showHistory() : showLive(); });
  byId("history-return").addEventListener("click", showLive);
  historyText.addEventListener("scroll", () => { if (historyReady && historyText.scrollHeight - historyText.clientHeight - historyText.scrollTop < 2) showLive(); });
  // tmux redraws an alternate screen. Native xterm scrolling cannot recover the pane's older output.
  // Intercept an upward wheel/downward finger swipe before xterm can translate it into agent keys.
  const screen = byId("terminal");
  screen.addEventListener("wheel", event => {
    if (!connected || !historyView.hidden) return;
    event.preventDefault(); event.stopImmediatePropagation(); if (event.deltaY < 0) showHistory(Math.max(120, Math.abs(event.deltaY)));
  }, {capture: true, passive: false});
  screen.addEventListener("touchstart", event => {
    if (!historyView.hidden || event.touches.length !== 1) { touchY = null; return; }
    touchY = event.touches[0].clientY; touchX = event.touches[0].clientX;
  }, {capture: true, passive: true});
  screen.addEventListener("touchmove", event => {
    if (!historyView.hidden || touchY === null || event.touches.length !== 1) return;
    const dy = event.touches[0].clientY - touchY, dx = event.touches[0].clientX - touchX;
    if (Math.abs(dy) > 12 && Math.abs(dy) > Math.abs(dx)) {
      event.preventDefault(); event.stopImmediatePropagation(); touchY = null; if (dy > 0) showHistory(Math.max(120, dy));
    }
  }, {capture: true, passive: false});
  screen.addEventListener("touchend", () => { touchY = null; }, {capture: true, passive: true});
  window.addEventListener("pagehide", stop);
  loadTargets();
})();
