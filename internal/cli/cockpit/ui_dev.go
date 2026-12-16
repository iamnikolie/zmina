package cockpit

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

// uiDevAddr is where zmina ui --dev listens by default: beside the cockpit, not on its port.
const uiDevAddr = "127.0.0.1:7518"

// uiDevPoll is how often zmina ui --dev looks at the page's files.
var uiDevPoll = 250 * time.Millisecond

// uiDevScript is put into every page zmina ui --dev serves: a changed style sheet is swapped in place, any other
// changed file the page uses reloads it, and a server that came back as another run reloads it too.
const uiDevScript = `(() => {
  let boot = "";
  const es = new EventSource("api/dev");
  es.addEventListener("boot", (e) => {
    if (boot && e.data !== boot) location.reload();
    boot = e.data;
  });
  const ends = (url, file) => new URL(url, location.href).pathname.endsWith("/" + file);
  es.addEventListener("change", (e) => {
    const file = e.data;
    if (file.endsWith(".css")) {
      for (const l of document.querySelectorAll('link[rel="stylesheet"]')) {
        if (!ends(l.href, file)) continue;
        const u = new URL(l.href);
        u.searchParams.set("dev", Date.now());
        l.href = u.href;
      }
      return;
    }
    if (file.endsWith(".js") && ![...document.scripts].some((s) => s.src && ends(s.src, file))) return;
    if (file.endsWith(".html") && !ends(location.pathname === "/" ? "/index.html" : location.href, file)) return;
    location.reload();
  });
})();
`

// uiDevStamps is each file under dir with its size and change time.
func uiDevStamps(dir fs.FS) map[string]string {
	out := map[string]string{}

	_ = fs.WalkDir(dir, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // a file that went away mid-walk is simply not there
		}

		if info, err := d.Info(); err == nil {
			out[p] = fmt.Sprint(info.Size(), info.ModTime().UnixNano())
		}

		return nil
	})

	return out
}

// uiDevChanged is the files added or changed from was to now, sorted.
func uiDevChanged(was, now map[string]string) []string {
	var out []string

	for p, s := range now {
		if was[p] != s {
			out = append(out, p)
		}
	}

	sort.Strings(out)

	return out
}

// uiDevRoutes serves the page's files from dir, each page with the reload script, and the stream that tells an open
// page what changed.
func uiDevRoutes(mux *http.ServeMux, dir string) {
	files := os.DirFS(dir)
	boot := fmt.Sprint(time.Now().UnixNano())
	serve := http.FileServerFS(files)

	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}

		if !strings.HasSuffix(name, ".html") {
			serve.ServeHTTP(w, r)

			return
		}

		page, err := fs.ReadFile(files, name)
		if err != nil {
			serve.ServeHTTP(w, r)

			return
		}

		tag := []byte(`<script src="dev.js"></script>`)
		if i := bytes.LastIndex(page, []byte("</body>")); i >= 0 {
			page = append(page[:i:i], append(tag, page[i:]...)...)
		} else {
			page = append(page, tag...)
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	}))

	mux.HandleFunc("GET /dev.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, uiDevScript)
	})

	mux.HandleFunc("GET /api/dev", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)

			return
		}

		// Once the browser sees boot, every subsequent edit must count as a change.
		was := uiDevStamps(files)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		// A server that restarts is back within a second or two: try again soon.
		fmt.Fprintf(w, "retry: 300\nevent: boot\ndata: %s\n\n", boot)
		flusher.Flush()

		poll, ping := time.NewTicker(uiDevPoll), time.NewTicker(uiPing)

		defer poll.Stop()
		defer ping.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-poll.C:
				now := uiDevStamps(files)
				changed := uiDevChanged(was, now)
				for _, p := range changed {
					fmt.Fprintf(w, "event: change\ndata: %s\n\n", p)
				}

				was = now

				if len(changed) > 0 {
					flusher.Flush()
				}
			case <-ping.C:
				fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	})
}
