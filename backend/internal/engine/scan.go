package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// File is one source file handed to the scanner.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Fix is a proposed patch for a finding.
type Fix struct {
	Original    string `json:"original"`
	Replacement string `json:"replacement"`
	Diff        string `json:"diff"`
}

// RawFinding is a scanner result before persistence/triage.
type RawFinding struct {
	RuleID      string `json:"ruleId"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	Severity    string `json:"severity"`
	Product     string `json:"product"` // code | secrets | deps | malware
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Column      int    `json:"column"`
	EndLine     int    `json:"endLine"`
	Snippet     string `json:"snippet"`
	Match       string `json:"match"`
	Fix         *Fix   `json:"fix,omitempty"`
	CWE         string `json:"cwe,omitempty"`
	OWASP       string `json:"owasp,omitempty"`
	Fingerprint string `json:"fingerprint"`
	// Triage assist: heuristic hint, not a verdict.
	LikelyFalsePositive bool   `json:"likelyFalsePositive"`
	AssistNote          string `json:"assistNote,omitempty"`
	// Dependency fields
	Package   string `json:"package,omitempty"`
	Version   string `json:"version,omitempty"`
	Ecosystem string `json:"ecosystem,omitempty"`
	FixedIn   string `json:"fixedIn,omitempty"`
	Advisory  string `json:"advisory,omitempty"`
	Reachable *bool  `json:"reachable,omitempty"`
}

// Stats summarizes a scan run.
type Stats struct {
	Files      int   `json:"files"`
	Lines      int   `json:"lines"`
	Rules      int   `json:"rules"`
	DurationMs int64 `json:"durationMs"`
}

// Result is the output of Scan.
type Result struct {
	Findings     []RawFinding `json:"findings"`
	Dependencies []Dependency `json:"dependencies"`
	Stats        Stats        `json:"stats"`
}

var skipDirs = []string{"node_modules/", ".git/", "vendor/", "dist/", "build/", ".next/", "__pycache__/", ".venv/", "venv/"}

// Skip reports whether a path should be ignored by scanning.
func Skip(path string) bool {
	p := "/" + filepath.ToSlash(path)
	for _, d := range skipDirs {
		if strings.Contains(p, "/"+d) {
			return true
		}
	}
	return false
}

// Scan runs all rules plus the dependency scanner over the files.
func Scan(files []File, rules []*Compiled) Result {
	start := time.Now()
	res := Result{}
	var scanned []File
	for _, f := range files {
		if Skip(f.Path) || len(f.Content) > 1<<20 || strings.ContainsRune(f.Content, 0) {
			continue
		}
		scanned = append(scanned, f)
		res.Stats.Files++
		res.Stats.Lines += strings.Count(f.Content, "\n") + 1
		lang := LanguageOf(f.Path)
		for _, r := range rules {
			if !r.AppliesTo(lang) || (lang == "" && !hasAny(r.Languages)) {
				continue
			}
			res.Findings = append(res.Findings, RunRule(r, f)...)
		}
	}
	res.Stats.Rules = len(rules)
	deps, depFindings := ScanDependencies(scanned)
	res.Dependencies = deps
	res.Findings = append(res.Findings, depFindings...)
	sort.SliceStable(res.Findings, func(i, j int) bool {
		a, b := res.Findings[i], res.Findings[j]
		if SeverityRank(a.Severity) != SeverityRank(b.Severity) {
			return SeverityRank(a.Severity) < SeverityRank(b.Severity)
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	res.Stats.DurationMs = time.Since(start).Milliseconds()
	return res
}

func hasAny(langs []string) bool {
	for _, l := range langs {
		if l == "*" {
			return true
		}
	}
	return false
}

// RunRule applies one compiled rule to one file.
func RunRule(r *Compiled, f File) []RawFinding {
	src := f.Content
	seen := map[int]bool{}
	var out []RawFinding
	for _, p := range r.pats {
		for _, m := range p.FindAll(src) {
			if seen[m.Start] {
				continue
			}
			text := src[m.Start:m.End]
			if isInComment(src, m.Start) {
				continue
			}
			// pattern-not removes a match only when it describes the whole of it, and
			// not when the matched expression actually continues past the match
			// (e.g. `el.innerHTML = "<b>" + name`: the literal is only the first operand)
			excluded := false
			if !(p.endsWithMeta && continuesExpression(src, m.End)) {
				for _, n := range r.nots {
					if n.MatchesWhole(text) {
						excluded = true
						break
					}
				}
			}
			if excluded {
				continue
			}
			if r.Category == "secrets" {
				val := secretValue(p, text)
				if r.MinEntropy > 0 && (Entropy(val) < r.MinEntropy || looksPlaceholder(val)) {
					continue
				}
			}
			seen[m.Start] = true
			out = append(out, buildFinding(r, f, m, text))
		}
	}
	return out
}

func buildFinding(r *Compiled, f File, m Match, text string) RawFinding {
	line, col := lineCol(f.Content, m.Start)
	endLine, _ := lineCol(f.Content, m.End)
	product := "code"
	if r.Category == "secrets" {
		product = "secrets"
	}
	rf := RawFinding{
		RuleID: r.ID, Title: r.Name, Message: r.Message, Severity: r.Severity, Product: product,
		Path: f.Path, Line: line, Column: col, EndLine: endLine,
		Snippet: snippet(f.Content, line, endLine), Match: text, CWE: r.CWE, OWASP: r.OWASP,
	}
	if product == "secrets" {
		rf.Match = Redact(text)
		rf.Snippet = redactLines(rf.Snippet, text)
	}
	if r.Fix != "" {
		repl := ApplyFix(r.Fix, m.Vars)
		rf.Fix = &Fix{Original: text, Replacement: repl, Diff: UnifiedDiff(f.Path, f.Content, m.Start, m.End, repl)}
	}
	rf.LikelyFalsePositive, rf.AssistNote = assist(f.Path, text)
	sum := sha256.Sum256([]byte(r.ID + "|" + f.Path + "|" + strings.Join(strings.Fields(text), " ")))
	rf.Fingerprint = hex.EncodeToString(sum[:12])
	return rf
}

// assist gives a heuristic triage hint for findings in obviously non-production code.
func assist(path, text string) (bool, string) {
	p := strings.ToLower(filepath.ToSlash(path))
	for _, marker := range []string{"/test/", "/tests/", "/spec/", "/fixtures/", "/__tests__/", "/examples/", "/mocks/"} {
		if strings.Contains("/"+p, marker) {
			return true, "Located in test/fixture code (" + strings.Trim(marker, "/") + "); likely not reachable in production."
		}
	}
	for _, suf := range []string{"_test.go", ".test.js", ".test.ts", ".spec.js", ".spec.ts", "_test.py"} {
		if strings.HasSuffix(p, suf) {
			return true, "Located in a test file; likely not reachable in production."
		}
	}
	if strings.Contains(strings.ToLower(text), "example") || strings.Contains(strings.ToLower(text), "dummy") {
		return true, "Value looks like an example or dummy placeholder."
	}
	return false, ""
}

func isInComment(src string, pos int) bool {
	ls := strings.LastIndexByte(src[:pos], '\n') + 1
	prefix := strings.TrimSpace(src[ls:pos])
	return strings.HasPrefix(prefix, "//") || strings.HasPrefix(prefix, "#") || strings.HasPrefix(prefix, "*") || strings.HasPrefix(prefix, "/*")
}

func lineCol(src string, pos int) (int, int) {
	line := strings.Count(src[:pos], "\n") + 1
	col := pos - (strings.LastIndexByte(src[:pos], '\n') + 1) + 1
	return line, col
}

// snippet returns the matched lines with one line of context on each side.
func snippet(src string, line, endLine int) string {
	lines := strings.Split(src, "\n")
	from := max(1, line-1)
	to := min(len(lines), endLine+1)
	if to-from > 12 {
		to = from + 12
	}
	return strings.Join(lines[from-1:to], "\n")
}

// SnippetStart is the first line number included in a snippet.
func SnippetStart(line int) int { return max(1, line-1) }

// Entropy is the Shannon entropy (bits/char) of s.
func Entropy(s string) float64 {
	if s == "" {
		return 0
	}
	freq := map[rune]float64{}
	for _, r := range s {
		freq[r]++
	}
	n := float64(len([]rune(s)))
	var h float64
	for _, c := range freq {
		p := c / n
		h -= p * math.Log2(p)
	}
	return h
}

func secretValue(p *Pattern, text string) string {
	// For the generic rule the value is the last quoted string.
	if i := strings.LastIndexAny(text[:max(0, len(text)-1)], `"'`); i >= 0 && i < len(text)-1 {
		return text[i+1 : len(text)-1]
	}
	return text
}

