package scm

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMarkersAndCommands(t *testing.T) {
	if FingerprintOf("text\n\n"+Marker("abcdef0123456789abcdef01")) != "abcdef0123456789abcdef01" || FingerprintOf("no marker") != "" {
		t.Fatal("marker round trip")
	}
	cases := map[string]Command{
		"/bugsentry ignore input is validated upstream":                {"ignore", "input is validated upstream", "false_positive", 0},
		"/bugsentry fp scanner misreads the macro":                     {"ignore", "scanner misreads the macro", "false_positive", 0},
		"/bugsentry false-positive":                                    {"ignore", "", "false_positive", 0},
		"/bugsentry by-design admins may run shell commands here":      {"ignore", "admins may run shell commands here", "by_design", 0},
		"/bugsentry accepted-risk internal only, WAF in front":         {"ignore", "internal only, WAF in front", "accepted_risk", 90},
		"/bugsentry accepted-risk 30d: fix in INC-12":                  {"ignore", "fix in INC-12", "accepted_risk", 30},
		"/bugsentry accepted-risk 6 months vendor patch pending":       {"ignore", "vendor patch pending", "accepted_risk", 180},
		"/bugsentry accept-risk 1y legacy system":                      {"ignore", "legacy system", "accepted_risk", 365},
		"/bugsentry accepted-risk no-review sandbox only":              {"ignore", "sandbox only", "accepted_risk", 0},
		"/bugsentry accepted-risk 90 dollars of risk, approved by CFO": {"ignore", "90 dollars of risk, approved by CFO", "accepted_risk", 90},
		"Thanks!\n/BugSentry ignore-file test helper":                  {"ignore-file", "test helper", "false_positive", 0},
		"/bugsentry reopen":                                            {"reopen", "", "", 0},
	}
	for in, want := range cases {
		got, ok := ParseCommand(in)
		if !ok || got != want {
			t.Errorf("%q: got %+v %v", in, got, ok)
		}
	}
	for _, in := range []string{"please /bugsentry ignore", "/bugsentry delete everything", "bugsentry ignore"} {
		if _, ok := ParseCommand(in); ok {
			t.Errorf("%q should not parse", in)
		}
	}
}

func TestSplitUnifiedDiff(t *testing.T) {
	diff := "diff --git a/app.py b/app.py\nindex 1..2 100644\n--- a/app.py\n+++ b/app.py\n@@ -1,2 +1,3 @@\n import os\n+x = eval(y)\n keep\n" +
		"diff --git a/old.js b/old.js\ndeleted file mode 100644\n--- a/old.js\n+++ /dev/null\n@@ -1 +0,0 @@\n-eval(x)\n" +
		"diff --git a/new.go b/new.go\nnew file mode 100644\n--- /dev/null\n+++ b/new.go\n@@ -0,0 +1,2 @@\n+package x\n+// --- not a header\n"
	files := SplitUnifiedDiff(diff)
	if len(files) != 3 || files[0].Path != "app.py" || !files[1].Removed || files[2].Path != "new.go" {
		t.Fatalf("files: %+v", files)
	}
	if a := AddedLines(files[0].Patch); !a[2] || len(a) != 1 {
		t.Errorf("app.py added: %v", a)
	}
	if a := AddedLines(files[2].Patch); !a[1] || !a[2] || len(a) != 2 {
		t.Errorf("new.go added: %v", a)
	}
}

func TestSafeClientAndURLs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	if _, err := SafeClient(false).Get(srv.URL); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("loopback must be refused, got %v", err)
	}
	if _, err := SafeClient(true).Get(srv.URL); err != nil {
		t.Fatalf("allowPrivate should connect: %v", err)
	}
	if u, err := ValidateBaseURL("https://gitlab.example.com/", false); err != nil || u != "https://gitlab.example.com" {
		t.Fatalf("valid url: %v %v", u, err)
	}
	for _, bad := range []string{"http://gitlab.example.com", "gitlab.example.com", "https://u:p@gitlab.example.com", "ftp://x"} {
		if _, err := ValidateBaseURL(bad, false); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
