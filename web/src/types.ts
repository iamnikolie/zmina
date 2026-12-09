// The shapes zmina ui sends the board page (cmd/ui_board.go, ui_today.go, ui_work.go).

export type ColumnKey = "you" | "work" | "queue" | "done";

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
  now?: string;
  done?: number;
  of?: number;
  asked?: string;
  since?: string;
}

export interface BoardState {
  version: string;
  now: string;
  self?: string;
  orgs: string[];
  cards: Card[];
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
    closed?: { state: string; at: string; note?: string } | null;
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

export interface TodayRole {
  key: string;
  role: string;
  crew: string;
  org?: string;
  done: number;
  busy?: boolean;
}

export interface TodayLine {
  role: string;
  text: string;
  at: string;
}

export interface TodayProject {
  key: string;
  name: string;
  crew: string;
  org?: string;
  last: TodayLine;
  marks: string[];
  roles: string[];
  done: number;
  out: { kind: string; text: string }[];
  outs: number;
  items: TodayLine[];
  at: string;
}

export interface Today {
  now: string;
  roles: TodayRole[];
  projects: TodayProject[];
  more?: number;
}
