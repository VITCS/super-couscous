package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

const inviteTTL = 7 * 24 * time.Hour

var (
	errForbidden = errors.New("forbidden")
	roleRank     = map[string]int{"owner": 3, "admin": 2, "member": 1}
)

// canManage reports whether a user may manage the team and billing.
func canManage(u *store.User) bool { return u.Role == "owner" || u.Role == "admin" }

// requireManager allows owners and admins with a verified email.
func (a *API) requireManager(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	u := userFrom(r)
	if !canManage(u) {
		writeErr(w, http.StatusForbidden, "Only owners and admins can do this. Ask an owner of your team.")
		return nil, false
	}
	if !requireVerified(w, u) {
		return nil, false
	}
	return u, true
}

// seatInfo returns members, pending invites and the seat limit (-1 unlimited). Caller holds a lock.
func seatInfo(db *store.DB, orgID string, now time.Time) (members, pending, limit int) {
	for _, u := range db.Users {
		if u.OrgID == orgID {
			members++
		}
	}
	for _, i := range db.Invites {
		if i.OrgID == orgID && i.Pending(now) {
			pending++
		}
	}
	sub := ensureSub(db, orgID, now)
	p, _ := planByID(sub.Plan)
	switch {
	case p.ContactSales:
		limit = -1
	case p.SeatPriceMonthly > 0:
		limit = sub.Seats
	default:
		limit = p.MaxSeats
	}
	return
}

func (a *API) inviteURL(token string) string {
	base := a.appURL
	if base == "" {
		base = "http://localhost:3000"
	}
	return base + "/invite?token=" + token
}

func (a *API) sendInviteEmail(inv *store.Invite, orgName, inviter, link string) bool {
	body := fmt.Sprintf("%s invited you to join %s on BugSentry.\n\nAccept the invite:\n%s\n\nThis link expires on %s.\nIf you weren't expecting this, you can ignore this email.\n",
		inviter, orgName, link, inv.ExpiresAt.Format("Jan 2, 2006"))
	sent, err := a.mail.Send(inv.Email, fmt.Sprintf("%s invited you to %s on BugSentry", inviter, orgName), body)
	if err != nil {
		log.Printf("invite email to %s failed: %v", inv.Email, err)
	}
	return sent
}

type memberRow struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	Role        string    `json:"role"`
	LastLoginAt time.Time `json:"lastLoginAt,omitzero"`
	CreatedAt   time.Time `json:"createdAt"`
}

