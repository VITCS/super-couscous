package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/samples"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// ---------------- projects ----------------

func findProject(db *store.DB, orgID, id string) *store.Project {
	for _, p := range db.Projects {
		if p.ID == id && p.OrgID == orgID {
			return p
		}
	}
	return nil
}

func (a *API) projectOr404(w http.ResponseWriter, r *http.Request) (*store.Project, bool) {
	u := userFrom(r)
	var p *store.Project
	a.st.Read(func(db *store.DB) {
		if x := findProject(db, u.OrgID, r.PathValue("id")); x != nil {
			cp := *x
			p = &cp
		}
	})
	if p == nil {
		writeErr(w, 404, "project not found")
		return nil, false
	}
	return p, true
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/\-]{0,79}$`)

func (a *API) newProject(orgID, name, source string) (*store.Project, error) {
	p := &store.Project{ID: store.NewID("prj"), OrgID: orgID, Name: name, Source: source, CreatedAt: time.Now()}
	err := a.st.Write(func(db *store.DB) error {
		for _, x := range db.Projects {
			if x.OrgID == orgID && strings.EqualFold(x.Name, name) {
				return errConflict
			}
		}
		if err := checkLimit(db, orgID, "project"); err != nil {
			return err
		}
		db.Projects = append(db.Projects, p)
		recordUsage(db, store.UsageEvent{OrgID: orgID, Kind: "project_created", ProjectID: p.ID, Trigger: source})
		return nil
	})
	return p, err
}

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	type row struct {
		store.Project
		Open   int            `json:"open"`
		Counts map[string]int `json:"counts"`
	}
	out := []row{}
	a.st.Read(func(db *store.DB) {
		for _, p := range db.Projects {
			if p.OrgID != u.OrgID {
				continue
			}
			rw := row{Project: *p, Counts: map[string]int{}}
			for _, f := range db.Findings {
				if f.ProjectID == p.ID && f.Status == "open" {
					rw.Open++
					rw.Counts[f.Severity]++
				}
			}
			out = append(out, rw)
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	writeJSON(w, 200, out)
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string        `json:"name"`
		Files []engine.File `json:"files"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) {
		writeErr(w, 400, "project name must be 1-80 letters, numbers, spaces, dots, dashes or slashes")
		return
	}
	u := userFrom(r)
	p, err := a.newProject(u.OrgID, in.Name, "paste")
	if err != nil {
		if errors.Is(err, errConflict) {
			writeErr(w, 409, "a project with that name already exists")
		} else {
			writeLimitOr500(w, err)
		}
		return
	}
	if len(in.Files) > 0 {
		if _, err := a.st.SaveFiles(p.ID, in.Files); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	writeJSON(w, 201, p)
}

func (a *API) createSample(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	name := "acme-shop"
	var p *store.Project
	var err error
	for i := 1; i < 50; i++ {
		p, err = a.newProject(u.OrgID, name, "sample")
		if err == nil || !errors.Is(err, errConflict) {
			break
		}
		name = "acme-shop-" + strconv.Itoa(i+1)
	}
	if err != nil {
		if errors.Is(err, errConflict) {
			writeErr(w, 409, "could not create sample project")
		} else {
			writeLimitOr500(w, err)
		}
		return
	}
	if _, err := a.st.SaveFiles(p.ID, samples.DemoRepo()); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	scan, err := a.runScan(u.OrgID, p.ID, "sample")
	if err != nil {
		writeLimitOr500(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"project": p, "scan": scan})
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	files, _ := a.st.LoadFiles(p.ID)
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	sort.Strings(paths)
	writeJSON(w, 200, map[string]any{"project": p, "files": paths})
}

func (a *API) deleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	_ = a.st.Write(func(db *store.DB) error {
		var ps []*store.Project
		for _, x := range db.Projects {
			if x.ID != p.ID {
				ps = append(ps, x)
			}
		}
		db.Projects = ps
		var fs []*store.Finding
		for _, f := range db.Findings {
			if f.ProjectID != p.ID {
				fs = append(fs, f)
			}
		}
		db.Findings = fs
		var ss []*store.Scan
		for _, s := range db.Scans {
			if s.ProjectID != p.ID {
				ss = append(ss, s)
			}
		}
		db.Scans = ss
		return nil
	})
	_ = a.st.DeleteProjectFiles(p.ID)
	w.WriteHeader(204)
}

