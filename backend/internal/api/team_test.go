package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

func TestTeamInvites(t *testing.T) {
	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	srv := httptest.NewServer(New(st, []byte("test-secret-test-secret-test-secret"), nil).WithAppURL("http://app.test").WithMail(mb).Handler())
	defer srv.Close()

	owner := newClient(t, srv.URL)
	owner.must(201, "POST", "/api/auth/signup", map[string]string{"email": "owner@bugsentry.test", "password": "password-123", "name": "Olive", "org": "Olive Co"})
	owner.must(403, "POST", "/api/team/invites", map[string]string{"email": "early@bugsentry.test"}) // unverified owners can't invite
	verifyEmail(t, owner, mb, "owner@bugsentry.test")
	sample, _ := owner.must(201, "POST", "/api/projects/sample", nil)
	pid := sample["project"].(map[string]any)["id"].(string)

	team, _ := owner.must(200, "GET", "/api/team", nil)
	seats := team["seats"].(map[string]any)
	if num(seats["members"]) != 1 || num(seats["limit"]) != 10 || team["canManage"] != true {
		t.Fatalf("free team: %v", team)
	}

	// --- invite a new person, accept by creating an account
	inv, _ := owner.must(201, "POST", "/api/team/invites", map[string]string{"email": "Bob@BugSentry.test", "role": "member"})
	link := inv["link"].(string)
	if !strings.HasPrefix(link, "http://app.test/invite?token=") || inv["emailSent"] != true || mb.count("bob@bugsentry.test", "invited you") != 1 {
		t.Fatalf("invite: %v", inv)
	}
	token := strings.TrimPrefix(link, "http://app.test/invite?token=")
	owner.must(409, "POST", "/api/team/invites", map[string]string{"email": "bob@bugsentry.test"})
	owner.must(400, "POST", "/api/team/invites", map[string]string{"email": "not-an-email"})

	anon := newClient(t, srv.URL)
	info, _ := anon.must(200, "GET", "/api/invites/"+token, nil)
	if info["state"] != "pending" || info["email"] != "bob@bugsentry.test" || info["orgName"] != "Olive Co" || info["accountExists"] != false {
		t.Fatalf("invite info: %v", info)
	}
	anon.must(404, "GET", "/api/invites/not-a-real-token", nil)
	bob := newClient(t, srv.URL)
	bob.must(409, "POST", "/api/invites/"+token+"/accept", map[string]string{"name": "Bob", "password": "short"})
	acc, _ := bob.must(200, "POST", "/api/invites/"+token+"/accept", map[string]string{"name": "Bob", "password": "password-123"})
	if u := acc["user"].(map[string]any); u["role"] != "member" || u["orgName"] != "Olive Co" {
		t.Fatalf("bob joined wrong: %v", u)
	}
	anon.must(409, "POST", "/api/invites/"+token+"/accept", map[string]string{"name": "X", "password": "password-123"})

	// bob shares the team's data but can't manage people or billing
	_, projects := bob.must(200, "GET", "/api/projects", nil)
	if len(projects) != 1 {
		t.Fatalf("bob should see the team project, got %d", len(projects))
	}
	bob.must(200, "GET", "/api/projects/"+pid, nil)
	bob.must(403, "POST", "/api/team/invites", map[string]string{"email": "x@bugsentry.test"})
	bob.must(403, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 5})

	// --- seats on Team: can't buy fewer seats than members; invites limited by seats
	owner.must(400, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 1})
	owner.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 2})
	owner.must(402, "POST", "/api/team/invites", map[string]string{"email": "carol@bugsentry.test"})
	owner.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 3})

	// --- existing account must sign in as the invited email
	carol := newClient(t, srv.URL)
	carol.must(201, "POST", "/api/auth/signup", map[string]string{"email": "carol@bugsentry.test", "password": "password-123", "name": "Carol"})
	cInv, _ := owner.must(201, "POST", "/api/team/invites", map[string]string{"email": "carol@bugsentry.test", "role": "admin"})
	cTok := strings.TrimPrefix(cInv["link"].(string), "http://app.test/invite?token=")
	if info, _ := anon.must(200, "GET", "/api/invites/"+cTok, nil); info["accountExists"] != true {
		t.Fatal("carol has an account")
	}
	anon.must(409, "POST", "/api/invites/"+cTok+"/accept", map[string]string{"name": "C", "password": "password-123"})
	bob.must(409, "POST", "/api/invites/"+cTok+"/accept", nil) // signed in as someone else
	joined, _ := carol.must(200, "POST", "/api/invites/"+cTok+"/accept", nil)
	if joined["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("carol should be admin: %v", joined)
	}
	// seats now full (3 members)
	owner.must(402, "POST", "/api/team/invites", map[string]string{"email": "dave@bugsentry.test"})
	owner.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 5})

	// --- revoke and resend
	d, _ := owner.must(201, "POST", "/api/team/invites", map[string]string{"email": "dave@bugsentry.test"})
	owner.must(204, "DELETE", "/api/team/invites/"+d["id"].(string), nil)
	if info, _ := anon.must(200, "GET", "/api/invites/"+strings.TrimPrefix(d["link"].(string), "http://app.test/invite?token="), nil); info["state"] != "revoked" {
		t.Fatalf("revoked invite state: %v", info)
	}
	e, _ := owner.must(201, "POST", "/api/team/invites", map[string]string{"email": "erin@bugsentry.test"})
	re, _ := owner.must(200, "POST", "/api/team/invites/"+e["id"].(string)+"/resend", nil)
	anon.must(404, "GET", "/api/invites/"+strings.TrimPrefix(e["link"].(string), "http://app.test/invite?token="), nil)
	anon.must(200, "GET", "/api/invites/"+strings.TrimPrefix(re["link"].(string), "http://app.test/invite?token="), nil)

	// --- roles
	me, _ := bob.must(200, "GET", "/api/me", nil)
	bobID := me["id"].(string)
	cme, _ := carol.must(200, "GET", "/api/me", nil)
	carolID := cme["id"].(string)
	ome, _ := owner.must(200, "GET", "/api/me", nil)
	ownerID := ome["id"].(string)
	carol.must(403, "PUT", "/api/team/members/"+bobID, map[string]string{"role": "admin"}) // admins can't grant admin
	owner.must(409, "PUT", "/api/team/members/"+ownerID, map[string]string{"role": "member"})
	owner.must(200, "PUT", "/api/team/members/"+bobID, map[string]string{"role": "admin"})

	// --- remove: bob loses access, keeps an account in his own workspace
	carol.must(204, "DELETE", "/api/team/members/"+bobID, nil)
	bob.must(404, "GET", "/api/projects/"+pid, nil)
	if me2, _ := bob.must(200, "GET", "/api/me", nil); me2["role"] != "owner" || me2["orgName"] == "Olive Co" {
		t.Fatalf("bob should own a new workspace: %v", me2)
	}
	owner.must(409, "DELETE", "/api/team/members/"+ownerID, nil) // last owner
	carol.must(204, "DELETE", "/api/team/members/"+carolID, nil) // leave
	team, _ = owner.must(200, "GET", "/api/team", nil)
	if len(team["members"].([]any)) != 1 || len(team["invites"].([]any)) != 1 {
		t.Fatalf("after removals: %v", team)
	}
}
