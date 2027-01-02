package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rboner/i-SCC/backend/internal/api"
	"github.com/rboner/i-SCC/backend/internal/eval"
	"github.com/rboner/i-SCC/backend/internal/evalrun"
	"github.com/rboner/i-SCC/backend/internal/segment"
	"github.com/rboner/i-SCC/backend/internal/store"
)

// evalPause is the wait before a brief is read again after the API failed. A
// test makes it shorter.
var evalPause = 20 * time.Second

// runEval measures the model with the cases, or only checks the cases.
//
// It works in a database of its own on the server of DATABASE_URL, and
// removes it at the end. The database of the application is not touched, and
// its stored answers are not read.
func runEval(ctx context.Context, getenv func(string) string, out io.Writer, ask bool) (err error) {
	cases, err := eval.Briefs()
	if err != nil {
		return err
	}
	apart, err := briefsApart(getenv("EVAL_APART"))
	if err != nil {
		return err
	}
	pool, remove, err := ownDatabase(ctx, getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, remove()) }()
	checked, err := checkCases(ctx, out, pool, cases, apart)
	if err != nil || !ask {
		return err
	}

	by, err := models(getenv, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	// The report holds every brief word for word, and the report of the mock
	// lies in the repository for whoever works on the prompt to read.
	if len(apart) > 0 && by.Mode.LLM != realMode {
		return errors.New("the briefs that are kept apart are measured with Claude only: the mock would write them into its report and say nothing about them")
	}
	limit, err := evalLimit(getenv("EVAL_MAX_USD"))
	if err != nil {
		return err
	}
	results := getenv("EVAL_OUT")
	if results == "" {
		return errors.New("EVAL_OUT is not set: the folder for the report and the raw answers")
	}
	before, err := lastReport(results, by.Mode.LLM)
	if err != nil {
		return err
	}
	folder := filepath.Join(results, folderOf(time.Now(), by.Mode.LLM))
	if err := os.Mkdir(folder, 0o755); err != nil {
		return fmt.Errorf("a folder for the results: %w", err)
	}
	// Each answer is on the disk before the next question: what was paid for
	// is kept, also when this program is stopped in the middle.
	raw, err := os.Create(filepath.Join(folder, "raw.jsonl"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, raw.Close()) }()
	encoder := json.NewEncoder(raw)
	encoder.SetEscapeHTML(false)

	cfg := evalConfig(by, limit)
	cfg.Keep = func(r evalrun.Raw) error { return encoder.Encode(r) }
	people := func(ctx context.Context, s segment.Segment) ([]int64, error) {
		return segment.Audience(ctx, pool, s, eval.AsOf)
	}
	texts := 0
	for _, b := range append(append([]eval.Brief{}, cases...), apart...) {
		if b.Table == eval.Answerable {
			texts += len(b.Channels)
		}
	}
	_, _ = fmt.Fprintf(out, "eval: %s answers, %d calls when none is corrected or asked again; it ends when they have cost %.2f USD\n", by.Mode.LLM, cfg.Runs*(len(cases)+len(apart))+texts, limit)
	report, err := evalrun.Run(ctx, by.Reader.Model, cfg, cases, apart, people, func(line string) { _, _ = fmt.Fprintln(out, line) })
	if err != nil {
		return err
	}
	report.Neighbours, report.Same = checked.Neighbours, checked.Same
	if err := writeReport(folder, report, before); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "eval: the report is in %s, after %d calls\n", folder, report.Calls)
	if report.Unfinished != "" {
		return fmt.Errorf("the run is not whole: %s", report.Unfinished)
	}
	return nil
}

// evalConfig is a run of this command: each brief is read three times. Only a
// real run is counted in money and ends at the limit.
func evalConfig(by api.Models, limit float64) evalrun.Config {
	return evalrun.Config{
		Real: by.Mode.LLM == realMode, Reader: by.Reader.Config, Writer: by.Author.Config,
		Runs: 3, MaxUSD: limit, Parallel: 3, Pause: evalPause, Limit: 3 * time.Minute,
	}
}

// briefsApart reads the briefs that are kept out of the repository. Without a
// folder there are none.
func briefsApart(folder string) ([]eval.Brief, error) {
	if folder == "" {
		return nil, nil
	}
	apart, err := eval.BriefsIn(os.DirFS(folder))
	if err != nil {
		return nil, fmt.Errorf("the briefs in %s: %w", folder, err)
	}
	// A wrong folder must not look like a run without them.
	if len(apart) == 0 {
		return nil, fmt.Errorf("there is no brief in %s: want files that end with .json", folder)
	}
	return apart, nil
}

