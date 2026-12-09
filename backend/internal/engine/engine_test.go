package engine

import (
	"strings"
	"testing"
)

func compileAll(t *testing.T) []*Compiled {
	t.Helper()
	var out []*Compiled
	for _, r := range Builtin() {
		c, err := Compile(r)
		if err != nil {
			t.Fatalf("compile %s: %v", r.ID, err)
		}
		out = append(out, c)
	}
	return out
}

func ids(res Result) map[string]int {
	m := map[string]int{}
	for _, f := range res.Findings {
		m[f.RuleID]++
	}
	return m
}

func TestMetavariableEquality(t *testing.T) {
	p, err := CompilePattern(`$X == $X`)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(p.FindAll("if a == a {}")); got != 1 {
		t.Fatalf("want 1 match, got %d", got)
	}
	if got := len(p.FindAll("if a == b {}")); got != 0 {
		t.Fatalf("want 0 matches, got %d", got)
	}
}

func TestBuiltinRules(t *testing.T) {
	files := []File{
		{Path: "app/db.py", Content: "import yaml\ncur.execute(f\"SELECT * FROM users WHERE id={uid}\")\ncfg = yaml.load(data)\nh = hashlib.md5(pw)\n# eval(x) in a comment\nresult = eval(user_input)\n"},
		{Path: "web/routes.ts", Content: "const r = await db.query(`UPDATE orders SET refunded=${amount} WHERE id=${id}`);\nel.innerHTML = req.query.name;\nel.innerHTML = \"<b>ok</b>\";\nconst token = Math.random().toString(36);\n"},
		{Path: "main.go", Content: "rows, _ := db.Query(fmt.Sprintf(\"SELECT * FROM t WHERE id=%s\", id))\ncfg := &tls.Config{InsecureSkipVerify: true}\n"},
		{Path: "config.js", Content: "const aws = 'AKIAIOSFODNN7ABCDEFG';\nconst password = \"Tr0ub4dor&3xK9!\";\nconst apiKey = \"changeme-later\";\n"},
		{Path: "package.json", Content: `{"dependencies":{"lodash":"^4.17.15","minimist":"1.2.0","left-pad":"1.3.0"},"devDependencies":{"event-stream":"3.3.6"}}`},
		{Path: "index.js", Content: "const _ = require('lodash');\n"},
	}
	res := Scan(files, compileAll(t))
	got := ids(res)
	want := []string{"python.sqli.fstring-execute", "python.yaml-unsafe-load", "python.weak-hash-md5", "python.eval-exec",
		"js.sqli.template-literal", "js.dom-xss-innerhtml", "js.insecure-random-token", "go.sqli.sprintf", "go.tls-insecure-skip-verify",
		"secrets.aws-access-key", "secrets.generic-credential", "deps.CVE-2021-23337", "deps.CVE-2021-44906", "malware.npm.event-stream"}
	for _, w := range want {
		if got[w] == 0 {
			t.Errorf("expected finding for %s; got %v", w, got)
		}
	}
	if got["python.eval-exec"] != 1 {
		t.Errorf("comment should be skipped, eval-exec count = %d", got["python.eval-exec"])
	}
	if got["js.dom-xss-innerhtml"] != 1 {
		t.Errorf("literal innerHTML should be excluded, count = %d", got["js.dom-xss-innerhtml"])
	}
	if got["secrets.generic-credential"] != 1 {
		t.Errorf("placeholder secret should be ignored, count = %d", got["secrets.generic-credential"])
	}
	for _, f := range res.Findings {
		if f.Product == "secrets" && strings.Contains(f.Match, "AKIAIOSFODNN7ABCDEFG") {
			t.Errorf("secret not redacted: %s", f.Match)
		}
		if f.RuleID == "deps.CVE-2021-23337" && (f.Reachable == nil || !*f.Reachable) {
			t.Errorf("lodash should be reachable")
		}
		if f.RuleID == "deps.CVE-2021-44906" && (f.Reachable == nil || *f.Reachable) {
			t.Errorf("minimist should be unreachable")
		}
		if f.RuleID == "python.yaml-unsafe-load" && (f.Fix == nil || f.Fix.Replacement != "yaml.safe_load(data)") {
			t.Errorf("bad yaml fix: %+v", f.Fix)
		}
	}
}

func ruleByID(t *testing.T, id string) *Compiled {
	t.Helper()
	for _, r := range Builtin() {
		if r.ID == id {
			c, err := Compile(r)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
	}
	t.Fatalf("no rule %s", id)
	return nil
}

// pattern-not must only drop a match it fully describes: a literal that is just
// the first operand of a longer expression is still a finding.
func TestPatternNotNeedsTheWholeExpression(t *testing.T) {
	xss := ruleByID(t, "js.dom-xss-innerhtml")
	for src, want := range map[string]bool{
		`el.innerHTML = "<b>" + name + "</b>";`:    true,
		`el.innerHTML = '<i>' + user.bio;`:         true,
		"el.innerHTML = `<p>${x}</p>` + more;":     true,
		`el.innerHTML = "a" || fallback;`:          true,
		`el.innerHTML = "x".concat(input);`:        true,
		`el.innerHTML = user.bio;`:                 true,
		`el.innerHTML = "plain text";`:             false,
		`el.innerHTML = 'plain';`:                  false,
		`el.innerHTML = "plain" // trailing note`:  false,
		`el.innerHTML = "has \"escaped\" quotes";`: false,
	} {
		got := len(RunRule(xss, File{Path: "a.js", Content: src + "\n"})) > 0
		if got != want {
			t.Errorf("%s: finding=%v, want %v", src, got, want)
		}
	}
	shell := ruleByID(t, "python.subprocess-shell-true")
	if len(RunRule(shell, File{Path: "a.py", Content: "os.system(\"ls -l\")\n"})) != 0 {
		t.Error(`os.system("constant") should stay excluded`)
	}
	if len(RunRule(shell, File{Path: "a.py", Content: "os.system(\"rm \" + path)\n"})) != 1 {
		t.Error("os.system with concatenation should be reported")
	}
	ev := ruleByID(t, "js.eval")
	if ev != nil && len(RunRule(ev, File{Path: "a.js", Content: "eval(\"1 + 1\");\n"})) != 0 {
		t.Error(`eval("constant") should stay excluded`)
	}
}

// A quoted ellipsis is one string literal, never several.
func TestQuotedEllipsisIsOneLiteral(t *testing.T) {
	p, err := CompilePattern(`foo("...")`)
	if err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]bool{
		`foo("a")`:           true,
		`foo("")`:            true,
		`foo("a \" b")`:      true,
		`foo("a" + b + "c")`: false,
		`foo("a", "b")`:      false,
	} {
		if p.MatchesWhole(src) != want {
			t.Errorf("%s: MatchesWhole=%v, want %v", src, !want, want)
		}
	}
	if !p.Matches(`x = foo("a"); y = foo("b")`) {
		t.Error("unanchored matching should still find literals")
	}
}
