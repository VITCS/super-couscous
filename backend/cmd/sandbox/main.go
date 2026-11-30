// Command sandbox is a self-contained stand-in for every external service
// BugSentry talks to, so the whole product can be tested end to end on one
// machine: GitHub (App, PRs, checks, reviews), GitLab, Bitbucket, Dodo
// Payments (checkout, portal, webhooks) and an SMTP inbox.
//
//	sandbox -init DIR   write keys/secrets and DIR/sandbox.env, then exit
//	sandbox -dir DIR    serve the sandbox UI/APIs on :9900 and SMTP on :1025
//
// Nothing here is used in production.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config is shared by the sandbox and the BugSentry API (via sandbox.env).
type Config struct {
	Addr          string `json:"addr"`     // sandbox HTTP, e.g. 127.0.0.1:9900
	SMTPAddr      string `json:"smtpAddr"` // e.g. 127.0.0.1:1025
	APIURL        string `json:"apiUrl"`   // BugSentry API, e.g. http://127.0.0.1:8081
	WebURL        string `json:"webUrl"`   // BugSentry web, e.g. http://127.0.0.1:3001
	GitHubAppID   int64  `json:"githubAppId"`
	GitHubSlug    string `json:"githubSlug"`
	GitHubSecret  string `json:"githubSecret"`
	DodoKey       string `json:"dodoKey"`
	DodoSecret    string `json:"dodoSecret"`
	GitLabToken   string `json:"gitlabToken"`
	BitbucketTok  string `json:"bitbucketToken"`
	ProductMonth  string `json:"productMonth"`
	ProductAnnual string `json:"productAnnual"`
}

func (c Config) base() string { return "http://" + c.Addr }

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func initDir(dir string, c Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(filepath.Join(dir, "github-app.pem"), pemBytes, 0o600); err != nil {
		return err
	}
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	c.GitHubAppID, c.GitHubSlug, c.GitHubSecret = 1001, "bugsentry-sandbox", randHex(20)
	c.DodoKey, c.DodoSecret = "dodo_test_sandbox_"+randHex(8), "whsec_"+base64.StdEncoding.EncodeToString(secret)
	c.GitLabToken, c.BitbucketTok = "glpat-sandbox-"+randHex(8), "bb-sandbox-"+randHex(8)
	c.ProductMonth, c.ProductAnnual = "pdt_team_monthly", "pdt_team_annual"
	cfgJSON, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "sandbox.json"), cfgJSON, 0o600); err != nil {
		return err
	}
	env := fmt.Sprintf(`BUGSENTRY_ADDR=%s
BUGSENTRY_DATA=%s
BUGSENTRY_APP_URL=%s
BUGSENTRY_PUBLIC_API_URL=%s
BUGSENTRY_ADMIN_EMAILS=admin@sandbox.test
BUGSENTRY_ALLOW_PRIVATE_SCM=1
BITBUCKET_API_URL=%s/bitbucket
SMTP_HOST=127.0.0.1
SMTP_PORT=%s
SMTP_FROM="BugSentry <no-reply@bugsentry.sandbox>"
GITHUB_APP_ID=%d
GITHUB_APP_SLUG=%s
GITHUB_WEBHOOK_SECRET=%s
GITHUB_APP_PRIVATE_KEY_FILE=%s
GITHUB_API_URL=%s/github
GITHUB_WEB_URL=%s/github-web
DODO_API_KEY=%s
DODO_API_BASE_URL=%s/dodo
DODO_WEBHOOK_SECRET=%s
DODO_PRODUCT_TEAM_MONTHLY=%s
DODO_PRODUCT_TEAM_ANNUAL=%s
`, strings.TrimPrefix(c.APIURL, "http://"), filepath.Join(dir, "api-data"), c.WebURL, c.APIURL, c.base(),
		strings.Split(c.SMTPAddr, ":")[1], c.GitHubAppID, c.GitHubSlug, c.GitHubSecret, filepath.Join(dir, "github-app.pem"),
		c.base(), c.base(), c.DodoKey, c.base(), c.DodoSecret, c.ProductMonth, c.ProductAnnual)
	return os.WriteFile(filepath.Join(dir, "sandbox.env"), []byte(env), 0o600)
}

// ---------------- shared state ----------------

// Delivery is one webhook the sandbox sent to BugSentry.
type Delivery struct {
	At       time.Time
	Provider string
	Event    string
	URL      string
	Status   int
	Response string
}

// Sandbox holds every fake service.
type Sandbox struct {
	mu   sync.Mutex
	cfg  Config
	pub  *rsa.PublicKey
	logs []Delivery
	mail *Inbox
	gh   *GitHub
	gl   *GitLab
	bb   *Bitbucket
	dodo *Dodo
}

