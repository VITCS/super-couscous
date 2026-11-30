// Command server runs the BugSentry API.
//
//	BUGSENTRY_ADDR   listen address (default 127.0.0.1:8080)
//	BUGSENTRY_DATA   data directory (default ./data)
//	BUGSENTRY_SECRET session signing secret (default: generated and saved in the data dir)
//	BUGSENTRY_ADMIN_EMAILS comma-separated emails with platform-admin access
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bugsentry/internal/api"
	"bugsentry/internal/store"
)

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

func main() {
	addr := env("BUGSENTRY_ADDR", "127.0.0.1:8080")
	dir := env("BUGSENTRY_DATA", "data")
	st, err := store.Open(dir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           api.New(st, loadSecret(dir), strings.Split(os.Getenv("BUGSENTRY_ADMIN_EMAILS"), ",")).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
	}
	log.Printf("BugSentry API listening on http://%s (data: %s)", addr, dir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
