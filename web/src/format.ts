// How times, sums and titles read on the board.
import type { SeatState } from "./types";

export function ago(t: string | number, now: number): string {
  const s = Math.max(0, Math.round((now - new Date(t).getTime()) / 1000));
  if (s < 60) return s + "s";
  if (s < 3600) return Math.round(s / 60) + "m";
  if (s < 86400) return Math.round(s / 3600) + "h";
  return Math.round(s / 86400) + "d";
}

// clock is a time of today as the owner reads it: 14:02.
export const clock = (t: string) =>
  new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

// when is a time as the owner reads it: today's as 14:02, another day's as 3 Dec 14:02.
export function when(t: string): string {
  const d = new Date(t);
  if (d.toDateString() === new Date().toDateString()) return clock(t);
  return d.toLocaleDateString([], { day: "numeric", month: "short" }) + " " + clock(t);
}

export function took(sec: number): string {
  if (sec < 60) return sec + "s";
  if (sec < 3600) return Math.round(sec / 60) + "m";
  if (sec < 86400) return (sec / 3600).toFixed(sec < 36000 ? 1 : 0).replace(/\.0$/, "") + "h";
  return (sec / 86400).toFixed(1).replace(/\.0$/, "") + "d";
}

export const money = (v: number) => "$" + (v >= 100 ? Math.round(v) : v.toFixed(2));

// subject is a review task's subject: "Review of T-12: …" reads "review: …".
export const subject = (t?: string) => (t || "").replace(/^Review of T-\d+:\s*/, "review: ");

// place is a node's machine: "imn-mac" is "imn".
export const place = (node?: string) => (node || "").split("-")[0];

// who is where a talk's line came from: the owner reads it as "you".
export const who = (from?: string) => (from === "owner" ? "you" : from || "");

// crewLine is a card's organization and, when it says more, its crew.
export const crewLine = (org?: string, crew?: string) =>
  [org, crew !== org && crew !== "default" ? crew : ""].filter(Boolean).join(" · ");

// STALE is how long an ask may wait before its age is marked.
export const STALE = 3 * 86400 * 1000;

// STATE_WORDS are what a role is doing, as the page says it.
export const STATE_WORDS: Record<SeatState, string> = { work: "at work", you: "waits on you", idle: "idle", off: "off" };

// Short previews only. The reader and the task panel keep the original text.
export function headline(title: string): string {
  const first = subject(title).trim().split("\n")[0].replace(/^waiting on you:\s*/i, "");
  const line = first.replace(/^[A-Z]{1,2}-\d+:?\s+/, "").replace(/\s+(?:@ |commit )?[0-9a-f]{8,40}\b.*$/i, "").trim() || first;
  if (line.length <= 94) return line;
  return line.slice(0, 94).replace(/\s+\S*$/, "") + "…";
}