// deliver posts a webhook to BugSentry and records the result.
func (s *Sandbox) deliver(provider, event, url string, body []byte, headers map[string]string) (int, string) {
	req, _ := http.NewRequest("POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	status, resp := 0, ""
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		resp = err.Error()
	} else {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		res.Body.Close()
		status, resp = res.StatusCode, strings.TrimSpace(string(b))
	}
	s.mu.Lock()
	s.logs = append(s.logs, Delivery{time.Now(), provider, event, url, status, resp})
	s.mu.Unlock()
	log.Printf("webhook %s %s -> %d %s", provider, event, status, resp)
	return status, resp
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readBody(r *http.Request) map[string]any {
	var m map[string]any
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// ---------------- UI ----------------

var page = template.Must(template.New("page").Funcs(template.FuncMap{
	"ago": func(t time.Time) string { return time.Since(t).Round(time.Second).String() + " ago" },
	"short": func(s string) string {
		if len(s) > 160 {
			return s[:160] + "…"
		}
		return s
	},
}).Parse(`<!doctype html><html><head><meta charset="utf-8"><title>{{.Title}} · BugSentry sandbox</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="{{.Refresh}}">{{end}}
<style>
body{font:14px/1.5 -apple-system,Inter,system-ui,sans-serif;margin:0;background:#f6f6fb;color:#1f2337}
header{background:#14172b;color:#fff;padding:12px 24px;display:flex;gap:18px;align-items:center;flex-wrap:wrap}
header b{color:#ffb547} header a{color:#c9cbe0;text-decoration:none} header a:hover{color:#fff}
main{padding:20px 24px;display:grid;gap:16px;max-width:1200px}
.card{background:#fff;border:1px solid #e5e4f0;border-radius:12px;padding:16px}
h1{font-size:20px;margin:0} h2{font-size:15px;margin:0 0 10px}
table{width:100%;border-collapse:collapse} td,th{text-align:left;padding:6px 8px;border-bottom:1px solid #f0eff7;vertical-align:top}
th{font-size:12px;color:#5a607a} code,pre{font:12px ui-monospace,monospace} pre{white-space:pre-wrap;background:#fbfbfe;border:1px solid #e5e4f0;border-radius:8px;padding:8px;margin:4px 0}
.btn{display:inline-block;background:#5b4bf0;color:#fff;border:0;border-radius:8px;padding:7px 12px;font:inherit;cursor:pointer;text-decoration:none}
.btn.s{background:#fff;color:#14172b;border:1px solid #d6d4ea} .btn.r{background:#be123c}
.chip{display:inline-block;padding:1px 8px;border-radius:99px;background:#efedff;color:#5b4bf0;font-size:12px}
.ok{background:#dcfce7;color:#15803d} .bad{background:#ffe4e6;color:#be123c} .muted{color:#8b90ab}
form{display:inline} .row{display:flex;gap:8px;flex-wrap:wrap;align-items:center}
</style></head><body>
<header><b>BugSentry sandbox</b><a href="/">Overview</a><a href="/mail">Inbox ({{.MailCount}})</a><a href="/github">GitHub</a><a href="/gitlab">GitLab</a><a href="/bitbucket">Bitbucket</a><a href="/dodo">Dodo Payments</a><a href="/deliveries">Webhooks</a><span class="muted">Emulated services — nothing leaves this machine</span></header>
<main><h1>{{.Title}}</h1>{{.Body}}</main></body></html>`))

func (s *Sandbox) render(w http.ResponseWriter, title string, refresh int, body template.HTML) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, map[string]any{"Title": title, "Refresh": refresh, "Body": body, "MailCount": s.mail.Count()})
}

func esc(s string) string { return template.HTMLEscapeString(s) }

