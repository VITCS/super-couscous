package engine

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Severity levels, most severe first.
const (
	SevCritical = "critical"
	SevHigh     = "high"
	SevMedium   = "medium"
	SevLow      = "low"
)

// SeverityRank orders severities for sorting (lower is more severe).
func SeverityRank(s string) int {
	switch s {
	case SevCritical:
		return 0
	case SevHigh:
		return 1
	case SevMedium:
		return 2
	default:
		return 3
	}
}

// Rule is a BugSentry detection rule.
type Rule struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Message      string   `json:"message"`
	Severity     string   `json:"severity"`
	Languages    []string `json:"languages"`          // "*" = any file
	Patterns     []string `json:"patterns,omitempty"` // pattern-either
	PatternRegex string   `json:"patternRegex,omitempty"`
	PatternNot   []string `json:"patternNot,omitempty"`
	Fix          string   `json:"fix,omitempty"`
	CWE          string   `json:"cwe,omitempty"`
	OWASP        string   `json:"owasp,omitempty"`
	Category     string   `json:"category"` // code | secrets
	MinEntropy   float64  `json:"minEntropy,omitempty"`
	Custom       bool     `json:"custom"`
	OrgID        string   `json:"orgId,omitempty"`
}

// Compiled is a rule ready to run.
type Compiled struct {
	Rule
	pats []*Pattern
	nots []*Pattern
}

// Compile validates and compiles a rule.
func Compile(r Rule) (*Compiled, error) {
	if r.ID == "" {
		return nil, fmt.Errorf("rule id is required")
	}
	if len(r.Patterns) == 0 && r.PatternRegex == "" {
		return nil, fmt.Errorf("rule %s: needs at least one pattern or a regex", r.ID)
	}
	c := &Compiled{Rule: r}
	for _, p := range r.Patterns {
		cp, err := CompilePattern(p)
		if err != nil {
			return nil, err
		}
		c.pats = append(c.pats, cp)
	}
	if r.PatternRegex != "" {
		cp, err := CompileRegex(r.PatternRegex)
		if err != nil {
			return nil, err
		}
		c.pats = append(c.pats, cp)
	}
	for _, p := range r.PatternNot {
		cp, err := CompilePattern(p)
		if err != nil {
			return nil, err
		}
		c.nots = append(c.nots, cp)
	}
	return c, nil
}

// Languages by file extension.
var extLang = map[string]string{
	".py": "python", ".js": "javascript", ".jsx": "javascript", ".mjs": "javascript", ".cjs": "javascript",
	".ts": "typescript", ".tsx": "typescript", ".go": "go", ".java": "java", ".rb": "ruby", ".php": "php",
}

// LanguageOf returns the language for a path, or "" if unknown.
func LanguageOf(path string) string { return extLang[strings.ToLower(filepath.Ext(path))] }

// AppliesTo reports whether the rule should run on a file in the given language.
func (c *Compiled) AppliesTo(lang string) bool {
	for _, l := range c.Languages {
		if l == "*" || l == lang || (l == "javascript" && lang == "typescript") {
			return true
		}
	}
	return false
}

