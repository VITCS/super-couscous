package api

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

const (
	verifyTTL      = 48 * time.Hour
	resetTTL       = time.Hour
	resendCooldown = time.Minute
)

// issueEmailToken creates a single-use token for a user and returns the raw
// token, or "" if one was issued too recently (rate limit). Caller holds the write lock.
func issueEmailToken(db *store.DB, u *store.User, kind string, ttl time.Duration, now time.Time) string {
	for _, t := range db.EmailTokens {
		if t.UserID == u.ID && t.Kind == kind && t.UsedAt.IsZero() && now.Sub(t.CreatedAt) < resendCooldown {
			return ""
		}
	}
	// a new link replaces older unused ones of the same kind
	for _, t := range db.EmailTokens {
		if t.UserID == u.ID && t.Kind == kind && t.UsedAt.IsZero() {
			t.UsedAt = now
		}
	}
	raw := randomHex(32)
	db.EmailTokens = append(db.EmailTokens, &store.EmailToken{ID: store.NewID("etk"), UserID: u.ID, Kind: kind, Email: u.Email,
		TokenHash: sha(raw), CreatedAt: now, ExpiresAt: now.Add(ttl)})
	// keep the table small: drop tokens finished more than a week ago
	kept := db.EmailTokens[:0]
	for _, t := range db.EmailTokens {
		if now.Sub(t.ExpiresAt) < 7*24*time.Hour {
			kept = append(kept, t)
		}
	}
	db.EmailTokens = kept
	return raw
}

// consumeEmailToken validates and marks a token used. Caller holds the write lock.
func consumeEmailToken(db *store.DB, raw, kind string, now time.Time) (*store.User, string) {
	h := sha(raw)
	for _, t := range db.EmailTokens {
		if t.TokenHash != h || t.Kind != kind {
			continue
		}
		if !t.UsedAt.IsZero() {
			return nil, "This link has already been used or was replaced by a newer one."
		}
		if !now.Before(t.ExpiresAt) {
			return nil, "This link has expired. Request a new one."
		}
		for _, u := range db.Users {
			if u.ID == t.UserID {
				if !strings.EqualFold(u.Email, t.Email) {
					return nil, "This link is for an old email address."
				}
				t.UsedAt = now
				return u, ""
			}
		}
	}
	return nil, "This link isn't valid."
}

// deliver emails a link, or logs it when email is disabled (local development).
func (a *API) deliver(to, subject, intro, link, outro string) bool {
	body := fmt.Sprintf("%s\n\n%s\n\n%s\n", intro, link, outro)
	sent, err := a.mail.Send(to, subject, body)
	if err != nil {
		log.Printf("email to %s failed: %v", to, err)
	}
	if !a.mail.Enabled() {
		log.Printf("email disabled — %q for %s: %s", subject, to, link)
	}
	return sent
}

func (a *API) appBase() string {
	if a.appURL != "" {
		return a.appURL
	}
	return "http://localhost:3000"
}

func (a *API) sendVerification(u *store.User, raw string) {
	a.deliver(u.Email, "Verify your email for BugSentry",
		"Hi "+u.Name+",\n\nConfirm this is your email address to finish setting up BugSentry:",
		a.appBase()+"/verify-email?token="+raw,
		"The link expires in 48 hours. If you didn't create an account, you can ignore this email.")
}

// requireVerified blocks sensitive actions until the user's email is verified.
func requireVerified(w http.ResponseWriter, u *store.User) bool {
	if u.EmailVerifiedAt.IsZero() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Verify your email address first. Check your inbox or resend the link from the banner.", "code": "email_unverified"})
		return false
	}
	return true
}

// POST /api/auth/verify-email {token}
func (a *API) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var msg string
	var email string
	_ = a.st.Write(func(db *store.DB) error {
		now := time.Now()
		u, m := consumeEmailToken(db, in.Token, "verify", now)
		if u == nil {
			msg = m
			return nil
		}
		if u.EmailVerifiedAt.IsZero() {
			u.EmailVerifiedAt = now
		}
		email = u.Email
		return nil
	})
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "email": email})
}

// POST /api/auth/resend-verification (signed in)
func (a *API) resendVerification(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if !u.EmailVerifiedAt.IsZero() {
		writeJSON(w, 200, map[string]any{"ok": true, "alreadyVerified": true})
		return
	}
	var raw string
	_ = a.st.Write(func(db *store.DB) error {
		for _, x := range db.Users {
			if x.ID == u.ID {
				raw = issueEmailToken(db, x, "verify", verifyTTL, time.Now())
			}
		}
		return nil
	})
	if raw == "" {
		writeErr(w, http.StatusTooManyRequests, "We just sent a link. Please wait a minute before asking again.")
		return
	}
	a.sendVerification(u, raw)
	writeJSON(w, 200, map[string]any{"ok": true, "emailEnabled": a.mail.Enabled()})
}

// POST /api/auth/forgot-password {email}. Always answers the same way so it
// can't be used to discover which emails have accounts.
func (a *API) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	var user store.User
	var raw string
	_ = a.st.Write(func(db *store.DB) error {
		for _, u := range db.Users {
			if u.Email == email {
				raw = issueEmailToken(db, u, "reset", resetTTL, time.Now())
				user = *u
			}
		}
		return nil
	})
	if raw != "" {
		a.deliver(user.Email, "Reset your BugSentry password",
			"Hi "+user.Name+",\n\nSomeone (hopefully you) asked to reset your BugSentry password. Choose a new one here:",
			a.appBase()+"/reset-password?token="+raw,
			"The link expires in 1 hour and works once. If you didn't ask for this, ignore this email; your password won't change.")
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "If an account exists for that email, we've sent a link to reset the password."})
}

// POST /api/auth/reset-password {token, password}
func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(in.Password) < 8 {
		writeErr(w, 400, "password must be at least 8 characters")
		return
	}
	var msg string
	var user *store.User
	_ = a.st.Write(func(db *store.DB) error {
		now := time.Now()
		u, m := consumeEmailToken(db, in.Token, "reset", now)
		if u == nil {
			msg = m
			return nil
		}
		u.Salt = randomHex(16)
		u.PassHash = hashPassword(in.Password, u.Salt)
		u.SessionVersion++ // sign out every existing session
		if u.EmailVerifiedAt.IsZero() {
			u.EmailVerifiedAt = now // the reset link proved the inbox
		}
		u.LastLoginAt, u.LoginCount = now, u.LoginCount+1
		// any other outstanding reset links stop working
		for _, t := range db.EmailTokens {
			if t.UserID == u.ID && t.Kind == "reset" && t.UsedAt.IsZero() {
				t.UsedAt = now
			}
		}
		cp := *u
		user = &cp
		return nil
	})
	if msg != "" {
		writeErr(w, 400, msg)
		return
	}
	a.deliver(user.Email, "Your BugSentry password was changed",
		"Hi "+user.Name+",\n\nYour password was just changed and all other sessions were signed out.",
		a.appBase()+"/login", "If this wasn't you, reset your password again right away and contact your team owner.")
	tok := a.sign(user)
	setSession(w, r, tok, int(sessionTTL.Seconds()))
	writeJSON(w, 200, map[string]any{"ok": true, "user": a.public(user)})
}
