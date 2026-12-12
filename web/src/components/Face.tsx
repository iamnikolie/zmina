import { tr } from "../i18n";
// A role as a person: one of the 24 drawn faces in a disc, the ring around it saying what the role is doing. The faces
// are bundled with the page and drawn from one sprite (FaceSprite, once in the page); they take the disc's colours.
import { createContext, useContext } from "react";
import type { Seat, SeatState } from "../types";
import css from "./Face.module.css";

const FILES = import.meta.glob("../assets/faces/face-*.svg", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const FACES = Object.keys(FILES).length;

// Every face as a <g id="face-N">, its drawing taken from inside the file's own <svg>.
const SPRITE =
  "<defs>" +
  Object.entries(FILES)
    .map(([path, raw]) => {
      const n = Number(/face-(\d+)\.svg$/.exec(path)?.[1]);
      return `<g id="face-${n}">${raw.replace(/^[\s\S]*?<svg[^>]*>/, "").replace(/<\/svg>\s*$/, "")}</g>`;
    })
    .join("") +
  "</defs>";

export function FaceSprite() {
  return <svg width="0" height="0" aria-hidden="true" style={{ position: "absolute" }} dangerouslySetInnerHTML={{ __html: SPRITE }} />;
}

// A seat is named by its crew and role: `${at}/${role}`, a role with its copy suffix (dev#2) a seat of its own.
export const seatKey = (at: string, role: string) => at + "/" + role;

// Seats are the board's seats by seatKey, which a card's roles are looked up in.
export const SeatsContext = createContext<Map<string, Seat>>(new Map());
export const useSeat = (at: string, role?: string): Seat | undefined => useContext(SeatsContext).get(seatKey(at, role || ""));

// PersonContext opens People at a seat (dev#3) or a role's family (dev*): any face on the board that knows its crew opens it.
export const PersonContext = createContext<((at: string, seat: string) => void) | null>(null);

interface Props {
  seat?: Pick<Seat, "role" | "face"> & { at?: string };
  // family: the face stands for every copy of its role (the deck), and opens the family's page.
  family?: boolean;
  // still: the face opens nothing itself, the thing around it does.
  still?: boolean;
  size: number;
  state?: SeatState;
  // breath: the ring at work breathes, which only the busy strip does.
  breath?: boolean;
}

// copyOf is a seat's copy number: 2 for dev#2, 0 for the role itself.
const copyOf = (role?: string) => Number(/#(\d+)$/.exec(role || "")?.[1] || 0);

// Face is one role's disc. The gap between disc and ring is the colour of what it sits on (--gap, the page's by default).
// A copy of a role (dev#2) is the same person: it wears the role's face, and a disc of 20 px or more shows its number.
export function Face(p: Props) {
  const open = useContext(PersonContext);
  const copy = copyOf(p.seat?.role);
  const face =
    !copy || p.size < 20 ? (
      <Disc {...p} />
    ) : (
      <span className={css.copy} style={{ width: p.size, height: p.size }}>
        <Disc {...p} />
        <b className={p.size >= 40 ? css.big : ""}>{copy}</b>
      </span>
    );
  const at = p.seat?.at;
  if (!open || !at || p.still || !p.seat?.role) return face;
  const seat = p.family ? p.seat.role.replace(/#\d+$/, "") + "*" : p.seat.role;
  const go = (e: { stopPropagation: () => void; preventDefault: () => void }) => {
    e.stopPropagation();
    e.preventDefault();
    open(at, seat);
  };
  return (
    <span
      className={css.link}
      role="link"
      tabIndex={0}
      title={tr("Open") + " " + (p.family ? seat.slice(0, -1) + " " + tr("family") : seat)}
      onClick={go}
      onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && go(e)}
    >
      {face}
    </span>
  );
}

function Disc({ seat, size, state, breath }: Props) {
  const face = seat?.face ? ((seat.face - 1) % FACES) + 1 : 0;
  const cls = [css.face, state ? css[state] : "", size <= 20 ? css.small : "", breath && state === "work" ? css.breath : "", face ? "" : css.letter].join(" ");
  return (
    <span className={cls} style={{ width: size, height: size, fontSize: size * 0.45 }} aria-hidden="true">
      {face ? (
        <svg viewBox="48 24 400 400">
          <use href={"#face-" + face} />
        </svg>
      ) : (
        (seat?.role || "?").charAt(0).toUpperCase()
      )}
    </span>
  );
}