// Builtin returns the bundled rule registry.
func Builtin() []Rule {
	return []Rule{
		// ---------- Python ----------
		{ID: "python.sqli.fstring-execute", Name: "SQL injection via f-string", Severity: SevCritical, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`$CUR.execute(f"...")`, `$CUR.execute(f'...')`, `$CUR.execute("..." % ...)`, `$CUR.execute("..." + $X)`, `$CUR.execute("...".format(...))`},
			Message:  "User-controlled data is formatted directly into a SQL string. Use parameterized queries (cursor.execute(sql, params)).", CWE: "CWE-89", OWASP: "A03:2021 Injection"},
		{ID: "python.eval-exec", Name: "Dynamic code execution", Severity: SevHigh, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`eval($X)`, `exec($X)`}, PatternNot: []string{`eval("...")`},
			Message: "eval/exec on non-constant input can run arbitrary code. Use ast.literal_eval for data or remove dynamic execution.", CWE: "CWE-95", OWASP: "A03:2021 Injection"},
		{ID: "python.subprocess-shell-true", Name: "OS command injection via shell", Severity: SevHigh, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`subprocess.$F(..., shell=True...)`, `os.system(...)`}, PatternNot: []string{`os.system("...")`},
			Message: "Commands run through a shell can be injected. Pass an argument list and shell=False.", CWE: "CWE-78", OWASP: "A03:2021 Injection"},
		{ID: "python.yaml-unsafe-load", Name: "Unsafe YAML load", Severity: SevHigh, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`yaml.load($X)`}, Fix: `yaml.safe_load($X)`,
			Message: "yaml.load without a safe Loader can construct arbitrary Python objects. Use yaml.safe_load.", CWE: "CWE-502", OWASP: "A08:2021 Software and Data Integrity Failures"},
		{ID: "python.pickle-loads", Name: "Insecure deserialization (pickle)", Severity: SevHigh, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`pickle.loads(...)`, `pickle.load(...)`},
			Message:  "Unpickling untrusted data executes code. Use JSON or a signed format.", CWE: "CWE-502", OWASP: "A08:2021 Software and Data Integrity Failures"},
		{ID: "python.weak-hash-md5", Name: "Weak hash (MD5/SHA1)", Severity: SevMedium, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`hashlib.md5($X)`}, Fix: `hashlib.sha256($X)`,
			Message: "MD5 is broken for security purposes. Use SHA-256 or a password hash such as bcrypt/argon2.", CWE: "CWE-328", OWASP: "A02:2021 Cryptographic Failures"},
		{ID: "python.requests-verify-false", Name: "TLS verification disabled", Severity: SevHigh, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`requests.$M(..., verify=False...)`},
			Message:  "verify=False disables certificate checks and allows man-in-the-middle attacks.", CWE: "CWE-295", OWASP: "A02:2021 Cryptographic Failures"},
		{ID: "python.flask-debug", Name: "Flask debug mode enabled", Severity: SevMedium, Languages: []string{"python"}, Category: "code",
			Patterns: []string{`$APP.run(..., debug=True...)`},
			Message:  "Debug mode exposes an interactive console that allows code execution. Disable it outside development.", CWE: "CWE-489", OWASP: "A05:2021 Security Misconfiguration"},

		// ---------- JavaScript / TypeScript ----------
		{ID: "js.sqli.template-literal", Name: "SQL injection via template literal", Severity: SevCritical, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{"$DB.query(`...${...}...`...)", "$DB.execute(`...${...}...`...)", `$DB.query("..." + $X...)`},
			Message:  "Request data is interpolated into SQL. Use placeholders ($1 / ?) and pass values separately.", CWE: "CWE-89", OWASP: "A03:2021 Injection"},
		{ID: "js.eval", Name: "Use of eval", Severity: SevHigh, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{`eval($X)`, `new Function(...)`}, PatternNot: []string{`eval("...")`},
			Message: "eval executes arbitrary code. Parse data with JSON.parse or restructure the logic.", CWE: "CWE-95", OWASP: "A03:2021 Injection"},
		{ID: "js.child-process-injection", Name: "OS command injection", Severity: SevCritical, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{"exec(`...${...}...`...)", "execSync(`...${...}...`...)", `exec("..." + $X...)`},
			Message:  "Untrusted input is concatenated into a shell command. Use execFile/spawn with an argument array.", CWE: "CWE-78", OWASP: "A03:2021 Injection"},
		{ID: "js.dom-xss-innerhtml", Name: "DOM XSS via innerHTML", Severity: SevHigh, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{`$EL.innerHTML = $X`, `document.write($X)`}, PatternNot: []string{`$EL.innerHTML = "..."`, `$EL.innerHTML = '...'`},
			Fix:     `$EL.textContent = $X`,
			Message: "Assigning untrusted data to innerHTML allows script injection. Use textContent or a sanitizer.", CWE: "CWE-79", OWASP: "A03:2021 Injection"},
		{ID: "js.express-reflected-xss", Name: "Reflected XSS in response", Severity: SevHigh, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{`$RES.send(req.query.$X)`, `$RES.send(req.params.$X)`, `$RES.send(req.body.$X)`},
			Message:  "Request input is written into the response unescaped. Encode output or use a template engine with auto-escaping.", CWE: "CWE-79", OWASP: "A03:2021 Injection"},
		{ID: "js.open-redirect", Name: "Open redirect", Severity: SevMedium, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{`$RES.redirect(req.query.$X)`, `$RES.redirect(req.params.$X)`},
			Message:  "Redirect target comes from the request. Validate against an allowlist of internal paths.", CWE: "CWE-601", OWASP: "A01:2021 Broken Access Control"},
		{ID: "js.weak-hash", Name: "Weak hash algorithm", Severity: SevMedium, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{`crypto.createHash("md5")`, `crypto.createHash('md5')`, `crypto.createHash("sha1")`, `crypto.createHash('sha1')`},
			Fix:      `crypto.createHash("sha256")`,
			Message:  "MD5/SHA-1 are not collision resistant. Use SHA-256, or bcrypt/argon2 for passwords.", CWE: "CWE-328", OWASP: "A02:2021 Cryptographic Failures"},
		{ID: "js.insecure-random-token", Name: "Insecure randomness for secrets", Severity: SevMedium, Languages: []string{"javascript"}, Category: "code",
			PatternRegex: `(?i)\b\w*(token|secret|password|nonce|key)\w*\s*=\s*Math\.random\(`,
			Message:      "Math.random is predictable. Use crypto.randomBytes or crypto.randomUUID for security values.", CWE: "CWE-338", OWASP: "A02:2021 Cryptographic Failures"},
		{ID: "js.jwt-none-alg", Name: "JWT verified without algorithm pinning", Severity: SevHigh, Languages: []string{"javascript"}, Category: "code",
			Patterns: []string{`jwt.decode($T)`},
			Message:  "jwt.decode does not verify signatures. Use jwt.verify with an explicit algorithms list.", CWE: "CWE-347", OWASP: "A07:2021 Identification and Authentication Failures"},

		// ---------- Go ----------
		{ID: "go.sqli.sprintf", Name: "SQL injection via fmt.Sprintf", Severity: SevCritical, Languages: []string{"go"}, Category: "code",
			Patterns: []string{`$DB.Query(fmt.Sprintf(...)`, `$DB.Exec(fmt.Sprintf(...)`, `$DB.QueryRow(fmt.Sprintf(...)`},
			Message:  "SQL built with fmt.Sprintf is injectable. Use placeholders: db.Query(\"... WHERE id = $1\", id).", CWE: "CWE-89", OWASP: "A03:2021 Injection"},
		{ID: "go.tls-insecure-skip-verify", Name: "TLS InsecureSkipVerify", Severity: SevHigh, Languages: []string{"go"}, Category: "code",
			Patterns: []string{`InsecureSkipVerify: true`}, Fix: `InsecureSkipVerify: false`,
			Message: "Certificate verification is disabled. Remove InsecureSkipVerify or pin a CA pool.", CWE: "CWE-295", OWASP: "A02:2021 Cryptographic Failures"},
		{ID: "go.weak-hash-md5", Name: "Weak hash (crypto/md5)", Severity: SevMedium, Languages: []string{"go"}, Category: "code",
			Patterns: []string{`md5.New()`, `md5.Sum(...)`},
			Message:  "MD5 is not suitable for security. Use crypto/sha256.", CWE: "CWE-328", OWASP: "A02:2021 Cryptographic Failures"},
		{ID: "go.exec-shell", Name: "Shell command execution", Severity: SevHigh, Languages: []string{"go"}, Category: "code",
			Patterns: []string{`exec.Command("sh", "-c", ...)`, `exec.Command("bash", "-c", ...)`},
			Message:  "Running input through sh -c allows command injection. Call the binary directly with separate args.", CWE: "CWE-78", OWASP: "A03:2021 Injection"},

		// ---------- Java ----------
		{ID: "java.sqli.concat", Name: "SQL injection via string concatenation", Severity: SevCritical, Languages: []string{"java"}, Category: "code",
			Patterns: []string{`$S.executeQuery("..." + $X...)`, `$S.executeUpdate("..." + $X...)`},
			Message:  "Use PreparedStatement with ? placeholders instead of concatenating input.", CWE: "CWE-89", OWASP: "A03:2021 Injection"},

		// ---------- Secrets (any file) ----------
		{ID: "secrets.aws-access-key", Name: "AWS access key ID", Severity: SevCritical, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `\b(AKIA|ASIA)[0-9A-Z]{16}\b`, Message: "An AWS access key is committed to source. Revoke it in IAM and load credentials from the environment.", CWE: "CWE-798"},
		{ID: "secrets.github-token", Name: "GitHub token", Severity: SevCritical, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `\bgh[pousr]_[A-Za-z0-9]{36,}\b`, Message: "A GitHub token is committed to source. Revoke it and use a secrets manager.", CWE: "CWE-798"},
		{ID: "secrets.stripe-live-key", Name: "Stripe live secret key", Severity: SevCritical, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `\b(sk|rk)_live_[0-9a-zA-Z]{24,}\b`, Message: "A live Stripe key is committed. Roll it in the Stripe dashboard.", CWE: "CWE-798"},
		{ID: "secrets.slack-token", Name: "Slack token", Severity: SevHigh, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `\bxox[baprs]-[0-9A-Za-z-]{10,}\b`, Message: "A Slack token is committed. Revoke it from the Slack app settings.", CWE: "CWE-798"},
		{ID: "secrets.google-api-key", Name: "Google API key", Severity: SevHigh, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `\bAIza[0-9A-Za-z\-_]{35}\b`, Message: "A Google API key is committed. Restrict or rotate it in Google Cloud.", CWE: "CWE-798"},
		{ID: "secrets.private-key", Name: "Private key", Severity: SevCritical, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `-----BEGIN (RSA |EC |OPENSSH |DSA |PGP )?PRIVATE KEY( BLOCK)?-----`, Message: "A private key is committed. Treat it as compromised and replace it.", CWE: "CWE-321"},
		{ID: "secrets.generic-credential", Name: "Hardcoded credential", Severity: SevHigh, Languages: []string{"*"}, Category: "secrets",
			PatternRegex: `(?i)\b[\w-]*(password|passwd|pwd|secret|api_?key|access_?token|auth_?token)[\w-]*["']?\s*[:=]\s*["']([^"'\s]{8,})["']`,
			MinEntropy:   3.0, Message: "A credential-looking value is hardcoded. Move it to environment variables or a vault.", CWE: "CWE-798"},
	}
}
