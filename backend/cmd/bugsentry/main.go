// Command bugsentry scans a directory from the terminal or CI.
//
//	bugsentry scan [dir]                 scan locally with the built-in rules
//	bugsentry scan --upload [dir]        scan on the server (uses your org's rules,
//	                                     policies and memories) and record results
//	bugsentry diff [--base REF] [dir]    pull-request check for any git host or CI:
//	                                     scans only lines added since REF; with
//	                                     BUGSENTRY_TOKEN set it uses the server
//	                                     (POST /api/changes/scan). --format sarif|json|markdown
//
// Upload mode reads BUGSENTRY_TOKEN (an API token from Settings) and
// BUGSENTRY_URL (default http://localhost:8080).
// Exit code is 1 when blocking findings exist, so CI fails the build.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
)

const (
	reset = "\033[0m"
	bold  = "\033[1m"
	dim   = "\033[2m"
)

var sevColor = map[string]string{"critical": "\033[1;31m", "high": "\033[31m", "medium": "\033[33m", "low": "\033[36m"}

// version is set at build time (scripts/build.sh).
var version = "dev"

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "diff" {
		os.Exit(runDiff(os.Args[2:]))
	}
	if len(os.Args) < 2 || os.Args[1] != "scan" {
		fmt.Fprintln(os.Stderr, "usage:\n  bugsentry scan [--upload] [--project NAME] [--json] [dir]\n  bugsentry diff [--base REF] [--format text|json|sarif|markdown] [--output FILE] [--local] [dir]")
		os.Exit(2)
	}
	fsFlags := flag.NewFlagSet("scan", flag.ExitOnError)
	upload := fsFlags.Bool("upload", false, "scan on the BugSentry server and record results")
	project := fsFlags.String("project", "", "project name (default: directory name)")
	asJSON := fsFlags.Bool("json", false, "print findings as JSON")
	_ = fsFlags.Parse(os.Args[2:])
	dir := "."
	if fsFlags.NArg() > 0 {
		dir = fsFlags.Arg(0)
	}
	abs, _ := filepath.Abs(dir)
	if *project == "" {
		*project = filepath.Base(abs)
	}
	files, err := collect(abs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}

	var findings []engine.RawFinding
	var blocking int
	if *upload {
		findings, blocking, err = remoteScan(*project, files)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
	} else {
		var rules []*engine.Compiled
		for _, r := range engine.Builtin() {
			c, err := engine.Compile(r)
			if err == nil {
				rules = append(rules, c)
			}
		}
		res := engine.Scan(files, rules)
		findings = res.Findings
		for _, f := range findings {
			if f.Severity == engine.SevCritical || f.Product == "malware" {
				blocking++
			}
		}
		if !*asJSON {
			fmt.Printf("%sScanned %d files (%d lines) with %d rules in %dms%s\n\n", dim, res.Stats.Files, res.Stats.Lines, res.Stats.Rules, res.Stats.DurationMs, reset)
		}
	}

	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(findings)
	} else {
		print(findings)
		fmt.Printf("\n%s%d findings, %d blocking%s\n", bold, len(findings), blocking, reset)
	}
	if blocking > 0 {
		os.Exit(1)
	}
}

func collect(root string) ([]engine.File, error) {
	var out []engine.File
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && engine.Skip(rel+"/") {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			return nil
		}
		out = append(out, engine.File{Path: rel, Content: string(b)})
		return nil
	})
	return out, err
}

func remoteScan(project string, files []engine.File) ([]engine.RawFinding, int, error) {
	token := os.Getenv("BUGSENTRY_TOKEN")
	if token == "" {
		return nil, 0, fmt.Errorf("set BUGSENTRY_TOKEN to an API token from BugSentry settings")
	}
	base := strings.TrimRight(os.Getenv("BUGSENTRY_URL"), "/")
	if base == "" {
		base = "http://localhost:8080"
	}
	body, _ := json.Marshal(map[string]any{"project": project, "files": files})
	req, _ := http.NewRequest("POST", base+"/api/cli/scan", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, 0, fmt.Errorf("server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Scan struct {
			Blocking int `json:"blocking"`
		} `json:"scan"`
		Findings []engine.RawFinding `json:"findings"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, 0, err
	}
	return out.Findings, out.Scan.Blocking, nil
}

func print(findings []engine.RawFinding) {
	for _, f := range findings {
		c := sevColor[f.Severity]
		fmt.Printf("%s%-8s%s %s%s%s  %s:%d\n", c, strings.ToUpper(f.Severity), reset, bold, f.Title, reset, f.Path, f.Line)
		fmt.Printf("         %s%s%s\n", dim, f.RuleID, reset)
		fmt.Printf("         %s\n", f.Message)
		if f.Fix != nil {
			fmt.Printf("         fix: %s\n", f.Fix.Replacement)
		}
		fmt.Println()
	}
}
