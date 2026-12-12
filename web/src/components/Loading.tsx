import { tr } from "../i18n";
// Loading stands where a page or card is being read: the shape of what comes (a label and lines of text, in a few
// sections) with a light passing over it. It shows only after a moment, so a quick read does not flicker.
import css from "./Loading.module.css";

const SHAPES: Record<"page" | "card", number[][]> = {
  page: [
    [38, 92, 70],
    [30, 84, 88, 56],
    [34, 76, 62],
  ],
  card: [[88, 64], [40]],
};

export function Loading({ shape = "page" }: { shape?: "page" | "card" }) {
  return (
    <div className={css.load} role="status" aria-label={tr("Reading")}>
      {SHAPES[shape].map((lines, i) => (
        <div key={i} className={css.sec}>
          {lines.map((w, k) => (
            <span key={k} className={k === 0 && shape === "page" ? css.label : css.line} style={{ width: w + "%" }} />
          ))}
        </div>
      ))}
    </div>
  );
}
