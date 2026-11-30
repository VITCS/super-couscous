// Package engine implements BugSentry's scanners: a Semgrep-style pattern
// matcher for code, regex+entropy secret detection, and dependency checks.
package engine

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Metavariables follow the familiar convention: $ followed by uppercase.
var metaRe = regexp.MustCompile(`^\$[A-Z_][A-Z0-9_]*`)

// exprRe is what a metavariable can bind to: an identifier/member chain with
// optional index and one level of call parentheses, a string literal, or a number.
const exprRe = `(?:[A-Za-z_][\w.]*(?:\[[^\]\n]*\])*(?:\([^()\n]*\))?|"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|` + "`[^`]*`" + `|\d+(?:\.\d+)?)`

// ellipsisRe matches "anything" lazily, bounded so a match cannot run away.
const ellipsisRe = `(?s:.{0,800}?)`

// Pattern is a compiled code pattern or raw regex.
type Pattern struct {
	Source string
	re     *regexp.Regexp
	groups map[string][]string // metavariable -> capture group names (one per occurrence)
}

// Match is one pattern hit inside a source string.
type Match struct {
	Start, End int
	Vars       map[string]string
}

func isWord(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// CompilePattern turns a code pattern such as `$DB.query(f"...")` into a regex.
//   - `$NAME` binds an expression; repeated names must bind equal text.
//   - `...` matches any sequence (bounded).
//   - Whitespace is flexible.
func CompilePattern(p string) (*Pattern, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return nil, fmt.Errorf("pattern is empty")
	}
	var b strings.Builder
	b.WriteString("(?m)")
	if isWord(p[0]) {
		b.WriteString(`\b`)
	}
	groups := map[string][]string{}
	counter := map[string]int{}
	for i := 0; i < len(p); {
		switch {
		case strings.HasPrefix(p[i:], "..."):
			b.WriteString(ellipsisRe)
			i += 3
		case p[i] == '$' && metaRe.MatchString(p[i:]):
			m := metaRe.FindString(p[i:])
			name := m[1:]
			counter[name]++
			g := fmt.Sprintf("%s__%d", name, counter[name])
			groups[name] = append(groups[name], g)
			b.WriteString("(?P<" + g + ">" + exprRe + ")")
			i += len(m)
		case isSpace(p[i]):
			j := i
			for j < len(p) && isSpace(p[j]) {
				j++
			}
			if i > 0 && j < len(p) && isWord(p[i-1]) && isWord(p[j]) {
				b.WriteString(`\s+`)
			} else {
				b.WriteString(`\s*`)
			}
			i = j
		default:
			b.WriteString(regexp.QuoteMeta(string(p[i])))
			// allow optional whitespace around punctuation, as code formatting varies
			if !isWord(p[i]) && i+1 < len(p) && !isSpace(p[i+1]) && !strings.HasPrefix(p[i+1:], "...") {
				if p[i] == '(' || p[i] == ',' || p[i] == '[' || p[i] == '{' || p[i] == '=' || p[i] == ':' {
					b.WriteString(`\s*`)
				}
			}
			i++
		}
	}
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, fmt.Errorf("pattern %q: %w", p, err)
	}
	return &Pattern{Source: p, re: re, groups: groups}, nil
}

// CompileRegex wraps a raw regular expression as a Pattern.
func CompileRegex(raw string) (*Pattern, error) {
	re, err := regexp.Compile("(?m)" + raw)
	if err != nil {
		return nil, fmt.Errorf("regex %q: %w", raw, err)
	}
	return &Pattern{Source: raw, re: re, groups: map[string][]string{}}, nil
}

// FindAll returns all matches, enforcing metavariable equality.
func (p *Pattern) FindAll(src string) []Match {
	idx := p.re.FindAllStringSubmatchIndex(src, -1)
	names := p.re.SubexpNames()
	var out []Match
outer:
	for _, loc := range idx {
		vars := map[string]string{}
		byGroup := map[string]string{}
		for gi, name := range names {
			if name == "" || loc[2*gi] < 0 {
				continue
			}
			byGroup[name] = src[loc[2*gi]:loc[2*gi+1]]
		}
		for meta, gs := range p.groups {
			first := strings.TrimSpace(byGroup[gs[0]])
			for _, g := range gs[1:] {
				if strings.TrimSpace(byGroup[g]) != first {
					continue outer
				}
			}
			vars[meta] = first
		}
		out = append(out, Match{Start: loc[0], End: loc[1], Vars: vars})
	}
	return out
}

// Matches reports whether the pattern matches anywhere in src.
func (p *Pattern) Matches(src string) bool { return len(p.FindAll(src)) > 0 }

// ApplyFix substitutes metavariables into a fix template.
func ApplyFix(template string, vars map[string]string) string {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	// longest first so $XY is not clobbered by $X
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	out := template
	for _, k := range keys {
		out = strings.ReplaceAll(out, "$"+k, vars[k])
	}
	return out
}
