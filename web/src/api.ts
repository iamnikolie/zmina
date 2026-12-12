// The page's calls. Every path is relative: the cockpit may be served under a prefix. A call that changes something
// carries X-Zmina, which a page of another site cannot send without asking first.

export async function get<T>(path: string, query?: Record<string, string>): Promise<T> {
  const r = await fetch(path + (query ? "?" + new URLSearchParams(query) : ""), { cache: "no-store" });
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json() as Promise<T>;
}

export async function post<T>(path: string, body: unknown, signal?: AbortSignal): Promise<T> {
  const r = await fetch(path, {
    method: "POST",
    signal,
    headers: { "Content-Type": "application/json", "X-Zmina": "1" },
    body: JSON.stringify(body),
  });
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json() as Promise<T>;
}

export const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));
