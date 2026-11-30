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
