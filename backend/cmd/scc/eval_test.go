package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rboner/i-SCC/backend/internal/evalrun"
	"github.com/rboner/i-SCC/backend/internal/mockclaude"
	"github.com/rboner/i-SCC/backend/internal/testdb"
)

// forEval is what the command eval needs, with the mock to ask.
func forEval(t *testing.T) map[string]string {
	t.Helper()
	claude := httptest.NewServer(mockclaude.Handler(mockclaude.Marketing))
	t.Cleanup(claude.Close)
	return map[string]string{"DATABASE_URL": testdb.New(t), "LLM_MOCK_URL": claude.URL, "EVAL_OUT": t.TempDir()}
}

const heldOut = `{
  "name": "held-out", "kind": "plain", "table": "answerable", "why": "A test.",
  "brief": "Ankara'daki müşterilere %10 indirim, kod DENEME10.", "channels": ["sms", "email"],
  "offer": {"discount": "%10", "code": "DENEME10", "ends": ""},
  "customers": [2, 4], "reference": {"scope": "filtered", "rule": {"match": "all", "conditions": [{"id": "c1", "type": "attribute", "field": "city", "operator": "in", "values": ["Ankara"]}]}}
}`

// databases returns how many databases for the cases the server has.
func databases(t *testing.T, address string) int {
	t.Helper()
	var n int
	if err := testdb.Connect(t, address).QueryRow(context.Background(), "select count(*) from pg_database where datname like 'scc_eval_%'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The command from its settings to its files: a report, the sheet for a
// person, and every answer word for word. The database of the application is
// left as it was, and the one for the cases is gone.
func TestEval(t *testing.T) {
	settings := forEval(t)
	before := databases(t, settings["DATABASE_URL"])
	var out strings.Builder
	if err := run(context.Background(), []string{"eval"}, env(settings), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if n := databases(t, settings["DATABASE_URL"]); n != before {
		t.Errorf("%d databases for the cases are left, there were %d", n, before)
	}
	var tables int
	if err := testdb.Connect(t, settings["DATABASE_URL"]).QueryRow(context.Background(), "select count(*) from information_schema.tables where table_schema = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("the database of the application has %d tables of the eval, %v", tables, err)
	}
	folders, err := filepath.Glob(filepath.Join(settings["EVAL_OUT"], "*-[0-9][0-9][0-9][0-9][0-9][0-9]-mock"))
	if err != nil || len(folders) != 1 {
		t.Fatalf("the folders of the results: %v, %v", folders, err)
	}
	read := func(name string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(folders[0], name))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	report := read("report.md")
	for _, want := range []string{"**The mock answered.**", " of 5 briefs.**", " of 4 pairs.**", "rules are one step away"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not say %q", want)
		}
	}
	if !strings.Contains(read("texts.md"), "Judged by:") {
		t.Error("the sheet for a person is not one")
	}
	var whole evalrun.Report
	if err := json.Unmarshal([]byte(read("report.json")), &whole); err != nil || len(whole.Cases) != 14 || whole.Neighbours != 139 {
		t.Errorf("the report for the next run: %d cases, %d neighbours, %v", len(whole.Cases), whole.Neighbours, err)
	}
	lines := 0
	for scanner := bufio.NewScanner(strings.NewReader(read("raw.jsonl"))); scanner.Scan(); lines++ {
		var raw evalrun.Raw
		if err := json.Unmarshal(scanner.Bytes(), &raw); err != nil || raw.Text == "" {
			t.Errorf("a kept answer: %v, %v", raw, err)
		}
	}
	if lines != whole.Calls || lines < 42 {
		t.Errorf("%d answers were kept of %d calls, want at least three for each of 14 briefs", lines, whole.Calls)
	}
	// Said before the first call. The mock misses some, so it makes fewer.
	if !strings.Contains(out.String(), "eval: mock answers, 59 calls when none is corrected") || !strings.Contains(out.String(), "10.00 USD") {
		t.Errorf("what is said before: %s", out.String())
	}
	// The next run looks at this one.
	if last, err := lastReport(settings["EVAL_OUT"], "mock"); err != nil || last == nil || last.Calls != whole.Calls {
		t.Errorf("the report before the next one: %v, %v", last, err)
	}
	// A run that ended early is passed over: the briefs it lacks could not be compared.
	early := filepath.Join(settings["EVAL_OUT"], "9999-01-01-0000-mock")
	if err := os.Mkdir(early, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(early, "report.json"), []byte(`{"calls": 3, "unfinished": "the API"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if last, err := lastReport(settings["EVAL_OUT"], "mock"); err != nil || last == nil || last.Calls != whole.Calls {
		t.Errorf("after a run that ended early the report before the next one is %+v, %v", last, err)
	}
	if last, err := lastReport(settings["EVAL_OUT"], "real"); err != nil || last != nil {
		t.Errorf("a run of the mock is taken for one of Claude: %v, %v", last, err)
	}
}

// What is wrong is said before a call is paid for.
func TestEvalThatDoesNotStart(t *testing.T) {
	asked := false
	claude := httptest.NewServer(mockclaude.Handler(func(mockclaude.Request) mockclaude.Reply { asked = true; return mockclaude.Reply{Status: 500} }))
	t.Cleanup(claude.Close)
	folder := func(name, content string) string {
		at := t.TempDir()
		if name != "" {
			if err := os.WriteFile(filepath.Join(at, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return at
	}
	for what, c := range map[string]struct {
		change map[string]string
		says   string
	}{
		"no database":                              {map[string]string{"DATABASE_URL": ""}, "DATABASE_URL is not set"},
		"an address that is none":                  {map[string]string{"DATABASE_URL": "postgres://a:secret@b:port/"}, "DATABASE_URL is not a URL"},
		"an empty folder":                          {map[string]string{"EVAL_APART": folder("", "")}, "there is no brief in"},
		"a brief that is not JSON":                 {map[string]string{"EVAL_APART": folder("a.json", "{")}, "the briefs in"},
		"briefs that are kept apart, for the mock": {map[string]string{"EVAL_APART": folder("held-out.json", heldOut)}, "are measured with Claude only"},
		"a wrong brief":                            {map[string]string{"EVAL_APART": folder("held-out.json", strings.Replace(heldOut, "[2, 4]", "[1, 4]", 1))}, "1 things are wrong with the cases"},
		"a name that is taken":                     {map[string]string{"EVAL_APART": folder("plain-cities.json", strings.Replace(heldOut, "held-out", "plain-cities", 1))}, "1 things are wrong with the cases"},
		"real without a key":                       {map[string]string{"LLM_MODE": "real"}, "ANTHROPIC_API_KEY is not set"},
		"a limit that is none":                     {map[string]string{"EVAL_MAX_USD": "ten"}, "EVAL_MAX_USD"},
		"a limit of nothing":                       {map[string]string{"EVAL_MAX_USD": "0"}, "EVAL_MAX_USD"},
		"no folder for results":                    {map[string]string{"EVAL_OUT": ""}, "EVAL_OUT is not set"},
		"a folder that is missing":                 {map[string]string{"EVAL_OUT": filepath.Join(t.TempDir(), "not there")}, "a folder for the results"},
	} {
		settings := forEval(t)
		settings["LLM_MOCK_URL"] = claude.URL
		for name, value := range c.change {
			settings[name] = value
		}
		var out strings.Builder
		err := run(context.Background(), []string{"eval"}, env(settings), &out)
		if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v, want %q\n%s", what, err, c.says, out.String())
		}
	}
	if asked {
		t.Error("the model was asked")
	}
}

// A run that did not know that it is paid for would count no money, never stop
// at the limit, and say in its report that the mock answered. No call is made.
func TestAPaidRunKnowsThatItIsOne(t *testing.T) {
	for mode, vars := range map[string]map[string]string{
		realMode: {"LLM_MODE": realMode, "ANTHROPIC_API_KEY": "no-key"},
		mockMode: {"LLM_MODE": mockMode, "LLM_MOCK_URL": "http://127.0.0.1:1"},
	} {
		vars["CLAUDE_AUDIENCE_MODEL"], vars["CLAUDE_TEXT_MODEL"] = "a-reader", "a-writer"
		by, err := models(env(vars), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		cfg := evalConfig(by, 1.5)
		if cfg.Real != (mode == realMode) || cfg.MaxUSD != 1.5 || cfg.Runs != 3 || cfg.Reader.Model != "a-reader" || cfg.Writer.Model != "a-writer" {
			t.Errorf("%s: %+v", mode, cfg)
		}
	}
}

// The cases can be checked without anything to ask and without a folder.
func TestEvalCases(t *testing.T) {
	var out strings.Builder
	if err := run(context.Background(), []string{"eval-cases"}, env(map[string]string{"DATABASE_URL": testdb.New(t)}), &out); err != nil || !strings.Contains(out.String(), "14 briefs and 0 that were kept apart are in order, with 139 neighbours") {
		t.Errorf("%v\n%s", err, out.String())
	}
}

// A run that is not whole ends with an error, after its report is written.
func TestEvalThatIsNotWhole(t *testing.T) {
	settings := forEval(t)
	claude := httptest.NewServer(mockclaude.Handler(func(mockclaude.Request) mockclaude.Reply { return mockclaude.Reply{Status: 400} }))
	t.Cleanup(claude.Close)
	settings["LLM_MOCK_URL"] = claude.URL
	evalPause = 0
	var out strings.Builder
	err := run(context.Background(), []string{"eval"}, env(settings), &out)
	if err == nil || !strings.Contains(err.Error(), "the run is not whole") {
		t.Errorf("%v", err)
	}
	reports, _ := filepath.Glob(filepath.Join(settings["EVAL_OUT"], "*", "report.md"))
	if len(reports) != 1 {
		t.Fatalf("the reports: %v", reports)
	}
	if content, err := os.ReadFile(reports[0]); err != nil || !strings.Contains(string(content), "**This run is not whole:**") {
		t.Errorf("the report: %v", err)
	}
}

// Two runs of one minute have a folder each, and the later one comes last: that
// is how the report before the next one is found. An older folder has a name
// without seconds.
func TestTheFolderOfARun(t *testing.T) {
	at := time.Date(2026, 12, 31, 15, 23, 5, 0, time.UTC)
	names := []string{"2026-12-31-1523-real", folderOf(at, "real"), folderOf(at.Add(time.Second), "real"), folderOf(at.Add(time.Minute), "real")}
	if names[1] != "2026-12-31-152305-real" || !slices.IsSorted(names) || len(slices.Compact(slices.Clone(names))) != len(names) {
		t.Errorf("the folders: %q", names)
	}
}
