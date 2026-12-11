// The shapes zmina ui sends the board page (cmd/ui_board.go, ui_work.go).

export type ColumnKey = "you" | "work" | "queue" | "done" | "result";

// Card is one piece of work on the board: a work, a task of no work, a talk (a role at work on a line about no task) or
// an ask no task carries.
export interface Card {
  key: string;
  at: string; // the crew's key on this page, which the card's details are asked by
  kind: "work" | "task" | "talk" | "ask";
  column: ColumnKey;
  id?: string;
  title: string;
  org?: string;
  crew: string;
  node?: string;
  role?: string;
  from?: string;
  on?: string;
  project?: string;
  decide?: boolean;
  need_kind?: string;
  need_id?: string;
  need_at?: string;
  impact?: { score: number; revision: string; reasons: string[]; affected?: string[]; until?: string };
  result_of?: string;
  now?: string;
  done?: number;
  of?: number;
  asked?: string;
  since?: string;
  // roles are the roles at work on it now (a work's: on any of its steps or its parts' steps).
  roles?: string[];
  // waits is why a queued card waits: later, owner, outside, date, work, pace, role, turn.
  waits?: string;
  // asks is a role of the card stopped at a question on its own screen: the card stands at work, marked.
  asks?: Asking;
}

// Asking is a question on a role's screen (cmd board.Asking): where its talk is, the question and its choices as the
// screen shows them, the dialog's id a choice is pressed by. kind: question, permission, or empty when not said.
export interface Asking {
  role: string;
  node?: string;
  crew: string;
  kind?: string;
  question?: string;
  options?: string[];
  id?: string;
  subject?: string;
  multi?: boolean;
  since?: string;
}

// ChatQuestion is the AskUserQuestion a role put on its screen, whole, as the chat page reads it (chat.Question).
export interface ChatQuestion {
  id: string;
  items: { question: string; header?: string; multi_select?: boolean; options: { label: string; description?: string }[] }[];
}

// Busy is one role at work now; card is the board card that holds what it is on.
export interface Busy {
  at: string; // the crew's key, as a card's
  face?: number; // the role's face, 1..24
  org?: string;
  crew: string;
  node?: string;
  role: string;
  id?: string;
  title: string;
  card?: string;
  since?: string;
}

// SeatState is what a role is doing: at work, waiting on the owner's screen, up with nothing to do, or down.
export type SeatState = "work" | "you" | "idle" | "off";

// Seat is one role of one crew shown as a person: the face the cockpit gave it once and keeps.
export interface Seat {
  at: string;
  org?: string;
  crew: string;
  role: string;
  state: SeatState;
  face?: number;
  since?: string;
  // The role's own row only (not a copy's, dev#2): how many seats it has, itself counted; the seat one more session
  // starts, empty when none can, with the reason.
  instances?: number;
  next_copy?: string;
  can_up?: string;
}

export interface BoardState {
  version: string;
  now: string;
  self?: string;
  orgs: string[];
  cards: Card[];
  busy?: Busy[];
  seats?: Seat[];
}

// Plain is a record said for the owner (zmina plain): made by a small model once for each version of the record, in his
// language, with no ids or paths. Which fields are set depends on the record.
export interface Plain {
  lang?: string;
  gets?: string;
  checks?: { ears: string; how?: string; plain: string }[];
  unclear?: string;
  now?: string;
  did?: string;
  met?: number[];
  question?: string;
  options?: string[];
  rec?: string;
}

export interface Need {
  id: string;
  quiet?: boolean;
  kind?: string; // decision, check (a look), …
  title?: string;
  text: string;
  note?: string;
  rec?: string;
  reason?: string;
  options?: string[];
  plain?: Plain;
}

export interface CardInfo {
  kind: string;
  id?: string;
  title?: string;
  asked?: string;
  note?: string;
  url?: string;
  needs?: Need | null;
  talk?: { node?: string; crew: string; role: string } | null;
}

export interface WorkStatus {
  state: string;
  now: string;
  waits_on?: string;
  waits_what?: string;
  steps: number;
  steps_done: number;
  parts: number;
  parts_done: number;
}

export interface Part {
  id: string;
  title: string;
  crew?: string;
  here?: boolean;
  status: WorkStatus;
  totals?: { cost?: number };
  parts?: Part[];
  gets?: string;
  now_plain?: string;
}

export interface Step {
  kind: string;
  state: string;
  verdict?: string;
  start: string;
  end?: string;
  role: string;
  took: number;
  cost?: number;
  title: string;
  handoff?: Record<string, string>;
  keys?: string[];
  note?: string;
  plain?: Plain;
}

export interface Totals {
  steps: number;
  took: number;
  cost?: number;
}

export interface WorkPage {
  crew: string;
  work: {
    title: string;
    why?: string;
    done_when?: string;
    created?: string;
    delivery?: "auto" | "merge" | "artifact" | "out";
    closed?: {
      state: string;
      at: string;
      note?: string;
      proof?: { task: string; revision?: string; head?: string; into?: string; commit?: string; review_of?: string; verdict?: string }[];
    } | null;
    out?: { at: string; what: string; to: string; answer?: string }[];
    // trees are its steps' branches and what its close as done did with each: went, or stayed and why.
    trees?: { task: string; branch: string; state: "went" | "stayed"; why?: string }[];
  };
  status: WorkStatus;
  needs: Need[];
  parts: Part[];
  steps: Step[];
  totals: Totals;
  own: Totals;
  plain?: Plain;
  met: number[];
  links: string[];
}

// A run of one seat's replies on one task today (task is "untasked" when it had none).
export interface Span {
  from: string;
  to: string;
  task: string;
  cost: number;
  turns: number;
}

// What the People view knows of one seat beyond the board (api/people).
export interface Person {
  today: number;
  days: number[]; // the last seven days, the oldest first
  active: number; // minutes at work today
  turns: number;
  model?: string;
  lane: Span[];
  tasks: Record<string, number>; // what each task cost it this week
}

export interface Finished {
  at: string;
  id: string;
  title: string;
  role: string;
  closed: string;
  cost: number;
}

export interface PeopleState {
  at: string;
  ready: boolean;
  seats: Record<string, Person> | null;
  done: Finished[] | null;
}

// The page's cost (api/cost): every crew's spend, peers' included, keyed as the board keys crews.
export interface CostState {
  ready: boolean;
  crews: Record<string, { today: number; week: number }> | null;
  roles: Record<string, number> | null;
}

// A task as api/task tells it: the task, its result, its history and its cost line.
export interface TaskStory {
  task: { id: string; role: string; title?: string; asked: string; created?: string; note?: string; url?: string; state: string; closed?: { note?: string; at: string } | null };
  result?: { values: Record<string, string> } | null;
  log: { ts: string; role?: string; by?: string; event: string; detail?: string }[] | null;
  cost?: string;
}
