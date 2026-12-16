package cockpit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// uiViteOwns reports a request for the board page's own files, which the Vite dev server serves while it runs: the
// page, its sources, the modules it loads and the socket its hot reload talks on (at the page's own path).
func uiViteOwns(r *http.Request) bool {
	p := r.URL.Path

	return p == "/" || p == "/index.html" || strings.HasPrefix(p, "/@") || strings.HasPrefix(p, "/src/") ||
		strings.HasPrefix(p, "/node_modules/")
}

// uiViteTarget checks the --vite address: plain http on a loopback host, since the page's own files come from there
// and nothing of the cockpit's sign-in may leave the machine.
func uiViteTarget(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" || !isLoopback(u.Hostname()) {
		return nil, fmt.Errorf("--vite %s: give the Vite dev server as http://127.0.0.1:<port>", raw)
	}

	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// uiVite serves the board page from the Vite dev server at target (cd web && npm run dev), so a change to the page
// shows in the open page at once, and every other file from files. Requests reach it past the sign-in like any other;
// it passes on no cookie. While Vite is not running the page built into zmina is served instead.
func uiVite(target *url.URL, files http.Handler) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = target.Host
			r.Out.Header.Del("Cookie")
			r.Out.Header.Del("Authorization")
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			if policy, ok := r.Context().Value(uiVitePolicyKey{}).(string); ok {
				w.Header().Set("Content-Security-Policy", policy)
			}

			files.ServeHTTP(w, r)
		},
		ModifyResponse: uiViteAllowPreamble,
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if uiViteOwns(r) {
			w.Header().Set("Cache-Control", "no-store")
			// The page's policy moves onto Vite's answer, where the page's own inline scripts are added to it by hash.
			policy := w.Header().Get("Content-Security-Policy")
			w.Header().Del("Content-Security-Policy")
			proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), uiVitePolicyKey{}, policy)))

			return
		}

		files.ServeHTTP(w, r)
	})
}

type uiVitePolicyKey struct{}

// uiViteInline is an inline script of a page Vite serves: its hot-reload preamble.
var uiViteInline = regexp.MustCompile(`(?s)<script type="module">(.*?)</script>`)

// uiViteAllowPreamble puts the cockpit's content policy on Vite's answer. On the page it lets exactly the inline
// scripts Vite wrote run, each by its hash, and nothing else inline: the policy stays as strict as the built page's.
func uiViteAllowPreamble(resp *http.Response) error {
	policy, _ := resp.Request.Context().Value(uiVitePolicyKey{}).(string)
	if policy == "" {
		return nil
	}

	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		resp.Header.Set("Content-Security-Policy", policy)

		return nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	if err != nil {
		return err
	}

	allow := []string{"'self'"}

	for _, m := range uiViteInline.FindAllSubmatch(body, -1) {
		sum := sha256.Sum256(m[1])
		allow = append(allow, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}

	resp.Header.Set("Content-Security-Policy", policy+"; script-src "+strings.Join(allow, " "))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.Body = io.NopCloser(bytes.NewReader(body))

	return nil
}
