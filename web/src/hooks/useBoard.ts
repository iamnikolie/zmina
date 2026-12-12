import { useEffect, useRef, useState } from "react";
import type { BoardState } from "../types";

export interface Live {
  board: BoardState | null;
  lost: boolean;
  // newer is set when the server now runs another version than the page was loaded from.
  newer: boolean;
}

// useBoard follows the board's stream: a whole board every time anything in any crew moves.
export function useBoard(): Live {
  const [live, setLive] = useState<Live>({ board: null, lost: false, newer: false });
  const built = useRef("");
  useEffect(() => {
    const es = new EventSource("api/board/stream");
    es.addEventListener("state", (e) => {
      let board: BoardState;
      try {
        board = JSON.parse((e as MessageEvent<string>).data);
        if (!board || !Array.isArray(board.cards)) throw new Error();
      } catch {
        setLive(l => ({ ...l, lost: true }));
        return;
      }
      if (!built.current) built.current = board.version || "";
      const newer = !!board.version && board.version !== built.current;
      if (newer && document.hidden) location.reload();
      setLive({ board, lost: false, newer });
    });
    es.onerror = () => setLive((l) => ({ ...l, lost: true }));
    return () => es.close();
  }, []);
  return live;
}
