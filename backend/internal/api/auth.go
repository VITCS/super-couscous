package api

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

const (
	pbkdf2Iter = 210_000
	sessionTTL = 7 * 24 * time.Hour
	apiPrefix  = "bs_"
)

func hashPassword(pw, saltHex string) string {
	salt, _ := hex.DecodeString(saltHex)
	k, _ := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iter, 32)
	return hex.EncodeToString(k)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type claims struct {
	UID string `json:"u"`
	Ver int    `json:"v"`
	Exp int64  `json:"e"`
}

// sign issues a session token bound to the user's current SessionVersion.
func (a *API) sign(u *store.User) string {
	payload, _ := json.Marshal(claims{UID: u.ID, Ver: u.SessionVersion, Exp: time.Now().Add(sessionTTL).Unix()})
	p := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(p))
	return p + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verify checks the token signature and expiry and returns its claims.
func (a *API) verify(tok string) (claims, bool) {
	var c claims
	p, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return c, false
	}
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(p))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return c, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return c, false
	}
	if json.Unmarshal(raw, &c) != nil || time.Now().Unix() > c.Exp {
		return c, false
	}
	return c, true
}

// sessionUser resolves a session token to a user, rejecting revoked sessions. Caller holds a lock.
func (a *API) sessionUser(db *store.DB, tok string) *store.User {
	c, ok := a.verify(tok)
	if !ok {
		return nil
	}
	for _, u := range db.Users {
		if u.ID == c.UID && u.SessionVersion == c.Ver {
			cp := *u
			return &cp
		}
	}
	return nil
}

func (a *API) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if tok == "" {
			if c, err := r.Cookie("bs_session"); err == nil {
				tok = c.Value
			}
		}
		var user *store.User
		a.st.Read(func(db *store.DB) {
			if strings.HasPrefix(tok, apiPrefix) {
				h := sha(tok)
				for _, u := range db.Users {
					if u.APIToken != "" && subtle.ConstantTimeCompare([]byte(u.APIToken), []byte(h)) == 1 {
						cp := *u
						user = &cp
						return
					}
				}
				return
			}
			user = a.sessionUser(db, tok)
		})
		if user == nil {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey, user)))
	})
}

type publicUser struct {
	ID            string `json:"id"`
	Email         string `json:"email"`
	Name          string `json:"name"`
	OrgID         string `json:"orgId"`
	OrgName       string `json:"orgName"`
	HasAPIToken   bool   `json:"hasApiToken"`
	IsAdmin       bool   `json:"isAdmin"`
	Plan          string `json:"plan"`
	Role          string `json:"role"`
	EmailVerified bool   `json:"emailVerified"`
}

func (a *API) public(u *store.User) publicUser {
	pu := publicUser{ID: u.ID, Email: u.Email, Name: u.Name, OrgID: u.OrgID, HasAPIToken: u.APIToken != "", IsAdmin: u.IsAdmin, Role: u.Role, EmailVerified: !u.EmailVerifiedAt.IsZero()}
	_ = a.st.Write(func(db *store.DB) error {
		for _, o := range db.Orgs {
			if o.ID == u.OrgID {
				pu.OrgName = o.Name
			}
		}
		pu.Plan = ensureSub(db, u.OrgID, time.Now()).Plan
		return nil
	})
	return pu
}

func (a *API) signup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email, Password, Name, Org string
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := mail.ParseAddress(in.Email); err != nil {
		writeErr(w, 400, "enter a valid email address")
		return
	}
	if len(in.Password) < 8 {
		writeErr(w, 400, "password must be at least 8 characters")
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = strings.Split(in.Email, "@")[0]
	}
	if strings.TrimSpace(in.Org) == "" {
		in.Org = in.Name + "'s team"
	}
	salt := randomHex(16)
	u := &store.User{ID: store.NewID("usr"), Email: in.Email, Name: strings.TrimSpace(in.Name), Salt: salt,
		PassHash: hashPassword(in.Password, salt), IsAdmin: a.isAdminEmail(in.Email), Role: "owner", CreatedAt: time.Now(),
		LastLoginAt: time.Now(), LoginCount: 1}
	org := &store.Org{ID: store.NewID("org"), Name: strings.TrimSpace(in.Org), CreatedAt: time.Now()}
	u.OrgID = org.ID
	var verifyToken string
	err := a.st.Write(func(db *store.DB) error {
		for _, x := range db.Users {
			if x.Email == in.Email {
				return errConflict
			}
		}
		db.Users = append(db.Users, u)
		db.Orgs = append(db.Orgs, org)
		ensureSub(db, org.ID, time.Now())
		verifyToken = issueEmailToken(db, u, "verify", verifyTTL, time.Now())
		return nil
	})
	if err != nil {
		writeErr(w, 409, "an account with this email already exists")
		return
	}
	if verifyToken != "" {
		a.sendVerification(u, verifyToken)
	}
	tok := a.sign(u)
	setSession(w, r, tok, int(sessionTTL.Seconds()))
	writeJSON(w, 201, map[string]any{"token": tok, "user": a.public(u)})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Password string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	var user *store.User
	a.st.Read(func(db *store.DB) {
		for _, u := range db.Users {
			if u.Email == email {
				cp := *u
				user = &cp
			}
		}
	})
	if user == nil || subtle.ConstantTimeCompare([]byte(hashPassword(in.Password, user.Salt)), []byte(user.PassHash)) != 1 {
		if user == nil {
			hashPassword(in.Password, "00") // even out timing
		}
		writeErr(w, 401, "incorrect email or password")
		return
	}
	_ = a.st.Write(func(db *store.DB) error {
		for _, x := range db.Users {
			if x.ID == user.ID {
				x.LastLoginAt = time.Now()
				x.LoginCount++
				x.IsAdmin = a.isAdminEmail(x.Email) // keep in sync with BUGSENTRY_ADMIN_EMAILS
				user.IsAdmin = x.IsAdmin
			}
		}
		return nil
	})
	tok := a.sign(user)
	setSession(w, r, tok, int(sessionTTL.Seconds()))
	writeJSON(w, 200, map[string]any{"token": tok, "user": a.public(user)})
}

func setSession(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: "bs_session", Value: tok, Path: "/", MaxAge: maxAge, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	setSession(w, r, "", -1)
	w.WriteHeader(204)
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.public(userFrom(r)))
}

func (a *API) rotateAPIToken(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if !requireVerified(w, u) {
		return
	}
	tok := apiPrefix + randomHex(24)
	_ = a.st.Write(func(db *store.DB) error {
		for _, x := range db.Users {
			if x.ID == u.ID {
				x.APIToken = sha(tok)
			}
		}
		return nil
	})
	writeJSON(w, 200, map[string]string{"token": tok})
}
