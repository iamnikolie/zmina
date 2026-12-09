import { useEffect, useState } from "react";

// useMinute is the time now, read again each minute: an age shown on a panel ticks without waiting for the board.
export function useMinute(): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 60000);
    return () => clearInterval(t);
  }, []);
  return now;
}