func (s *Sandbox) overview(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	c := s.cfg
	b := &strings.Builder{}
	fmt.Fprintf(b, `<div class="card"><h2>BugSentry under test</h2><p>Web app: <a href="%s">%s</a> · API: <code>%s</code></p>
<p>Admin account to sign up with: <code>admin@sandbox.test</code> (any password, 8+ chars).</p></div>`, c.WebURL, c.WebURL, c.APIURL)
	fmt.Fprintf(b, `<div class="card"><h2>Emulated services</h2><table>
<tr><th>Service</th><th>Base URL the API uses</th><th>Credentials</th></tr>
<tr><td>GitHub App</td><td><code>%s/github</code> · web <code>%s/github-web</code></td><td>App %d (<code>%s</code>), webhook secret and private key in sandbox.env</td></tr>
<tr><td>GitLab</td><td><code>%s/gitlab</code></td><td>Project <code>acme/shop</code>, token <code>%s</code></td></tr>
<tr><td>Bitbucket Cloud</td><td><code>%s/bitbucket</code></td><td>Repository <code>acme/shop</code>, token <code>%s</code></td></tr>
<tr><td>Dodo Payments</td><td><code>%s/dodo</code></td><td>Products <code>%s</code>, <code>%s</code></td></tr>
<tr><td>SMTP</td><td><code>%s</code></td><td>All mail lands in the <a href="/mail">inbox</a></td></tr></table></div>`,
		c.base(), c.base(), c.GitHubAppID, c.GitHubSlug, c.base(), esc(c.GitLabToken), c.base(), esc(c.BitbucketTok), c.base(), c.ProductMonth, c.ProductAnnual, c.SMTPAddr)
	b.WriteString(s.deliveriesHTML(8))
	s.render(w, "Overview", 0, template.HTML(b.String()))
}

func (s *Sandbox) deliveriesHTML(limit int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := &strings.Builder{}
	b.WriteString(`<div class="card"><h2>Webhooks sent to BugSentry</h2><table><tr><th>When</th><th>Provider</th><th>Event</th><th>Status</th><th>Response</th></tr>`)
	n := 0
	for i := len(s.logs) - 1; i >= 0 && (limit <= 0 || n < limit); i-- {
		d := s.logs[i]
		cls := "ok"
		if d.Status < 200 || d.Status > 299 {
			cls = "bad"
		}
		fmt.Fprintf(b, `<tr><td class="muted">%s</td><td>%s</td><td><code>%s</code></td><td><span class="chip %s">%d</span></td><td><code>%s</code></td></tr>`,
			d.At.Format("15:04:05"), d.Provider, esc(d.Event), cls, d.Status, esc(d.Response))
		n++
	}
	if n == 0 {
		b.WriteString(`<tr><td colspan="5" class="muted">None yet.</td></tr>`)
	}
	b.WriteString(`</table></div>`)
	return b.String()
}

func main() {
	initFlag := flag.String("init", "", "write keys/secrets/sandbox.env into this directory and exit")
	dir := flag.String("dir", "", "sandbox directory created with -init")
	addr := flag.String("addr", "127.0.0.1:9900", "sandbox HTTP address")
	smtpAddr := flag.String("smtp", "127.0.0.1:1025", "sandbox SMTP address")
	apiURL := flag.String("api", "http://127.0.0.1:8081", "BugSentry API URL")
	webURL := flag.String("web", "http://127.0.0.1:3001", "BugSentry web URL")
	flag.Parse()
	if *initFlag != "" {
		if err := initDir(*initFlag, Config{Addr: *addr, SMTPAddr: *smtpAddr, APIURL: *apiURL, WebURL: *webURL}); err != nil {
			log.Fatal(err)
		}
		fmt.Println("sandbox initialised in", *initFlag)
		return
	}
	if *dir == "" {
		log.Fatal("usage: sandbox -init DIR | sandbox -dir DIR")
	}
	raw, err := os.ReadFile(filepath.Join(*dir, "sandbox.json"))
	if err != nil {
		log.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		log.Fatal(err)
	}
	pemData, err := os.ReadFile(filepath.Join(*dir, "github-app.pem"))
	if err != nil {
		log.Fatal(err)
	}
	block, _ := pem.Decode(pemData)
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		log.Fatal(err)
	}
	s := &Sandbox{cfg: cfg, pub: &key.PublicKey}
	s.mail = &Inbox{}
	s.gh = newGitHub(s)
	s.gl = newGitLab(s)
	s.bb = newBitbucket(s)
	s.dodo = newDodo(s)
	go func() {
		if err := s.mail.Serve(cfg.SMTPAddr); err != nil {
			log.Fatalf("smtp: %v", err)
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.overview)
	mux.HandleFunc("/mail", s.mail.page(s))
	mux.HandleFunc("/mail/", s.mail.page(s))
	mux.HandleFunc("/deliveries", func(w http.ResponseWriter, r *http.Request) {
		s.render(w, "Webhooks", 0, template.HTML(s.deliveriesHTML(0)))
	})
	s.gh.routes(mux)
	s.gl.routes(mux)
	s.bb.routes(mux)
	s.dodo.routes(mux)
	log.Printf("BugSentry sandbox on %s (SMTP %s) — testing %s", cfg.base(), cfg.SMTPAddr, cfg.WebURL)
	log.Fatal(http.ListenAndServe(cfg.Addr, mux))
}
