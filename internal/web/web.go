// Package web serves the embedded single-page frontend. The dist/ tree holds
// plain ES modules (no build step), so the binary stays self-contained: only
// {{V}} in index.html is substituted at request time to version the assets.
package web

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"kanjia/internal/version"
)

//go:embed dist
var distFS embed.FS

//go:embed dist/share.html
var shareHTML []byte

// SharePage returns the standalone viewer page with asset versioning applied.
// The page is public by design: the token in the URL is the credential, and it
// is read client-side from location.pathname.
func SharePage() ([]byte, error) {
	if len(shareHTML) == 0 {
		return nil, fs.ErrNotExist
	}
	return []byte(strings.ReplaceAll(string(shareHTML), "{{V}}", assetTag())), nil
}

var (
	indexOnce sync.Once
	indexHTML []byte
	indexErr  error
)

// Handler returns an http.Handler that serves dist/ with an SPA fallback.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "." || p == "" {
			serveIndex(w)
			return
		}
		if st, err := fs.Stat(sub, p); err == nil && !st.IsDir() {
			if ct := mime.TypeByExtension(path.Ext(p)); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			if strings.HasPrefix(p, "assets/") {
				// ES module imports inside the bundle are written as "./router.js"
				// with no version query, so a year-long immutable cache would pin a
				// stale module forever after an upgrade. Only a real release tag may
				// use the immutable policy; development builds always revalidate.
				if r.URL.Query().Get("v") != "" && !devBuild() {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
			}
			if strings.HasSuffix(p, ".js") && strings.HasPrefix(p, "assets/") {
				// Stamp every relative import with the current asset tag. A browser
				// that cached an old module under the bare "./router.js" URL (from a
				// build that served immutable assets) would otherwise keep running
				// it forever; the versioned URL is always a fresh cache entry.
				if body, err := fs.ReadFile(sub, p); err == nil {
					w.Write(versionImports(body, assetTag()))
					return
				}
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		serveIndex(w)
	})
}

func serveIndex(w http.ResponseWriter) {
	indexOnce.Do(func() {
		b, err := fs.ReadFile(distFS, "dist/index.html")
		if err != nil {
			indexErr = err
			return
		}
		indexHTML = []byte(strings.ReplaceAll(string(b), "{{V}}", assetTag()))
	})
	if indexErr != nil {
		http.Error(w, "frontend not built", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(indexHTML)
}

var (
	tagOnce sync.Once
	tagVal  string
)

// versionImports appends ?v=<tag> to every relative module specifier so the
// browser treats each build as a new resource.
func versionImports(src []byte, tag string) []byte {
	if tag == "" {
		return src
	}
	s := string(src)
	var out strings.Builder
	out.Grow(len(s) + 128)
	i := 0
	for i < len(s) {
		j := strings.Index(s[i:], "from")
		k := strings.Index(s[i:], "import(")
		pick, kw := j, "from"
		if pick < 0 || (k >= 0 && k < pick) {
			pick, kw = k, "import("
		}
		if pick < 0 {
			out.WriteString(s[i:])
			break
		}
		start := i + pick
		out.WriteString(s[i:start])
		out.WriteString(kw)
		i = start + len(kw)
		// Skip whitespace and an optional parenthesis up to the opening quote.
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '(' || s[i] == '\n' || s[i] == '\r') {
			out.WriteByte(s[i])
			i++
		}
		if i >= len(s) || (s[i] != '"' && s[i] != '\'') {
			continue
		}
		quote := s[i]
		end := strings.IndexByte(s[i+1:], quote)
		if end < 0 {
			continue
		}
		spec := s[i+1 : i+1+end]
		out.WriteByte(quote)
		out.WriteString(spec)
		if (strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")) && !strings.Contains(spec, "?") {
			out.WriteString("?v=" + tag)
		}
		out.WriteByte(quote)
		i = i + 1 + end + 1
	}
	return []byte(out.String())
}

// devBuild reports whether this binary carries a real release tag. Development
// builds must never hand out immutable assets: the ES modules import each other
// without a version query, so one year-long cache pin survives every upgrade.
func devBuild() bool {
	return assetTag()[0:3] == "dev"
}

// assetTag is the string substituted for {{V}}. Development builds derive it
// from the process start time so every restart invalidates the browser cache.
func assetTag() string {
	tagOnce.Do(func() {
		tagVal = version.Version
		if tagVal == "" || tagVal == "dev" {
			tagVal = "dev" + strconv.FormatInt(time.Now().Unix(), 36)
		}
	})
	return tagVal
}
