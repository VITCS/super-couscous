package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	site = fstest.MapFS{
		"index.html":                        {Data: []byte("home")},
		"billing.html":                      {Data: []byte("billing")},
		"billing.txt":                       {Data: []byte("rsc")},
		"404.html":                          {Data: []byte("missing")},
		"_next/static/chunks/app.js":        {Data: []byte("js")},
		"_next/static/media/inter.woff2":    {Data: []byte("font")},
		"integrations/github/callback.html": {Data: []byte("cb")},
	}
	h := Handler()
	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		return rec
	}
	cases := []struct {
		path, body, ctype string
		code              int
	}{
		{"/", "home", "text/html; charset=utf-8", 200},
		{"/billing", "billing", "text/html; charset=utf-8", 200},
		{"/billing.txt", "rsc", "text/x-component", 200},
		{"/integrations/github/callback", "cb", "text/html; charset=utf-8", 200},
		{"/_next/static/chunks/app.js", "js", "text/javascript; charset=utf-8", 200},
		{"/_next/static/media/inter.woff2", "font", "font/woff2", 200},
		{"/nope", "missing", "text/html; charset=utf-8", 404},
		{"/../../etc/passwd", "missing", "text/html; charset=utf-8", 404},
	}
	for _, c := range cases {
		rec := get(c.path)
		if rec.Code != c.code || rec.Body.String() != c.body || rec.Header().Get("Content-Type") != c.ctype {
			t.Errorf("%s: got %d %q %q", c.path, rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
		}
	}
	if cc := get("/_next/static/chunks/app.js").Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("static assets should be immutable, got %q", cc)
	}
	if cc := get("/billing").Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("pages should revalidate, got %q", cc)
	}
	for in, want := range map[string]string{
		"/invite/0123456789abcdef0123":       "/invite?token=0123456789abcdef0123",
		"/verify-email/abcdef0123456789abcd": "/verify-email?token=abcdef0123456789abcd",
		"/projects/prj_0123456789abcdef":     "/project?id=prj_0123456789abcdef",
	} {
		rec := get(in)
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Errorf("%s: want redirect to %s, got %d %s", in, want, rec.Code, rec.Header().Get("Location"))
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/billing", nil))
	if rec.Code != 405 {
		t.Errorf("POST should be rejected, got %d", rec.Code)
	}
}
