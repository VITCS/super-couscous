package api

import (
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

var ruleIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,79}$`)

var validLangs = map[string]bool{"*": true, "python": true, "javascript": true, "typescript": true, "go": true, "java": true, "ruby": true, "php": true}

func validateRule(r *engine.Rule) string {
	r.ID = strings.TrimSpace(strings.ToLower(r.ID))
	if !ruleIDRe.MatchString(r.ID) {
		return "rule id must be 3-80 lowercase letters, numbers, dots, dashes or underscores"
	}
	if strings.TrimSpace(r.Message) == "" {
		return "message is required"
	}
	switch r.Severity {
	case engine.SevCritical, engine.SevHigh, engine.SevMedium, engine.SevLow:
	default:
		return "severity must be critical, high, medium or low"
	}
	if len(r.Languages) == 0 {
		return "choose at least one language"
	}
	for _, l := range r.Languages {
		if !validLangs[l] {
			return "unsupported language " + l
		}
	}
	if r.Category == "" {
		r.Category = "code"
	}
	if r.Category != "code" && r.Category != "secrets" {
		return "category must be code or secrets"
	}
	if r.Name == "" {
		r.Name = r.ID
	}
	if _, err := engine.Compile(*r); err != nil {
		return err.Error()
	}
	return ""
}

type ruleRow struct {
	engine.Rule
	Mode     string `json:"mode"`
	Findings int    `json:"findings"`
}

func (a *API) registry(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, engine.Builtin())
}

func (a *API) listRules(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	out := []ruleRow{}
	a.st.Read(func(db *store.DB) {
		counts := map[string]int{}
		for _, f := range db.Findings {
			if f.OrgID == u.OrgID && f.Status == "open" {
				counts[f.RuleID]++
			}
		}
		for _, rule := range orgRules(db, u.OrgID) {
			out = append(out, ruleRow{Rule: rule, Mode: modeFor(db, u.OrgID, rule.ID, rule.Severity), Findings: counts[rule.ID]})
		}
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Custom != out[j].Custom {
			return out[i].Custom
		}
		return out[i].ID < out[j].ID
	})
	writeJSON(w, 200, out)
}

func (a *API) createRule(w http.ResponseWriter, r *http.Request) {
	var in engine.Rule
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if msg := validateRule(&in); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	u := userFrom(r)
	in.Custom, in.OrgID = true, u.OrgID
	err := a.st.Write(func(db *store.DB) error {
		for _, x := range orgRules(db, u.OrgID) {
			if x.ID == in.ID {
				return errConflict
			}
		}
		if err := checkLimit(db, u.OrgID, "rule"); err != nil {
			return err
		}
		recordUsage(db, store.UsageEvent{OrgID: u.OrgID, UserID: u.ID, Kind: "rule_created"})
		rule := in
		db.Rules = append(db.Rules, &rule)
		return nil
	})
	if err != nil {
		if errors.Is(err, errConflict) {
			writeErr(w, 409, "a rule with this id already exists")
		} else {
			writeLimitOr500(w, err)
		}
		return
	}
	writeJSON(w, 201, in)
}

func (a *API) updateRule(w http.ResponseWriter, r *http.Request) {
	var in engine.Rule
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.ID = r.PathValue("id")
	if msg := validateRule(&in); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	u := userFrom(r)
	in.Custom, in.OrgID = true, u.OrgID
	err := a.st.Write(func(db *store.DB) error {
		for i, x := range db.Rules {
			if x.ID == in.ID && x.OrgID == u.OrgID {
				rule := in
				db.Rules[i] = &rule
				return nil
			}
		}
		return errNotFound
	})
	if err != nil {
		writeErr(w, 404, "custom rule not found (built-in rules cannot be edited, only their mode)")
		return
	}
	writeJSON(w, 200, in)
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id := r.PathValue("id")
	found := false
	_ = a.st.Write(func(db *store.DB) error {
		var rs []*engine.Rule
		for _, x := range db.Rules {
			if x.ID == id && x.OrgID == u.OrgID {
				found = true
				continue
			}
			rs = append(rs, x)
		}
		db.Rules = rs
		return nil
	})
	if !found {
		writeErr(w, 404, "custom rule not found")
		return
	}
	w.WriteHeader(204)
}

func (a *API) setRuleMode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !validModes[in.Mode] {
		writeErr(w, 400, "mode must be monitor, comment, block or disabled")
		return
	}
	u := userFrom(r)
	id := r.PathValue("id")
	err := a.st.Write(func(db *store.DB) error {
		exists := strings.HasPrefix(id, "deps.") || strings.HasPrefix(id, "malware.")
		for _, x := range orgRules(db, u.OrgID) {
			if x.ID == id {
				exists = true
			}
		}
		if !exists {
			return errNotFound
		}
		if db.Policies[u.OrgID] == nil {
			db.Policies[u.OrgID] = map[string]string{}
		}
		db.Policies[u.OrgID][id] = in.Mode
		for _, f := range db.Findings {
			if f.OrgID == u.OrgID && f.RuleID == id {
				f.Mode = in.Mode
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, 404, "rule not found")
		return
	}
	writeJSON(w, 200, map[string]string{"id": id, "mode": in.Mode})
}

// ---------------- playground ----------------

func (a *API) playgroundRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Rule     engine.Rule `json:"rule"`
		Code     string      `json:"code"`
		Language string      `json:"language"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(in.Code) > 200_000 {
		writeErr(w, 400, "test code is too large (200 KB max)")
		return
	}
	rule := in.Rule
	if rule.ID == "" {
		rule.ID = "playground_rule"
	}
	if rule.Severity == "" {
		rule.Severity = engine.SevMedium
	}
	if rule.Category == "" {
		rule.Category = "code"
	}
	if len(rule.Languages) == 0 {
		rule.Languages = []string{in.Language}
	}
	start := time.Now()
	c, err := engine.Compile(rule)
	if err != nil {
		writeJSON(w, 200, map[string]any{"error": err.Error(), "matches": []any{}})
		return
	}
	ext := map[string]string{"python": "py", "javascript": "js", "typescript": "ts", "go": "go", "java": "java", "ruby": "rb", "php": "php"}[in.Language]
	if ext == "" {
		ext = "txt"
	}
	res := engine.RunRule(c, engine.File{Path: "test." + ext, Content: in.Code})
	out := []map[string]any{}
	for _, f := range res {
		m := map[string]any{"line": f.Line, "column": f.Column, "endLine": f.EndLine, "text": f.Match, "message": f.Message}
		if f.Fix != nil {
			m["fix"] = f.Fix
		}
		out = append(out, m)
	}
	writeJSON(w, 200, map[string]any{"matches": out, "durationMs": time.Since(start).Milliseconds()})
}