func looksPlaceholder(v string) bool {
	l := strings.ToLower(v)
	for _, w := range []string{"changeme", "xxxx", "your_", "your-", "<", "${", "{{", "example", "placeholder", "redacted", "process.env", "os.environ"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// Redact masks a secret, keeping only a short prefix for identification.
func Redact(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 8 {
		return strings.Repeat("•", len(s))
	}
	keep := 6
	if strings.HasPrefix(s, "-----BEGIN") {
		return s
	}
	return s[:keep] + strings.Repeat("•", min(24, len(s)-keep))
}

func redactLines(snip, secret string) string {
	return strings.ReplaceAll(snip, secret, Redact(secret))
}

// UnifiedDiff renders a minimal unified diff for replacing src[start:end] with repl.
func UnifiedDiff(path, src string, start, end int, repl string) string {
	patched := src[:start] + repl + src[end:]
	oldLines := strings.Split(src, "\n")
	newLines := strings.Split(patched, "\n")
	first, _ := lineCol(src, start)
	last, _ := lineCol(src, end)
	delta := len(newLines) - len(oldLines)
	var b strings.Builder
	b.WriteString("--- a/" + path + "\n+++ b/" + path + "\n")
	b.WriteString("@@ line " + itoa(first) + " @@\n")
	for i := first; i <= last && i <= len(oldLines); i++ {
		b.WriteString("- " + oldLines[i-1] + "\n")
	}
	for i := first; i <= last+delta && i <= len(newLines); i++ {
		b.WriteString("+ " + newLines[i-1] + "\n")
	}
	return b.String()
}

// Patch applies a fix by exact text replacement at its first occurrence.
func Patch(src, original, replacement string) (string, bool) {
	i := strings.Index(src, original)
	if i < 0 {
		return src, false
	}
	return src[:i] + replacement + src[i+len(original):], true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}
