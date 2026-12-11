package acceptance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type VisitResult struct {
	Path    string `json:"path"`
	Status  int    `json:"status"`
	Digest  string `json:"sha256"`
	Bytes   int    `json:"bytes"`
	Matched bool   `json:"matched"`
}

func visitPath(s string) bool {
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.ContainsAny(s, "\\#") {
		return false
	}
	u, err := url.ParseRequestURI(s)
	return err == nil && u.Host == "" && !u.IsAbs() && !strings.Contains(u.Path, "..")
}

// journeys is called only by an explicit owner command. It accepts a numeric
// loopback server and a high port only. No shell, external hosts, redirects,
// proxies, inherited credentials or browser profile participate.
func journeys(ctx context.Context, p Plan, s Snapshot, origin string) (map[string][]VisitResult, error) {
	if len(p.Journeys) == 0 {
		if origin != "" {
			return nil, errors.New("omit --origin when there are no journeys")
		}
		return nil, nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Host == "" || origin != "http://"+u.Host {
		return nil, errors.New("journeys require --origin http://127.0.0.1:<port> for a dedicated local fixture")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1024 || port > 65535 {
		return nil, errors.New("use a local port in 1024..65535")
	}
	if len(s.Files[p.Artifact]) == 0 {
		return nil, errors.New("journeys need a nonempty identity artifact in the stage")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tr := &http.Transport{DisableCompression: true, MaxResponseHeaderBytes: 64 << 10, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != u.Host {
			return nil, errors.New("fixture address changed")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp4", u.Host)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(v Visit) (VisitResult, error) {
		if !visitPath(v.Path) {
			return VisitResult{}, errors.New("invalid fixture path")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+v.Path, nil)
		if err != nil {
			return VisitResult{}, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return VisitResult{}, err
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		if err != nil {
			return VisitResult{}, err
		}
		if len(b) > maxBytes {
			return VisitResult{}, errors.New("fixture response exceeds 8 MiB")
		}
		return VisitResult{Path: v.Path, Status: resp.StatusCode, Digest: Hash(b), Bytes: len(b), Matched: resp.StatusCode == v.Status && bytes.Contains(b, []byte(v.Contains))}, nil
	}
	identity, err := get(Visit{Path: (&url.URL{Path: "/" + p.Artifact}).EscapedPath(), Status: 200})
	if err != nil {
		return nil, err
	}
	if !identity.Matched || identity.Digest != s.Manifest[p.Artifact] {
		return nil, fmt.Errorf("fixture does not serve the staged %s", p.Artifact)
	}
	out := map[string][]VisitResult{}
	for _, j := range p.Journeys {
		client.Jar, _ = cookiejar.New(nil)
		for _, v := range j.Steps {
			got, err := get(v)
			if err != nil {
				return nil, fmt.Errorf("journey %s: %w", j.ID, err)
			}
			out[j.ID] = append(out[j.ID], got)
		}
	}
	return out, nil
}
