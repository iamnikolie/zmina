import css from "./Mark.module.css";

// Mark is a status mark, as trackers draw one: a ring for queued, half filled at work, filled amber when it waits on
// the owner, a speech mark for a talk, filled grey when done.
export type MarkKind = "you" | "work" | "queue" | "done" | "talk";

export function Mark({ kind, className }: { kind: MarkKind; className?: string }) {
  return <span className={`${css.st} ${css[kind]} ${className || ""}`} aria-hidden="true" />;
}