// checkCases loads the customers of the cases and holds the cases against them.
// A wrong case is an error, and the model is not asked then.
func checkCases(ctx context.Context, out io.Writer, pool *pgxpool.Pool, cases, apart []eval.Brief) (eval.Checked, error) {
	if err := eval.Load(ctx, pool); err != nil {
		return eval.Checked{}, err
	}
	checked, err := eval.Check(ctx, pool, slices.Concat(cases, apart))
	if err != nil {
		return checked, err
	}
	for _, p := range checked.Problems {
		_, _ = fmt.Fprintln(out, "wrong case:", p)
	}
	if n := len(checked.Problems); n > 0 {
		return checked, fmt.Errorf("%d things are wrong with the cases, and the model was not asked", n)
	}
	_, _ = fmt.Fprintf(out, "eval: %d briefs and %d that were kept apart are in order, with %d neighbours of their rules, %d of them the same\n", len(cases), len(apart), checked.Neighbours, checked.Same)
	return checked, nil
}

// evalLimit is how much a run may cost, in dollars.
func evalLimit(value string) (float64, error) {
	if value == "" {
		return 10, nil
	}
	limit, err := strconv.ParseFloat(value, 64)
	if err != nil || !(limit > 0) {
		return 0, fmt.Errorf("EVAL_MAX_USD is %q, want a number above zero", value)
	}
	return limit, nil
}

func writeReport(folder string, report, before *evalrun.Report) error {
	whole, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	for name, content := range map[string]string{"report.md": report.Markdown(before), "texts.md": report.ToJudge(), "report.json": string(whole) + "\n"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// folderOf is the name of the folder of a run. It begins with its time, to the
// second: a run of the mock takes less than a minute, and the next may begin in
// the same one.
func folderOf(at time.Time, mode string) string {
	return at.UTC().Format("2006-01-02-150405") + "-" + mode
}

// lastReport returns the newest whole report of a mode in a folder, or nil.
// The names of the folders begin with their time. A run that ended early
// has not all the briefs, and those it lacks could not be compared.
func lastReport(folder, mode string) (*evalrun.Report, error) {
	names, err := filepath.Glob(filepath.Join(folder, "*-"+mode, "report.json"))
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Backward(names) { // Glob returns them in order
		content, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var r evalrun.Report
		if err := json.Unmarshal(content, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if r.Unfinished == "" {
			return &r, nil
		}
	}
	return nil, nil
}

// ownDatabase creates a database with the schema of this build on the server
// of an address, and returns how to remove it again.
func ownDatabase(ctx context.Context, address string) (*pgxpool.Pool, func() error, error) {
	if address == "" {
		return nil, nil, errors.New("DATABASE_URL is not set")
	}
	at, err := url.Parse(address)
	if err != nil {
		// The error of url.Parse repeats the address, with its password.
		return nil, nil, errors.New("DATABASE_URL is not a URL")
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return nil, nil, err
	}
	name := "scc_eval_" + hex.EncodeToString(random)
	server, err := pgx.Connect(ctx, address)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to the database: %w", err)
	}
	if _, err := server.Exec(ctx, "create database "+name); err != nil {
		_ = server.Close(ctx)
		return nil, nil, fmt.Errorf("create a database for the cases: %w", err)
	}
	var pool *pgxpool.Pool
	remove := func() error {
		// Also when the run was stopped, so not with its context.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if pool != nil {
			pool.Close()
		}
		_, err := server.Exec(ctx, "drop database "+name+" with (force)")
		if err != nil {
			err = fmt.Errorf("remove the database %s: %w", name, err)
		}
		return errors.Join(err, server.Close(ctx))
	}
	at.Path = "/" + name
	if pool, err = pgxpool.New(ctx, at.String()); err != nil {
		return nil, nil, errors.Join(errors.New("the address of the database for the cases"), remove())
	}
	conn, err := pool.Acquire(ctx)
	if err == nil {
		err = store.Migrate(ctx, conn.Conn())
		conn.Release()
	}
	if err != nil {
		return nil, nil, errors.Join(err, remove())
	}
	return pool, remove, nil
}
