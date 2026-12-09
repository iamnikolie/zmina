// Row is one line of a panel: a short name on the left, its text on the right; nothing when there is no text.
import css from "./Drawer.module.css";

export function Row({ name, text, className }: { name: string; text?: string; className?: string }) {
  if (!text) return null;
  return (
    <div className={`${css.row} ${className || ""}`}>
      <span className={css.k}>{name}</span>
      <p className={css.v}>{text}</p>
    </div>
  );
}
