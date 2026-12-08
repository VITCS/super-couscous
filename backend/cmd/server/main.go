// Command server runs the BugSentry API.
//
//	BUGSENTRY_ADDR   listen address (default 127.0.0.1:8080)
//	BUGSENTRY_DATA   data directory (default ./data)
//	BUGSENTRY_SECRET session signing secret (default: generated and saved in the data dir)
//	BUGSENTRY_ADMIN_EMAILS comma-separated emails with platform-admin access
//	BUGSENTRY_APP_URL      public URL of the web app (default http://localhost:3000)
//
// Email for team invites (optional; without SMTP_HOST invite links are shown to copy):
//
//	SMTP_HOST, SMTP_PORT (default 587), SMTP_USERNAME, SMTP_PASSWORD, SMTP_FROM
//
// GitHub App pull-request reviews (optional; see docs/github-app-setup.md):
//
//	GITHUB_APP_ID, GITHUB_APP_SLUG, GITHUB_WEBHOOK_SECRET,
//	GITHUB_APP_PRIVATE_KEY_FILE (path to the .pem) or GITHUB_APP_PRIVATE_KEY (PEM text),
//	GITHUB_API_URL (default https://api.github.com), GITHUB_WEB_URL (default https://github.com)
//
// GitLab / Bitbucket merge-request reviews (connected per team in the app):
//
//	BUGSENTRY_PUBLIC_API_URL     public URL of this API, so BugSentry can create webhooks automatically
//	BUGSENTRY_TRUSTED_SCM_HOSTS  internal code hosts BugSentry may reach on private networks:
//	                             host names, ".corp.example" (all subdomains), IPs or CIDRs, comma-separated
//	BUGSENTRY_SCM_CA_FILE        PEM bundle of internal certificate authorities (GitLab, GitHub Enterprise)
//	BUGSENTRY_TRUSTED_SCM_ALLOW_HTTP  "1" permits http:// for trusted hosts (default: https only)
//	BUGSENTRY_ALLOW_PRIVATE_SCM  "1" allows http:// and private-network GitLab hosts (local dev only)
//
// Dodo Payments (optional; without DODO_API_KEY billing runs in manual mode):
//
//	DODO_API_KEY                 API key (dodo_test_… or dodo_live_…)
//	DODO_MODE                    test | live (default: from the key prefix)
//	DODO_WEBHOOK_SECRET          webhook signing secret (whsec_…)
//	DODO_PRODUCT_TEAM_MONTHLY    product id for Team billed monthly (price per seat)
//	DODO_PRODUCT_TEAM_ANNUAL     product id for Team billed yearly (price per seat)
package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/api"
	"github.com/VITCS/super-couscous/backend/internal/dodo"
	"github.com/VITCS/super-couscous/backend/internal/github"
	"github.com/VITCS/super-couscous/backend/internal/mail"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
	"github.com/VITCS/super-couscous/backend/internal/webui"
)

// version is set at build time (scripts/build.sh).
var version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func loadSecret(dir string) []byte {
	if s := os.Getenv("BUGSENTRY_SECRET"); s != "" {
		return []byte(s)
	}
	p := filepath.Join(dir, "secret.key")
	if b, err := os.ReadFile(p); err == nil && len(b) >= 32 {
		return b
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		log.Fatal(err)
	}
	key := []byte(hex.EncodeToString(b))
	if err := os.WriteFile(p, key, 0o600); err != nil {
		log.Fatal(err)
	}
	return key
}

// dodoClient honours DODO_API_BASE_URL (the local sandbox) when set.
func dodoClient(key, mode string) *dodo.Client {
	c := dodo.New(key, mode)
	if u := os.Getenv("DODO_API_BASE_URL"); u != "" {
		c.BaseURL = strings.TrimRight(u, "/")
		log.Printf("payments: using Dodo API at %s", c.BaseURL)
	}
	return c
}

