// Package report turns findings on a change into the outputs reviewers and
// CI systems consume: a verdict, a Markdown summary and SARIF 2.1.0. The
// server's PR reviews, the change-scan API and the CLI all share it.
package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/VITCS/super-couscous/backend/internal/engine"
)

// Item is a finding on changed lines plus the policy mode that applies to it.
type Item struct {
	engine.RawFinding
	Mode  string `json:"mode"`  // block | comment | monitor
	Level string `json:"level"` // failure | warning | notice
}

// NewItem fills Level from the mode.
func NewItem(f engine.RawFinding, mode string) Item {
	return Item{RawFinding: f, Mode: mode, Level: LevelFor(mode)}
}

// LevelFor maps a policy mode to a check-annotation level.
func LevelFor(mode string) string {
	switch mode {
	case "block":
		return "failure"
	case "comment":
		return "warning"
	}
	return "notice"
}

// Sort orders items most severe first, keeping the scan order otherwise.
func Sort(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		return engine.SeverityRank(items[i].Severity) < engine.SeverityRank(items[j].Severity)
	})
}

// Verdict is the overall result of a change: conclusion is "failure" when a
// blocking rule fired, otherwise "success".
func Verdict(items []Item) (conclusion, title string, blocking int) {
	for _, it := range items {
		if it.Mode == "block" {
			blocking++
		}
	}
	switch {
	case blocking > 0:
		return "failure", fmt.Sprintf("%d blocking issue(s) found", blocking), blocking
	case len(items) > 0:
		return "success", fmt.Sprintf("%d issue(s) found, none blocking", len(items)), 0
	}
	return "success", "No new security issues", 0
}

// Markdown is the summary shown on a check run, status or PR comment.
func Markdown(files, rules int, items []Item, excluded int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "BugSentry scanned **%d changed file(s)** with %d rules and reports issues only on lines added by this change.\n\n", files, rules)
	if len(items) > 0 {
		b.WriteString("| Severity | Issue | Location | Policy |\n|---|---|---|---|\n")
		for _, it := range items {
			fmt.Fprintf(&b, "| %s | %s | `%s:%d` | %s |\n", it.Severity, mdCell(it.Title), mdCell(it.Path), it.Line, it.Mode)
		}
	}
	if excluded > 0 {
		fmt.Fprintf(&b, "\n%d finding(s) were skipped because your team triaged them in BugSentry.\n", excluded)
	}
	return b.String()
}

func mdCell(s string) string { return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s) }

// ---------------- SARIF 2.1.0 ----------------

// SARIF is the subset of the SARIF 2.1.0 log BugSentry writes. GitHub code
// scanning, GitLab, Azure DevOps and most IDEs read it.
type SARIF struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version,omitempty"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID                   string         `json:"id"`
	Name                 string         `json:"name"`
	ShortDescription     sarifText      `json:"shortDescription"`
	FullDescription      sarifText      `json:"fullDescription"`
	HelpURI              string         `json:"helpUri,omitempty"`
	DefaultConfiguration map[string]any `json:"defaultConfiguration"`
	Properties           map[string]any `json:"properties"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	Properties          map[string]any    `json:"properties,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation struct {
		ArtifactLocation struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
		Region sarifRegion `json:"region"`
	} `json:"physicalLocation"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine"`
	EndLine     int `json:"endLine,omitempty"`
	StartColumn int `json:"startColumn,omitempty"`
}

// sarifLevel maps the check level to SARIF's error | warning | note.
func sarifLevel(level string) string {
	switch level {
	case "failure":
		return "error"
	case "warning":
		return "warning"
	}
	return "note"
}

// securitySeverity is the 0–10 score GitHub uses to bucket security alerts.
var securitySeverity = map[string]string{engine.SevCritical: "9.5", engine.SevHigh: "8.0", engine.SevMedium: "5.5", engine.SevLow: "3.0"}

// ToSARIF builds a SARIF log for the items.
func ToSARIF(version string, items []Item) SARIF {
	run := sarifRun{
		Tool:    sarifTool{Driver: sarifDriver{Name: "BugSentry", Version: version, InformationURI: "https://github.com/VITCS/super-couscous", Rules: []sarifRule{}}},
		Results: []sarifResult{},
	}
	index := map[string]int{}
	for _, it := range items {
		ri, ok := index[it.RuleID]
		if !ok {
			ri = len(run.Tool.Driver.Rules)
			index[it.RuleID] = ri
			tags := []string{"security", it.Product}
			if it.CWE != "" {
				tags = append(tags, "external/cwe/"+strings.ToLower(it.CWE))
			}
			if it.OWASP != "" {
				tags = append(tags, "owasp:"+it.OWASP)
			}
			rule := sarifRule{
				ID: it.RuleID, Name: it.Title,
				ShortDescription:     sarifText{it.Title},
				FullDescription:      sarifText{it.Message},
				DefaultConfiguration: map[string]any{"level": sarifLevel(it.Level)},
				Properties:           map[string]any{"tags": tags, "security-severity": securitySeverity[it.Severity], "precision": "high"},
			}
			if strings.HasPrefix(it.CWE, "CWE-") {
				rule.HelpURI = "https://cwe.mitre.org/data/definitions/" + strings.TrimPrefix(it.CWE, "CWE-") + ".html"
			}
			run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, rule)
		}
		var loc sarifLocation
		loc.PhysicalLocation.ArtifactLocation.URI = it.Path
		loc.PhysicalLocation.Region = sarifRegion{StartLine: max(1, it.Line), StartColumn: it.Column}
		if it.EndLine > it.Line {
			loc.PhysicalLocation.Region.EndLine = it.EndLine
		}
		res := sarifResult{
			RuleID: it.RuleID, RuleIndex: ri, Level: sarifLevel(it.Level),
			Message:             sarifText{it.Message},
			Locations:           []sarifLocation{loc},
			PartialFingerprints: map[string]string{"bugsentry/v1": it.Fingerprint},
			Properties:          map[string]any{"severity": it.Severity, "policy": it.Mode},
		}
		if it.Fix != nil && it.Fix.Replacement != "" {
			res.Message.Text += " Suggested fix: " + it.Fix.Replacement
		}
		run.Results = append(run.Results, res)
	}
	return SARIF{Schema: "https://json.schemastore.org/sarif-2.1.0.json", Version: "2.1.0", Runs: []sarifRun{run}}
}