type inviteRow struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	InvitedBy string    `json:"invitedBy"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	EmailSent bool      `json:"emailSent"`
}

func (a *API) listMembers(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	members := []memberRow{}
	invites := []inviteRow{}
	var used, pending, limit int
	var plan string
	_ = a.st.Write(func(db *store.DB) error {
		now := time.Now()
		for _, x := range db.Users {
			if x.OrgID == u.OrgID {
				members = append(members, memberRow{x.ID, x.Email, x.Name, x.Role, x.LastLoginAt, x.CreatedAt})
			}
		}
		for _, i := range db.Invites {
			if i.OrgID == u.OrgID && i.Pending(now) {
				invites = append(invites, inviteRow{i.ID, i.Email, i.Role, i.InvitedBy, i.CreatedAt, i.ExpiresAt, i.EmailSent})
			}
		}
		used, pending, limit = seatInfo(db, u.OrgID, now)
		plan = ensureSub(db, u.OrgID, now).Plan
		return nil
	})
	sort.Slice(members, func(i, j int) bool {
		if roleRank[members[i].Role] != roleRank[members[j].Role] {
			return roleRank[members[i].Role] > roleRank[members[j].Role]
		}
		return members[i].CreatedAt.Before(members[j].CreatedAt)
	})
	writeJSON(w, 200, map[string]any{
		"members": members, "invites": invites, "plan": plan,
		"seats":     map[string]int{"members": used, "pending": pending, "limit": limit},
		"canManage": canManage(u), "emailEnabled": a.mail.Enabled(),
	})
}

func (a *API) createInvite(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := mail.ParseAddress(in.Email); err != nil || strings.ContainsAny(in.Email, " <>") {
		writeErr(w, 400, "enter a valid email address")
		return
	}
	if in.Role == "" {
		in.Role = "member"
	}
	if in.Role != "member" && in.Role != "admin" {
		writeErr(w, 400, "role must be member or admin")
		return
	}
	if in.Role == "admin" && u.Role != "owner" {
		writeErr(w, 403, "only owners can invite admins")
		return
	}
	token := randomHex(32)
	inv := &store.Invite{ID: store.NewID("inv"), OrgID: u.OrgID, Email: in.Email, Role: in.Role, TokenHash: sha(token),
		InvitedBy: u.Name, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(inviteTTL)}
	var orgName string
	err := a.st.Write(func(db *store.DB) error {
		now := time.Now()
		for _, x := range db.Users {
			if x.OrgID == u.OrgID && x.Email == in.Email {
				return &LimitError{in.Email + " is already on your team."}
			}
		}
		for _, i := range db.Invites {
			if i.OrgID == u.OrgID && i.Email == in.Email && i.Pending(now) {
				return &LimitError{in.Email + " already has a pending invite. Resend it from the list."}
			}
		}
		members, pending, limit := seatInfo(db, u.OrgID, now)
		if limit >= 0 && members+pending >= limit {
			sub := ensureSub(db, u.OrgID, now)
			if sub.Plan == "free" {
				return &LimitError{fmt.Sprintf("The Free plan includes %d seats and all are used or invited. Upgrade to Team to add more.", limit)}
			}
			return &LimitError{fmt.Sprintf("All %d seats are used or invited. Add seats on the Billing page first.", limit)}
		}
		for _, o := range db.Orgs {
			if o.ID == u.OrgID {
				orgName = o.Name
			}
		}
		db.Invites = append(db.Invites, inv)
		recordUsage(db, store.UsageEvent{OrgID: u.OrgID, UserID: u.ID, Kind: "member_invited"})
		return nil
	})
	if err != nil {
		var le *LimitError
		if errors.As(err, &le) && strings.Contains(le.Msg, "seats") {
			writeLimitOr500(w, err)
		} else if errors.As(err, &le) {
			writeErr(w, 409, le.Msg)
		} else {
			writeErr(w, 500, err.Error())
		}
		return
	}
	link := a.inviteURL(token)
	sent := a.sendInviteEmail(inv, orgName, u.Name, link)
	if sent {
		_ = a.st.Write(func(db *store.DB) error { inv.EmailSent = true; return nil })
	}
	writeJSON(w, 201, map[string]any{"id": inv.ID, "email": inv.Email, "role": inv.Role, "link": link, "emailSent": sent, "expiresAt": inv.ExpiresAt})
}

func (a *API) findInvite(db *store.DB, orgID, id string) *store.Invite {
	for _, i := range db.Invites {
		if i.ID == id && i.OrgID == orgID {
			return i
		}
	}
	return nil
}

func (a *API) resendInvite(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	token := randomHex(32)
	var inv store.Invite
	var orgName string
	err := a.st.Write(func(db *store.DB) error {
		i := a.findInvite(db, u.OrgID, r.PathValue("id"))
		if i == nil || !i.AcceptedAt.IsZero() || !i.RevokedAt.IsZero() {
			return errNotFound
		}
		// a new token invalidates the old link and restarts the expiry
		i.TokenHash, i.ExpiresAt, i.InvitedBy = sha(token), time.Now().Add(inviteTTL), u.Name
		for _, o := range db.Orgs {
			if o.ID == u.OrgID {
				orgName = o.Name
			}
		}
		inv = *i
		return nil
	})
	if err != nil {
		writeErr(w, 404, "invite not found")
		return
	}
	link := a.inviteURL(token)
	sent := a.sendInviteEmail(&inv, orgName, u.Name, link)
	_ = a.st.Write(func(db *store.DB) error {
		if i := a.findInvite(db, u.OrgID, inv.ID); i != nil {
			i.EmailSent = sent
		}
		return nil
	})
	writeJSON(w, 200, map[string]any{"id": inv.ID, "link": link, "emailSent": sent, "expiresAt": inv.ExpiresAt})
}

func (a *API) revokeInvite(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	err := a.st.Write(func(db *store.DB) error {
		i := a.findInvite(db, u.OrgID, r.PathValue("id"))
		if i == nil || !i.AcceptedAt.IsZero() {
			return errNotFound
		}
		i.RevokedAt = time.Now()
		return nil
	})
	if err != nil {
		writeErr(w, 404, "invite not found")
		return
	}
	w.WriteHeader(204)
}

func (a *API) updateMember(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if roleRank[in.Role] == 0 {
		writeErr(w, 400, "role must be owner, admin or member")
		return
	}
	err := a.st.Write(func(db *store.DB) error {
		var target *store.User
		owners := 0
		for _, x := range db.Users {
			if x.OrgID == u.OrgID {
				if x.ID == r.PathValue("id") {
					target = x
				}
				if x.Role == "owner" {
					owners++
				}
			}
		}
		if target == nil {
			return errNotFound
		}
		// Only owners can grant or take away owner/admin; admins manage members.
		if u.Role != "owner" && (in.Role != "member" || target.Role != "member") {
			return errForbidden
		}
		if target.Role == "owner" && in.Role != "owner" && owners <= 1 {
			return &LimitError{"A team needs at least one owner. Make someone else an owner first."}
		}
		target.Role = in.Role
		return nil
	})
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, 404, "member not found")
	case errors.Is(err, errForbidden):
		writeErr(w, 403, "only owners can change owner and admin roles")
	case err != nil:
		writeErr(w, 409, err.Error())
	default:
		writeJSON(w, 200, map[string]string{"id": r.PathValue("id"), "role": in.Role})
	}
}

// removeMember moves the person out of the team into their own new Free
// workspace, so they keep their account but lose access to this team's data.
func (a *API) removeMember(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	self := r.PathValue("id") == u.ID
	if !self && !canManage(u) {
		writeErr(w, 403, "Only owners and admins can remove people.")
		return
	}
	err := a.st.Write(func(db *store.DB) error {
		var target *store.User
		owners := 0
		for _, x := range db.Users {
			if x.OrgID == u.OrgID {
				if x.ID == r.PathValue("id") {
					target = x
				}
				if x.Role == "owner" {
					owners++
				}
			}
		}
		if target == nil {
			return errNotFound
		}
		if target.Role == "owner" && owners <= 1 {
			return &LimitError{"The last owner can't leave or be removed. Make someone else an owner first."}
		}
		if !self && target.Role == "owner" && u.Role != "owner" {
			return errForbidden
		}
		org := &store.Org{ID: store.NewID("org"), Name: target.Name + "'s team", CreatedAt: time.Now()}
		db.Orgs = append(db.Orgs, org)
		ensureSub(db, org.ID, time.Now())
		target.OrgID, target.Role, target.APIToken = org.ID, "owner", ""
		return nil
	})
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, 404, "member not found")
	case errors.Is(err, errForbidden):
		writeErr(w, 403, "only owners can remove owners")
	case err != nil:
		writeErr(w, 409, err.Error())
	default:
		w.WriteHeader(204)
	}
}

// ---------------- public invite endpoints ----------------

func (a *API) inviteByToken(db *store.DB, token string) *store.Invite {
	h := sha(token)
	for _, i := range db.Invites {
		if i.TokenHash == h {
			return i
		}
	}
	return nil
}

func (a *API) getInvite(w http.ResponseWriter, r *http.Request) {
	var out map[string]any
	a.st.Read(func(db *store.DB) {
		i := a.inviteByToken(db, r.PathValue("token"))
		if i == nil {
			return
		}
		name := ""
		for _, o := range db.Orgs {
			if o.ID == i.OrgID {
				name = o.Name
			}
		}
		exists := false
		for _, u := range db.Users {
			if u.Email == i.Email {
				exists = true
			}
		}
		state := "pending"
		switch {
		case !i.AcceptedAt.IsZero():
			state = "accepted"
		case !i.RevokedAt.IsZero():
			state = "revoked"
		case !time.Now().Before(i.ExpiresAt):
			state = "expired"
		}
		out = map[string]any{"orgName": name, "email": i.Email, "role": i.Role, "invitedBy": i.InvitedBy, "state": state, "expiresAt": i.ExpiresAt, "accountExists": exists}
	})
	if out == nil {
		writeErr(w, 404, "This invite link isn't valid.")
		return
	}
	writeJSON(w, 200, out)
}

// acceptInvite joins the team. Signed-in users with the invited email join
// directly; new people create their account here (email comes from the invite).
func (a *API) acceptInvite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	// optional session
	var current *store.User
	if c, err := r.Cookie("bs_session"); err == nil {
		a.st.Read(func(db *store.DB) { current = a.sessionUser(db, c.Value) })
	}
	token := r.PathValue("token")
	var joined *store.User
	err := a.st.Write(func(db *store.DB) error {
		now := time.Now()
		inv := a.inviteByToken(db, token)
		if inv == nil || !inv.Pending(now) {
			return &LimitError{"This invite is no longer valid. Ask for a new one."}
		}
		members, _, limit := seatInfo(db, inv.OrgID, now)
		if limit >= 0 && members >= limit {
			return &LimitError{"This team has no free seats right now. Ask an owner to add seats."}
		}
		var existing *store.User
		for _, u := range db.Users {
			if u.Email == inv.Email {
				existing = u
			}
		}
		switch {
		case existing != nil:
			if current == nil || current.ID != existing.ID {
				return &LimitError{"Sign in as " + inv.Email + " to accept this invite."}
			}
			if existing.OrgID == inv.OrgID {
				return &LimitError{"You're already on this team."}
			}
			// Leaving the old workspace: refuse if it's paid or shared.
			oldMembers := 0
			for _, u := range db.Users {
				if u.OrgID == existing.OrgID {
					oldMembers++
				}
			}
			oldSub := ensureSub(db, existing.OrgID, now)
			if oldMembers > 1 && existing.Role == "owner" {
				owners := 0
				for _, u := range db.Users {
					if u.OrgID == existing.OrgID && u.Role == "owner" {
						owners++
					}
				}
				if owners <= 1 {
					return &LimitError{"You're the only owner of your current team. Make someone else an owner there first."}
				}
			}
			if oldMembers == 1 && oldSub.Plan != "free" && !oldSub.CancelAtPeriodEnd {
				return &LimitError{"Your current workspace has a paid plan. Cancel it on the Billing page before joining another team."}
			}
			existing.OrgID, existing.Role, existing.APIToken = inv.OrgID, inv.Role, ""
			if existing.EmailVerifiedAt.IsZero() {
				existing.EmailVerifiedAt = now
			}
			joined = existing
		default:
			if len(in.Password) < 8 {
				return &LimitError{"Choose a password with at least 8 characters."}
			}
			name := strings.TrimSpace(in.Name)
			if name == "" {
				name = strings.Split(inv.Email, "@")[0]
			}
			salt := randomHex(16)
			joined = &store.User{ID: store.NewID("usr"), Email: inv.Email, Name: name, OrgID: inv.OrgID, Role: inv.Role,
				Salt: salt, PassHash: hashPassword(in.Password, salt), IsAdmin: a.isAdminEmail(inv.Email),
				CreatedAt: now, LastLoginAt: now, LoginCount: 1, EmailVerifiedAt: now} // the invite link proved the inbox
			db.Users = append(db.Users, joined)
		}
		inv.AcceptedAt = now
		recordUsage(db, store.UsageEvent{OrgID: inv.OrgID, UserID: joined.ID, Kind: "member_joined"})
		return nil
	})
	if err != nil {
		var le *LimitError
		if errors.As(err, &le) {
			writeErr(w, 409, le.Msg)
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	tok := a.sign(joined)
	setSession(w, r, tok, int(sessionTTL.Seconds()))
	writeJSON(w, 200, map[string]any{"token": tok, "user": a.public(joined)})
}