func (a *API) addFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	var in struct {
		Files []engine.File `json:"files"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	n, err := a.st.SaveFiles(p.ID, in.Files)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]int{"saved": n})
}

func (a *API) uploadZip(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "upload a .zip file in the 'file' field")
		return
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		writeErr(w, 400, "could not read upload")
		return
	}
	n, err := a.st.SaveZip(p.ID, bytes.NewReader(b), int64(len(b)))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	_ = a.st.Write(func(db *store.DB) error {
		if x := findProject(db, p.OrgID, p.ID); x != nil {
			x.Source = "upload"
		}
		return nil
	})
	writeJSON(w, 200, map[string]int{"saved": n})
}

func (a *API) getFile(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	content, err := a.st.ReadFile(p.ID, r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, 404, "file not found")
		return
	}
	writeJSON(w, 200, map[string]string{"path": r.URL.Query().Get("path"), "content": content})
}

func (a *API) scanProject(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	scan, err := a.runScan(p.OrgID, p.ID, "manual")
	if err != nil {
		writeLimitOr500(w, err)
		return
	}
	writeJSON(w, 200, scan)
}

func (a *API) listScans(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectOr404(w, r)
	if !ok {
		return
	}
	out := []store.Scan{}
	a.st.Read(func(db *store.DB) {
		for _, s := range db.Scans {
			if s.ProjectID == p.ID {
				cp := *s
				cp.Dependencies = nil
				out = append(out, cp)
			}
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	writeJSON(w, 200, out)
}

// ---------------- findings ----------------

func (a *API) listFindings(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	a.expireRisks(u.OrgID)
	q := r.URL.Query()
	out := []store.Finding{}
	facets := map[string]map[string]int{"status": {}, "severity": {}, "product": {}, "resolution": {}}
	a.st.Read(func(db *store.DB) {
		for _, f := range db.Findings {
			if f.OrgID != u.OrgID {
				continue
			}
			if v := q.Get("project"); v != "" && f.ProjectID != v {
				continue
			}
			if v := q.Get("product"); v != "" && f.Product != v {
				continue
			}
			if v := q.Get("severity"); v != "" && f.Severity != v {
				continue
			}
			if v := strings.ToLower(q.Get("q")); v != "" && !strings.Contains(strings.ToLower(f.Title+" "+f.Path+" "+f.RuleID+" "+f.Package), v) {
				continue
			}
			facets["status"][f.Status]++
			status := q.Get("status")
			if status == "" {
				status = "open"
			}
			if status != "all" && f.Status != status {
				continue
			}
			if f.Status == "ignored" || f.Status == "provisionally_ignored" {
				label := f.Resolution
				if label == "" {
					label = "unlabeled"
				}
				facets["resolution"][label]++
				if v := q.Get("resolution"); v != "" && v != label {
					continue
				}
			}
			facets["severity"][f.Severity]++
			facets["product"][f.Product]++
			out = append(out, *f)
		}
	})
	sort.SliceStable(out, func(i, j int) bool {
		if engine.SeverityRank(out[i].Severity) != engine.SeverityRank(out[j].Severity) {
			return engine.SeverityRank(out[i].Severity) < engine.SeverityRank(out[j].Severity)
		}
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	writeJSON(w, 200, map[string]any{"findings": out, "facets": facets, "total": len(out)})
}

func (a *API) findingOr404(w http.ResponseWriter, r *http.Request) (*store.Finding, bool) {
	u := userFrom(r)
	var f *store.Finding
	a.st.Read(func(db *store.DB) {
		for _, x := range db.Findings {
			if x.ID == r.PathValue("id") && x.OrgID == u.OrgID {
				cp := *x
				f = &cp
			}
		}
	})
	if f == nil {
		writeErr(w, 404, "finding not found")
		return nil, false
	}
	return f, true
}

func (a *API) getFinding(w http.ResponseWriter, r *http.Request) {
	f, ok := a.findingOr404(w, r)
	if !ok {
		return
	}
	var projectName string
	a.st.Read(func(db *store.DB) {
		if p := findProject(db, f.OrgID, f.ProjectID); p != nil {
			projectName = p.Name
		}
	})
	writeJSON(w, 200, map[string]any{"finding": f, "projectName": projectName})
}

func (a *API) triageFinding(w http.ResponseWriter, r *http.Request) {
	f, ok := a.findingOr404(w, r)
	if !ok {
		return
	}
	var in struct {
		Status   string `json:"status"`
		Reason   string `json:"reason"`
		Remember bool   `json:"remember"`
		Scope    string `json:"scope"` // file | directory | rule
		// for status "ignored": why (false_positive | by_design | accepted_risk) and,
		// for an accepted risk, when to look again (days; 0 = never)
		Resolution   string `json:"resolution"`
		ReviewInDays *int   `json:"reviewInDays"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Status != "open" && in.Status != "ignored" && in.Status != "fixed" {
		writeErr(w, 400, "status must be open, ignored or fixed")
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) > 500 {
		in.Reason = in.Reason[:500]
	}
	now := time.Now()
	var expires time.Time
	if in.Status == "ignored" {
		if in.Resolution == "" {
			in.Resolution = resFalsePositive
		}
		if !validResolution(in.Resolution) {
			writeErr(w, 400, "resolution must be false_positive, by_design or accepted_risk")
			return
		}
		if in.Resolution == resAcceptedRisk {
			if in.Reason == "" {
				writeErr(w, 400, "say why the risk is accepted (who decided, and what mitigates it)")
				return
			}
			days := defaultRiskReviewDays
			if in.ReviewInDays != nil {
				days = *in.ReviewInDays
			}
			if !reviewPeriods[days] {
				writeErr(w, 400, "reviewInDays must be 0, 30, 90, 180 or 365")
				return
			}
			expires = riskExpiry(in.Resolution, days, now)
		}
	}
	u := userFrom(r)
	var mem *store.Memory
	_ = a.st.Write(func(db *store.DB) error {
		for _, x := range db.Findings {
			if x.ID == f.ID {
				if in.Status == "ignored" {
					setResolution(x, in.Status, in.Resolution, expires, in.Reason, u.Name)
				} else {
					clearResolution(x, in.Status, in.Reason)
					x.TriagedBy = u.Name
				}
			}
		}
		if in.Remember && in.Status == "ignored" {
			glob := f.Path
			switch in.Scope {
			case "directory":
				if i := strings.LastIndex(f.Path, "/"); i >= 0 {
					glob = f.Path[:i+1] + "**"
				} else {
					glob = "**"
				}
			case "rule":
				glob = "**"
			}
			reason := in.Reason
			if reason == "" {
				reason = resolutionTitle[in.Resolution]
			}
			mem = &store.Memory{ID: store.NewID("mem"), OrgID: u.OrgID, RuleID: f.RuleID, PathGlob: glob, Reason: reason, CreatedBy: u.Name,
				CreatedAt: now, Resolution: in.Resolution, Expires: expires}
			db.Memories = append(db.Memories, mem)
			// apply to other open findings right away
			for _, x := range db.Findings {
				if x.OrgID == u.OrgID && x.ID != f.ID && x.Status == "open" && memoryMatches(mem, x.RawFinding) {
					setResolution(x, "provisionally_ignored", mem.Resolution, mem.Expires, "Memory: "+reason, "BugSentry memory")
					mem.Hits++
				}
			}
		}
		return nil
	})
	writeJSON(w, 200, map[string]any{"ok": true, "memory": mem})
}