// ---------------- CLI ----------------

func (a *API) cliScan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project string        `json:"project"`
		Files   []engine.File `json:"files"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.Project = strings.TrimSpace(in.Project)
	if !nameRe.MatchString(in.Project) {
		writeErr(w, 400, "invalid project name")
		return
	}
	u := userFrom(r)
	if err := a.st.Write(func(db *store.DB) error {
		if err := checkLimit(db, u.OrgID, "cli"); err != nil {
			return err
		}
		return checkLimit(db, u.OrgID, "scan")
	}); err != nil {
		writeLimitOr500(w, err)
		return
	}
	var p *store.Project
	a.st.Read(func(db *store.DB) {
		for _, x := range db.Projects {
			if x.OrgID == u.OrgID && strings.EqualFold(x.Name, in.Project) {
				cp := *x
				p = &cp
			}
		}
	})
	if p == nil {
		np, err := a.newProject(u.OrgID, in.Project, "cli")
		if err != nil {
			writeLimitOr500(w, err)
			return
		}
		p = np
	} else {
		_ = a.st.DeleteProjectFiles(p.ID) // CLI uploads a full snapshot
	}
	if _, err := a.st.SaveFiles(p.ID, in.Files); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	scan, err := a.runScan(u.OrgID, p.ID, "cli")
	if err != nil {
		writeLimitOr500(w, err)
		return
	}
	findings := []store.Finding{}
	a.st.Read(func(db *store.DB) {
		for _, f := range db.Findings {
			if f.ProjectID == p.ID && f.Status == "open" {
				findings = append(findings, *f)
			}
		}
	})
	writeJSON(w, 200, map[string]any{"project": p, "scan": scan, "findings": findings})
}
