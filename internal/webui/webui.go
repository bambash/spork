// Package webui serves the workbench: the single-page app that the web build
// writes into the dist directory and the Go build embeds.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The dist directory always exists because a keep file is committed. A build
// without the web step embeds only that file, and Handler serves a notice.
//
//go:embed all:dist
var embedded embed.FS

const missingBuildPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Spork</title></head>
<body>
<h1>Spork</h1>
<p>This build does not hold the workbench. The daemon and the API work.</p>
<p>To build the workbench, run <code>npm ci</code> and <code>npm run build</code> in the
<code>web</code> folder, then build Spork again.</p>
</body></html>
`

// Handler returns the handler for the embedded workbench.
func Handler() http.Handler {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		// The embed directive guarantees the directory; this cannot happen
		// in a binary that compiled.
		panic("webui: embedded dist directory is missing: " + err.Error())
	}
	return NewHandler(sub)
}

// NewHandler serves a workbench build from fsys. Files under assets/ carry a
// content hash in their names and are cached for a long time. Every other
// path that is not a file gets index.html, so the app's own router can show
// the page.
//
// The handler sets no security header. The API server sets the content
// security policy and the other security headers on every answer, so a file
// of the workbench gets them there. The handler sets only what its files
// need: the content type and the cache policy.
func NewHandler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" && isFile(fsys, name) {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			files.ServeHTTP(w, r)
			return
		}
		// A missing file with an extension is a broken link, not a page.
		if name != "" && name != "index.html" && path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		serveIndex(w, r, fsys)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")

	body, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		body = []byte(missingBuildPage)
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}

// HasBuild reports whether this binary holds a workbench build.
func HasBuild() bool {
	_, err := fs.Stat(embedded, "dist/index.html")
	return err == nil
}
