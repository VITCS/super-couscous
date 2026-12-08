// Package webui serves the Next.js static export embedded into the server
// binary, so BugSentry ships as one program serving both the app and /api.
//
// scripts/build.sh exports the web app (BUGSENTRY_EMBED=1 next build) into
// web/.next-embed and copies it to internal/webui/dist before `go build`. Without
// that step dist only holds .gitkeep and Available reports false (API-only).
package webui

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

var site fs.FS

func init() {
	site, _ = fs.Sub(embedded, "dist")
}

// Available reports whether a web build was embedded.
func Available() bool {
	_, err := fs.Stat(site, "index.html")
	return err == nil
}

// Older links used path segments (/invite/<token>); pages now use query strings.
var legacy = []struct {
	re     *regexp.Regexp
	target string
}{
	{regexp.MustCompile(`^/invite/([0-9a-f]{16,128})$`), "/invite?token="},
	{regexp.MustCompile(`^/verify-email/([0-9a-f]{16,128})$`), "/verify-email?token="},
	{regexp.MustCompile(`^/reset-password/([0-9a-f]{16,128})$`), "/reset-password?token="},
	{regexp.MustCompile(`^/projects/(prj_[0-9a-f]{8,64})$`), "/project?id="},
}

// Handler serves the embedded site. Lookups try the exact file, then
// "<path>.html", then "<path>/index.html", like a static host would.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := path.Clean("/" + r.URL.Path)
		for _, l := range legacy {
			if m := l.re.FindStringSubmatch(p); m != nil {
				http.Redirect(w, r, l.target+m[1], http.StatusMovedPermanently)
				return
			}
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")

		name := strings.TrimPrefix(p, "/")
		candidates := []string{name, name + ".html", path.Join(name, "index.html")}
		if name == "" {
			candidates = []string{"index.html"}
		}
		for _, c := range candidates {
			if serveFile(w, r, c, http.StatusOK) {
				return
			}
		}
		if !serveFile(w, r, "404.html", http.StatusNotFound) {
			http.NotFound(w, r)
		}
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, name string, status int) bool {
	st, err := fs.Stat(site, name)
	if err != nil || st.IsDir() {
		return false
	}
	data, err := fs.ReadFile(site, name)
	if err != nil {
		return false
	}
	ext := path.Ext(name)
	ctype := mime.TypeByExtension(ext)
	switch ext {
	case ".txt": // React Server Component payloads
		ctype = "text/x-component"
	case ".woff2": // self-hosted fonts (next/font); not in Go's built-in table,
		ctype = "font/woff2" // and distroless images have no system MIME file
	case ".woff":
		ctype = "font/woff"
	case ".ttf":
		ctype = "font/ttf"
	case "":
		ctype = "application/octet-stream"
	}
	if ctype != "" {
		w.Header().Set("Content-Type", ctype)
	}
	if strings.HasPrefix(name, "_next/static/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
	return true
}
