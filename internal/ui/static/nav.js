"use strict";
// The top bar's Settings link says the language work is explained in, so the choice is in sight on every page.
fetch("api/settings", { cache: "no-store" }).then((r) => r.json()).then((s) => {
  const b = document.getElementById("lang-now");
  if (b) b.textContent = (s.lang || "auto").toUpperCase();
}).catch(() => {});
