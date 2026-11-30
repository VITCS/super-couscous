package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Dependency is a declared third-party package.
type Dependency struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Ecosystem string `json:"ecosystem"` // npm | pypi | go
	Manifest  string `json:"manifest"`
	Line      int    `json:"line"`
	Direct    bool   `json:"direct"`
	Vulns     int    `json:"vulns"`
	Malicious bool   `json:"malicious"`
	Reachable bool   `json:"reachable"`
}

// Advisory is a known vulnerability affecting versions below FixedIn.
type Advisory struct {
	ID        string
	Ecosystem string
	Package   string
	FixedIn   string // "" = no fixed version
	Severity  string
	Title     string
	CWE       string
}

// Advisories is the bundled vulnerability database (real, public advisories).
var Advisories = []Advisory{
	{"CVE-2021-23337", "npm", "lodash", "4.17.21", SevHigh, "Command injection in lodash.template", "CWE-77"},
	{"CVE-2021-44906", "npm", "minimist", "1.2.6", SevCritical, "Prototype pollution in minimist", "CWE-1321"},
	{"CVE-2023-45857", "npm", "axios", "1.6.0", SevMedium, "axios leaks XSRF-TOKEN to third-party hosts", "CWE-352"},
	{"CVE-2022-23529", "npm", "jsonwebtoken", "9.0.0", SevHigh, "jsonwebtoken insecure key handling in verify", "CWE-20"},
	{"CVE-2024-29041", "npm", "express", "4.19.2", SevMedium, "Open redirect in express res.location", "CWE-601"},
	{"CVE-2022-0235", "npm", "node-fetch", "2.6.7", SevHigh, "node-fetch forwards secure headers to untrusted sites", "CWE-200"},
	{"CVE-2023-31047", "pypi", "django", "3.2.19", SevHigh, "Django multiple file upload validation bypass", "CWE-20"},
	{"CVE-2023-32681", "pypi", "requests", "2.31.0", SevMedium, "requests leaks Proxy-Authorization header", "CWE-200"},
	{"CVE-2020-14343", "pypi", "pyyaml", "5.4", SevCritical, "PyYAML arbitrary code execution via full_load", "CWE-20"},
	{"CVE-2024-22195", "pypi", "jinja2", "3.1.3", SevMedium, "Jinja2 XSS in xmlattr filter", "CWE-79"},
	{"CVE-2023-30861", "pypi", "flask", "2.2.5", SevHigh, "Flask session cookie disclosure via caching proxy", "CWE-539"},
	{"CVE-2023-44487", "go", "golang.org/x/net", "0.17.0", SevHigh, "HTTP/2 rapid reset denial of service", "CWE-400"},
	{"CVE-2023-48795", "go", "golang.org/x/crypto", "0.17.0", SevMedium, "SSH Terrapin prefix truncation attack", "CWE-354"},
	{"CVE-2020-26160", "go", "github.com/dgrijalva/jwt-go", "", SevHigh, "jwt-go audience check bypass (unmaintained; migrate to golang-jwt/jwt)", "CWE-287"},
}

// MaliciousPackages are known-compromised releases ("*" = every version).
var MaliciousPackages = map[string]map[string][]string{
	"npm": {
		"event-stream":   {"3.3.6"},
		"flatmap-stream": {"*"},
		"ua-parser-js":   {"0.7.29", "0.8.0", "1.0.0"},
		"coa":            {"2.0.3", "2.0.4", "2.1.1", "2.1.3", "3.0.1", "3.1.3"},
		"rc":             {"1.2.9", "1.3.9", "2.3.9"},
		"crossenv":       {"*"},
	},
	"pypi": {
		"colourama": {"*"},
		"jeIlyfish": {"*"},
		"ctx":       {"0.2.2", "0.2.6"},
	},
}

// ParseManifests extracts dependencies from supported manifest files.
func ParseManifests(files []File) []Dependency {
	var deps []Dependency
	for _, f := range files {
		switch strings.ToLower(filepath.Base(f.Path)) {
		case "package.json":
			deps = append(deps, parsePackageJSON(f)...)
		case "requirements.txt":
			deps = append(deps, parseRequirements(f)...)
		case "go.mod":
			deps = append(deps, parseGoMod(f)...)
		}
	}
	return deps
}

func lineOf(content, needle string) int {
	i := strings.Index(content, needle)
	if i < 0 {
		return 1
	}
	return strings.Count(content[:i], "\n") + 1
}

func parsePackageJSON(f File) []Dependency {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal([]byte(f.Content), &pkg) != nil {
		return nil
	}
	var out []Dependency
	add := func(m map[string]string, direct bool) {
		for name, spec := range m {
			out = append(out, Dependency{Name: name, Version: cleanVersion(spec), Ecosystem: "npm", Manifest: f.Path,
				Line: lineOf(f.Content, `"`+name+`"`), Direct: direct})
		}
	}
	add(pkg.Dependencies, true)
	add(pkg.DevDependencies, false)
	return out
}

var reqLine = regexp.MustCompile(`^([A-Za-z0-9_.\-\[\]]+)\s*(==|>=|~=|<=)?\s*([0-9][^\s;#]*)?`)