func main() {
	addr := env("BUGSENTRY_ADDR", "127.0.0.1:8080")
	dir := env("BUGSENTRY_DATA", "data")
	st, err := store.Open(dir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	app := api.New(st, loadSecret(dir), strings.Split(os.Getenv("BUGSENTRY_ADMIN_EMAILS"), ","))
	app.WithAppURL(env("BUGSENTRY_APP_URL", "http://localhost:3000"))
	mc := mail.Config{Host: os.Getenv("SMTP_HOST"), Port: os.Getenv("SMTP_PORT"), Username: os.Getenv("SMTP_USERNAME"),
		Password: os.Getenv("SMTP_PASSWORD"), From: env("SMTP_FROM", "BugSentry <no-reply@bugsentry.local>")}
	if mc.Host == "" {
		mc.From = ""
		log.Print("email: disabled (set SMTP_HOST to email invites; links are shown in the app)")
	} else {
		log.Printf("email: SMTP via %s", mc.Host)
	}
	app.WithMail(mc)
	scmCfg := api.SCMConfig{PublicAPIURL: os.Getenv("BUGSENTRY_PUBLIC_API_URL"), AllowPrivate: os.Getenv("BUGSENTRY_ALLOW_PRIVATE_SCM") == "1"}
	if spec := os.Getenv("BUGSENTRY_TRUSTED_SCM_HOSTS"); spec != "" {
		hosts, nets, err := scm.ParseTrusted(spec)
		if err != nil {
			log.Fatalf("BUGSENTRY_TRUSTED_SCM_HOSTS: %v", err)
		}
		scmCfg.Net.Hosts, scmCfg.Net.Nets = hosts, nets
		scmCfg.Net.AllowHTTP = os.Getenv("BUGSENTRY_TRUSTED_SCM_ALLOW_HTTP") == "1"
		log.Printf("code hosts: trusting %s on private networks", strings.Join(scmCfg.Net.Describe(), ", "))
	}
	if f := os.Getenv("BUGSENTRY_SCM_CA_FILE"); f != "" {
		pemData, err := os.ReadFile(f)
		if err != nil {
			log.Fatalf("BUGSENTRY_SCM_CA_FILE: %v", err)
		}
		if scmCfg.Net.RootCAs, err = scm.LoadCAs(pemData); err != nil {
			log.Fatalf("BUGSENTRY_SCM_CA_FILE: %v", err)
		}
		log.Printf("code hosts: using extra certificate authorities from %s", f)
	}
	if scmCfg.AllowPrivate {
		scmCfg.BitbucketAPI = os.Getenv("BITBUCKET_API_URL") // test/mock servers only
		log.Print("warning: BUGSENTRY_ALLOW_PRIVATE_SCM=1 — connections may reach private networks; never use in production")
	}
	app.WithSCM(scmCfg)
	if id := os.Getenv("GITHUB_APP_ID"); id != "" {
		appID, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			log.Fatalf("GITHUB_APP_ID must be a number: %v", err)
		}
		pemData := []byte(os.Getenv("GITHUB_APP_PRIVATE_KEY"))
		if f := os.Getenv("GITHUB_APP_PRIVATE_KEY_FILE"); f != "" {
			if pemData, err = os.ReadFile(f); err != nil {
				log.Fatalf("read GITHUB_APP_PRIVATE_KEY_FILE: %v", err)
			}
		}
		key, err := github.ParsePrivateKey(pemData)
		if err != nil {
			log.Fatalf("GitHub App: %v", err)
		}
		if os.Getenv("GITHUB_WEBHOOK_SECRET") == "" || os.Getenv("GITHUB_APP_SLUG") == "" {
			log.Fatal("GITHUB_APP_ID is set: also set GITHUB_WEBHOOK_SECRET and GITHUB_APP_SLUG")
		}
		ghApp := github.NewApp(appID, key, os.Getenv("GITHUB_API_URL"))
		if scmCfg.Net.RootCAs != nil { // GitHub Enterprise Server with an internal CA
			tr := http.DefaultTransport.(*http.Transport).Clone()
			tr.TLSClientConfig = &tls.Config{RootCAs: scmCfg.Net.RootCAs, MinVersion: tls.VersionTLS12}
			ghApp.HTTP = &http.Client{Timeout: 30 * time.Second, Transport: tr}
		}
		app.WithGitHub(api.GitHubConfig{
			App:           ghApp,
			WebhookSecret: os.Getenv("GITHUB_WEBHOOK_SECRET"),
			AppSlug:       os.Getenv("GITHUB_APP_SLUG"),
			WebURL:        os.Getenv("GITHUB_WEB_URL"),
		})
		log.Printf("github: app %d (%s) enabled", appID, os.Getenv("GITHUB_APP_SLUG"))
	} else {
		log.Print("github: disabled (set GITHUB_APP_ID to enable pull-request reviews)")
	}
	if key := os.Getenv("DODO_API_KEY"); key != "" {
		mode := env("DODO_MODE", "test")
		if os.Getenv("DODO_MODE") == "" && strings.HasPrefix(key, "dodo_live_") {
			mode = "live"
		}
		cfg := api.PaymentsConfig{
			Dodo:              dodoClient(key, mode),
			WebhookSecret:     os.Getenv("DODO_WEBHOOK_SECRET"),
			ProductTeamMonth:  os.Getenv("DODO_PRODUCT_TEAM_MONTHLY"),
			ProductTeamAnnual: os.Getenv("DODO_PRODUCT_TEAM_ANNUAL"),
			AppURL:            env("BUGSENTRY_APP_URL", "http://localhost:3000"),
		}
		if cfg.ProductTeamMonth == "" || cfg.ProductTeamAnnual == "" {
			log.Fatal("DODO_API_KEY is set: also set DODO_PRODUCT_TEAM_MONTHLY and DODO_PRODUCT_TEAM_ANNUAL")
		}
		if cfg.WebhookSecret == "" {
			log.Print("warning: DODO_WEBHOOK_SECRET is not set; Dodo webhooks will be rejected and plans won't activate")
		}
		app.WithPayments(cfg)
		log.Printf("payments: Dodo Payments (%s mode)", mode)
	} else {
		log.Print("payments: manual mode (set DODO_API_KEY to enable Dodo Payments)")
	}
	// One binary: the embedded web app and the API on the same origin.
	var handler http.Handler = app.Handler()
	if webui.Available() {
		apiH, ui := handler, webui.Handler()
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
				apiH.ServeHTTP(w, r)
				return
			}
			ui.ServeHTTP(w, r)
		})
		log.Printf("web: serving the embedded app at http://%s", addr)
		if os.Getenv("BUGSENTRY_APP_URL") == "" {
			log.Printf("warning: set BUGSENTRY_APP_URL to this server's public URL (used in emails, invites and checkout links)")
		}
	} else {
		log.Print("web: no embedded app in this build (API only; build with scripts/build.sh to include it)")
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
	}
	api.Version = version
	log.Printf("BugSentry %s listening on http://%s (data: %s)", version, addr, dir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
