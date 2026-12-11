import { useEffect, useState } from "react";
import { NARROW } from "../layout";

// Remember a deliberate choice on the desktop only. A narrow session covers
// the whole view and should never obscure the board on entry.
function stored(key: string) {
  try { return localStorage.getItem(key); } catch { return null; }
}
function remember(key: string, value: string) {
  try { localStorage.setItem(key, value); } catch { /* session only */ }
}

export function useSessionPane(width: number) {
  const narrow = width <= NARROW;
  const [phone, setPhone] = useState(false);
  const [desktop, setDesktop] = useState(() => stored("zmina.session.open"));
  const [size, setSize] = useState(() => Number(stored("zmina.session.width")) || 0);
  useEffect(() => { setPhone(false); }, [narrow]);
  const open = narrow ? phone : desktop === null ? width >= 1440 : desktop === "true";
  const setOpen = (value: boolean) => {
    if (narrow) return setPhone(value);
    setDesktop(String(value));
    remember("zmina.session.open", String(value));
  };
  const resize = (px: number, save: boolean) => {
    const next = px ? Math.max(340, Math.min(width - 480, Math.round(px))) : 0;
    setSize(next);
    if (save) remember("zmina.session.width", String(next));
  };
  return { open, setOpen, size, resize };
}