func parseRequirements(f File) []Dependency {
	var out []Dependency
	for i, l := range strings.Split(f.Content, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "-") {
			continue
		}
		m := reqLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		name := strings.ToLower(regexp.MustCompile(`\[.*\]`).ReplaceAllString(m[1], ""))
		out = append(out, Dependency{Name: name, Version: m[3], Ecosystem: "pypi", Manifest: f.Path, Line: i + 1, Direct: true})
	}
	return out
}

var goReq = regexp.MustCompile(`^\s*(?:require\s+)?([a-zA-Z0-9.\-_/]+\.[a-z]+/[^\s]+)\s+v([0-9][^\s]*)(\s+//\s*indirect)?`)

func parseGoMod(f File) []Dependency {
	var out []Dependency
	for i, l := range strings.Split(f.Content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "module ") {
			continue
		}
		m := goReq.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		out = append(out, Dependency{Name: m[1], Version: m[2], Ecosystem: "go", Manifest: f.Path, Line: i + 1, Direct: m[3] == ""})
	}
	return out
}

func cleanVersion(spec string) string {
	spec = strings.TrimSpace(spec)
	spec = strings.TrimLeft(spec, "^~>=<v ")
	if i := strings.IndexAny(spec, " |"); i >= 0 {
		spec = spec[:i]
	}
	return spec
}

// CompareVersions compares dotted numeric versions; returns -1, 0, 1.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x = leadingInt(pa[i])
		}
		if i < len(pb) {
			y = leadingInt(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func leadingInt(s string) int {
	j := 0
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	n, _ := strconv.Atoi(s[:j])
	return n
}

// isImported checks whether code files import the dependency (reachability signal).
func isImported(dep Dependency, files []File) bool {
	name := regexp.QuoteMeta(dep.Name)
	var re *regexp.Regexp
	switch dep.Ecosystem {
	case "npm":
		re = regexp.MustCompile(`(require\(\s*['"]` + name + `(/[^'"]*)?['"]\s*\)|from\s+['"]` + name + `(/[^'"]*)?['"]|import\s+['"]` + name + `['"])`)
	case "pypi":
		mod := strings.ReplaceAll(regexp.QuoteMeta(dep.Name), "-", "_")
		if dep.Name == "pyyaml" {
			mod = "yaml"
		}
		re = regexp.MustCompile(`(?mi)^\s*(import\s+` + mod + `\b|from\s+` + mod + `(\.\w+)*\s+import)`)
	case "go":
		re = regexp.MustCompile(`"` + name + `(/[^"]*)?"`)
	default:
		return false
	}
	for _, f := range files {
		if LanguageOf(f.Path) == "" {
			continue
		}
		if re.MatchString(f.Content) {
			return true
		}
	}
	return false
}

// ScanDependencies finds vulnerable and malicious dependencies.
func ScanDependencies(files []File) ([]Dependency, []RawFinding) {
	deps := ParseManifests(files)
	var findings []RawFinding
	for i := range deps {
		d := &deps[i]
		d.Reachable = isImported(*d, files)
		reach := d.Reachable
		if versions, ok := MaliciousPackages[d.Ecosystem][d.Name]; ok {
			for _, v := range versions {
				if v == "*" || v == d.Version {
					d.Malicious = true
					findings = append(findings, depFinding(*d, "malware."+d.Ecosystem+"."+d.Name, "Malicious package: "+d.Name+"@"+d.Version,
						"This release is a known malicious or compromised package. Remove it, rotate any secrets on machines that installed it, and pin a clean version.",
						SevCritical, "", "BugSentry Watchtower", "CWE-506", "malware", &reach))
					break
				}
			}
		}
		for _, a := range Advisories {
			if a.Ecosystem != d.Ecosystem || !strings.EqualFold(a.Package, d.Name) || d.Version == "" {
				continue
			}
			if a.FixedIn == "" || CompareVersions(d.Version, a.FixedIn) < 0 {
				d.Vulns++
				sev := a.Severity
				msg := a.Title + ". "
				if a.FixedIn != "" {
					msg += "Upgrade " + d.Name + " to " + a.FixedIn + " or later."
				} else {
					msg += "No fixed version; replace this package."
				}
				if !reach {
					msg += " The package is not imported by scanned code, so the vulnerable path is likely unreachable."
				}
				findings = append(findings, depFinding(*d, "deps."+a.ID, a.Title, msg, sev, a.FixedIn, a.ID, a.CWE, "deps", &reach))
			}
		}
	}
	return deps, findings
}

func depFinding(d Dependency, ruleID, title, msg, sev, fixedIn, advisory, cwe, product string, reach *bool) RawFinding {
	sum := sha256.Sum256([]byte(ruleID + "|" + d.Manifest + "|" + d.Name + "|" + d.Version))
	rf := RawFinding{
		RuleID: ruleID, Title: title, Message: msg, Severity: sev, Product: product,
		Path: d.Manifest, Line: d.Line, Column: 1, EndLine: d.Line,
		Match: d.Name + "@" + d.Version, Snippet: d.Name + "@" + d.Version, CWE: cwe,
		Package: d.Name, Version: d.Version, Ecosystem: d.Ecosystem, FixedIn: fixedIn, Advisory: advisory, Reachable: reach,
		Fingerprint: hex.EncodeToString(sum[:12]),
	}
	if !*reach && product == "deps" {
		rf.LikelyFalsePositive = true
		rf.AssistNote = "Package is declared but never imported by scanned code."
	}
	return rf
}