func (a *API) applyFix(w http.ResponseWriter, r *http.Request) {
	f, ok := a.findingOr404(w, r)
	if !ok {
		return
	}
	if f.Fix == nil {
		writeErr(w, 400, "this finding has no autofix")
		return
	}
	src, err := a.st.ReadFile(f.ProjectID, f.Path)
	if err != nil {
		writeErr(w, 404, "source file no longer exists")
		return
	}
	patched, ok2 := engine.Patch(src, f.Fix.Original, f.Fix.Replacement)
	if !ok2 {
		writeErr(w, 409, "the code changed since the scan; rescan and try again")
		return
	}
	if err := a.st.WriteFile(f.ProjectID, f.Path, patched); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	_ = a.st.Write(func(db *store.DB) error {
		recordUsage(db, store.UsageEvent{OrgID: f.OrgID, UserID: userFrom(r).ID, Kind: "autofix", ProjectID: f.ProjectID})
		return nil
	})
	scan, err := a.runScan(f.OrgID, f.ProjectID, "autofix")
	if err != nil {
		writeLimitOr500(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "scan": scan})
}

// ---------------- dependencies ----------------

func (a *API) listDependencies(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	type row struct {
		engine.Dependency
		ProjectID   string `json:"projectId"`
		ProjectName string `json:"projectName"`
	}
	out := []row{}
	a.st.Read(func(db *store.DB) {
		scans := map[string]*store.Scan{}
		for _, s := range db.Scans {
			scans[s.ID] = s
		}
		for _, p := range db.Projects {
			if p.OrgID != u.OrgID || p.LastScanID == "" {
				continue
			}
			if pid := r.URL.Query().Get("project"); pid != "" && pid != p.ID {
				continue
			}
			if s := scans[p.LastScanID]; s != nil {
				for _, d := range s.Dependencies {
					out = append(out, row{Dependency: d, ProjectID: p.ID, ProjectName: p.Name})
				}
			}
		}
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Malicious != out[j].Malicious {
			return out[i].Malicious
		}
		if out[i].Vulns != out[j].Vulns {
			return out[i].Vulns > out[j].Vulns
		}
		return out[i].Name < out[j].Name
	})
	writeJSON(w, 200, out)
}

