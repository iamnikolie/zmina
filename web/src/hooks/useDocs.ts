import { useEffect, useState } from "react";
import { get } from "../api";

// DocInfo is one document of this machine's crews (GET api/docs): whose it is, its latest revision, whether he read it.
export interface DocInfo {
  crew: string;
  say: string; // the crew as a command line names it: zmina <say> doc show <name>
  org?: string;
  name: string;
  title: string;
  n: number;
  by?: string;
  at: string;
  seen?: number;
  unread?: boolean;
}

// useDocs reads the documents, more often while the Docs view is open.
export function useDocs(open: boolean): DocInfo[] | null {
  const [docs, setDocs] = useState<DocInfo[] | null>(null);
  useEffect(() => {
    let gone = false;
    const read = () => get<DocInfo[]>("api/docs").then((d) => !gone && setDocs(d), () => {});
    read();
    const t = window.setInterval(read, open ? 15_000 : 60_000);
    return () => {
      gone = true;
      clearInterval(t);
    };
  }, [open]);
  return docs;
}

export const docKey = (d: { crew: string; name: string }) => d.crew + "/" + d.name;

// docRef is how a document is named to the session: [doc plan · default] «its title».
export const docRef = (d: { crew: string; say: string; name: string; title: string }) =>
  "[doc " + d.name + " · " + (d.say || d.crew) + "] «" + d.title.replace(/\s+/g, " ").trim() + "» ";