// ---------------- dashboard ----------------

func (a *API) dashboard(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	a.expireRisks(u.OrgID)
	type trendPoint struct {
		Date string `json:"date"`
		Open int    `json:"open"`
	}
	out := map[string]any{}
	a.st.Read(func(db *store.DB) {
		sev := map[string]int{}
		prod := map[string]int{}
		status := map[string]int{}
		var fixTimes []float64
		var projects, scans, blocking, memoryHits int
		for _, p := range db.Projects {
			if p.OrgID == u.OrgID {
				projects++
			}
		}
		recent := []store.Scan{}
		for _, s := range db.Scans {
			if s.OrgID == u.OrgID {
				scans++
				cp := *s
				cp.Dependencies = nil
				recent = append(recent, cp)
			}
		}
		sort.Slice(recent, func(i, j int) bool { return recent[i].CreatedAt.After(recent[j].CreatedAt) })
		if len(recent) > 6 {
			recent = recent[:6]
		}
		for _, f := range db.Findings {
			if f.OrgID != u.OrgID {
				continue
			}
			status[f.Status]++
			if f.Status == "open" {
				sev[f.Severity]++
				prod[f.Product]++
				if f.Mode == "block" {
					blocking++
				}
			}
			if f.Status == "fixed" {
				fixTimes = append(fixTimes, f.LastSeen.Sub(f.FirstSeen).Hours())
			}
		}
		for _, m := range db.Memories {
			if m.OrgID == u.OrgID {
				memoryHits += m.Hits
			}
		}
		var mttr float64
		for _, t := range fixTimes {
			mttr += t
		}
		if len(fixTimes) > 0 {
			mttr /= float64(len(fixTimes))
		}
		names := map[string]string{}
		for _, p := range db.Projects {
			names[p.ID] = p.Name
		}
		type recentRow struct {
			store.Scan
			ProjectName string `json:"projectName"`
		}
		rr := []recentRow{}
		for _, s := range recent {
			rr = append(rr, recentRow{Scan: s, ProjectName: names[s.ProjectID]})
		}
		total := 0
		for _, n := range status {
			total += n
		}
		noise := 0.0
		if total > 0 {
			noise = float64(status["ignored"]+status["provisionally_ignored"]) / float64(total)
		}
		out["projects"] = projects
		out["scans"] = scans
		out["bySeverity"] = sev
		out["byProduct"] = prod
		out["byStatus"] = status
		out["blocking"] = blocking
		out["mttrHours"] = mttr
		out["memoryHits"] = memoryHits
		out["noiseFiltered"] = noise
		out["recentScans"] = rr
	})
	writeJSON(w, 200, out)
}

// ---------------- memories ----------------

func (a *API) listMemories(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	out := []store.Memory{}
	a.st.Read(func(db *store.DB) {
		for _, m := range db.Memories {
			if m.OrgID == u.OrgID {
				out = append(out, *m)
			}
		}
	})
	writeJSON(w, 200, out)
}

func (a *API) deleteMemory(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	found := false
	_ = a.st.Write(func(db *store.DB) error {
		var ms []*store.Memory
		for _, m := range db.Memories {
			if m.ID == r.PathValue("id") && m.OrgID == u.OrgID {
				found = true
				continue
			}
			ms = append(ms, m)
		}
		db.Memories = ms
		return nil
	})
	if !found {
		writeErr(w, 404, "memory not found")
		return
	}
	w.WriteHeader(204)
}

// ---------------- leads (marketing site) ----------------

func (a *API) createLead(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "demo" && kind != "newsletter" {
		writeErr(w, 404, "unknown form")
		return
	}
	var in map[string]string
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	email := strings.TrimSpace(in["email"])
	if _, err := mail.ParseAddress(email); err != nil {
		writeErr(w, 400, "enter a valid email address")
		return
	}
	fields := map[string]string{}
	for _, k := range []string{"first", "last", "company", "size", "interest", "optin"} {
		if v := strings.TrimSpace(in[k]); v != "" {
			if len(v) > 200 {
				v = v[:200]
			}
			fields[k] = v
		}
	}
	_ = a.st.Write(func(db *store.DB) error {
		db.Leads = append(db.Leads, &store.Lead{ID: store.NewID("lead"), Kind: kind, Email: email, Fields: fields, CreatedAt: time.Now()})
		return nil
	})
	writeJSON(w, 201, map[string]bool{"ok": true})
}
