package main

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jhisse/spoor/internal/store"
	"github.com/jhisse/spoor/internal/store/sqlite"
)

func TestRepriceDryRunThenReal(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "spoor.db")
	if err := sqlite.Migrate(dbPath); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	st, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	now := time.Now().UTC()
	model, in, out, cached, reported := "claude-sonnet-5", int64(1000), int64(10), int64(900), 0.5
	for _, name := range []string{"mine", "other"} {
		if err := st.MergeTrace(ctx, store.Trace{ID: name, Service: &name, Name: name, StartedAt: now, EndedAt: now, Status: store.StatusOK, CreatedAt: now}, true); err != nil {
			t.Fatalf("MergeTrace: %v", err)
		}
		base := store.Span{TraceID: name, Kind: store.SpanKindGeneration, StartedAt: now, EndedAt: now,
			Status: store.StatusOK, CreatedAt: now, Model: &model, InputTokens: &in, OutputTokens: &out}
		unpriced, old, kept := base, base, base
		unpriced.ID, unpriced.CacheReadTokens = "unpriced", &cached
		old.ID, old.StartedAt = "old", now.Add(-48*time.Hour)
		kept.ID, kept.CostUSD, kept.Metadata = "kept", &reported, []byte(`{"llm.cost.total": 0.5}`)
		for _, sp := range []store.Span{unpriced, old, kept} {
			if err := st.InsertSpan(ctx, sp); err != nil {
				t.Fatalf("InsertSpan: %v", err)
			}
		}
	}
	// Stored before spoor read Claude Code's cost_usd: spoor's cost and row,
	// and the sender's figure in metadata, which reprice applies.
	haiku, _ := store.MatchModelPrice(store.Prices(), "claude-haiku-4-5")
	lateModel, stale := "claude-haiku-4-5", 0.4
	if err := st.InsertSpan(ctx, store.Span{TraceID: "mine", ID: "late", Kind: store.SpanKindGeneration, StartedAt: now, EndedAt: now,
		Status: store.StatusOK, CreatedAt: now, Model: &lateModel, InputTokens: &in, OutputTokens: &out,
		CostUSD: &stale, PricePattern: &haiku.ModelPattern, Metadata: []byte(`{"cost_usd": 0.7}`)}); err != nil {
		t.Fatalf("InsertSpan: %v", err)
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := spoorReprice(t, dbPath, args...)
		if err != nil {
			t.Fatalf("reprice %v: %v\n%s", args, err, out)
		}
		return out
	}
	// priced lists the spans that have a cost, with the cache read tokens on file.
	priced := func() string {
		t.Helper()
		spans, err := st.QuerySpans(ctx, store.SpanQuery{})
		if err != nil {
			t.Fatalf("QuerySpans: %v", err)
		}
		var names []string
		for _, sp := range spans {
			if sp.CostUSD != nil {
				names = append(names, fmt.Sprintf("%s/%s(cache %d)", sp.TraceID, sp.ID, cacheRead(sp)))
			}
		}
		sort.Strings(names)
		return strings.Join(names, " ")
	}
	window := "--from=" + now.Add(-time.Hour).Format(time.RFC3339)
	const every = "mine/kept(cache 0) mine/late(cache 0) mine/old(cache 0) mine/unpriced(cache 900) other/kept(cache 0) other/old(cache 0) other/unpriced(cache 900)"

	for _, step := range []struct {
		args                   []string
		wantOutput, wantPriced string
	}{
		{[]string{"--service=mine", window, "--dry-run"}, "2 of 3 spans would change", "mine/kept(cache 0) mine/late(cache 0) other/kept(cache 0)"},
		// By model: how many spans, the dollars, and the price row before and after.
		{[]string{"--service=mine", window}, "2 of 3 spans changed; total cost $0.900000 -> $1.200480\n  claude-haiku-4-5: 1 spans, $0.400000 -> $0.700000; price row: " + haiku.ModelPattern + " -> reported by the sender\n",
			"mine/kept(cache 0) mine/late(cache 0) mine/unpriced(cache 900) other/kept(cache 0)"},
		{nil, "3 of 7 spans changed; total cost $1.700480 -> $1.705160\n  claude-sonnet-5: 3 spans, $0.000000 -> $0.004680; price row: no recorded row -> (?i)^((anthropic\\/)?claude-sonnet-5|", every},
		// Idempotent: a second run over the same table changes nothing and lists no model.
		{nil, "0 of 7 spans changed; total cost $1.705160 -> $1.705160\n\x00", every},
	} {
		if got := run(step.args...) + "\x00"; !strings.Contains(got, step.wantOutput) { // \x00 marks the end of the output
			t.Errorf("reprice %v printed %q, want it to contain %q", step.args, got, step.wantOutput)
		}
		if got := priced(); got != step.wantPriced {
			t.Errorf("after reprice %v, priced spans = %q, want %q", step.args, got, step.wantPriced)
		}
	}
}

func cacheRead(sp store.Span) int64 {
	if sp.CacheReadTokens == nil {
		return 0
	}
	return *sp.CacheReadTokens
}

// unpricedDB is a migrated file holding one claude-sonnet-5 span with no
// cost, closed so a test can change the file before running spoor on it.
func unpricedDB(t *testing.T) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "spoor.db")
	if err := sqlite.Migrate(dbPath); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	st, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()
	now, model, in := time.Now().UTC(), "claude-sonnet-5", int64(1000)
	if err := st.MergeTrace(t.Context(), store.Trace{ID: "t", Name: "t", StartedAt: now, EndedAt: now, Status: store.StatusOK, CreatedAt: now}, true); err != nil {
		t.Fatalf("MergeTrace: %v", err)
	}
	if err := st.InsertSpan(t.Context(), store.Span{TraceID: "t", ID: "s", Kind: store.SpanKindGeneration, StartedAt: now, EndedAt: now,
		Status: store.StatusOK, CreatedAt: now, Model: &model, InputTokens: &in}); err != nil {
		t.Fatalf("InsertSpan: %v", err)
	}
	return dbPath
}

func rawDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func spoorReprice(t *testing.T, dbPath string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(binPath, append([]string{"reprice"}, args...)...) // #nosec G204 -- the test's own binary and arguments
	cmd.Env = buildEnv([]string{"SPOOR_SQLITE_PATH=" + dbPath})
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// After an upgrade the file still holds the model_prices rows an older
// spoor loaded, here one pricing the model at $1 a token: reprice prices with
// the catalog of the binary that runs, not with that copy.
func TestRepriceUsesTheBinaryCatalog(t *testing.T) {
	dbPath := unpricedDB(t)
	db := rawDB(t, dbPath)
	if _, err := db.Exec(`DELETE FROM model_prices`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO model_prices VALUES ('^claude-sonnet-5$', 1, 1, NULL, NULL, NULL, '2020-01-01T00:00:00.000000000Z')`); err != nil {
		t.Fatal(err)
	}
	if out, err := spoorReprice(t, dbPath); err != nil {
		t.Fatalf("reprice: %v\n%s", err, out)
	}
	row, _ := store.MatchModelPrice(store.Prices(), "claude-sonnet-5")
	var cost float64
	if err := db.QueryRow(`SELECT cost_usd FROM spans WHERE id = 's'`).Scan(&cost); err != nil || math.Abs(cost-1000*row.InputPricePerToken) > 1e-12 {
		t.Errorf("cost of 1000 input tokens after reprice = %v (%v), want %v from the catalog, not the copy's $1,000", cost, err, 1000*row.InputPricePerToken)
	}
}

// A dry run opens the file read-only: a read-write open would switch this
// file to WAL (Open's DSN does), and a missing file stays missing.
func TestRepriceDryRunWritesNothing(t *testing.T) {
	dbPath := unpricedDB(t)
	// journalMode sets the mode when given one, and reads it, on a connection
	// closed again before spoor runs: an open one would keep WAL out.
	journalMode := func(set string) string {
		t.Helper()
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		q := `PRAGMA journal_mode`
		if set != "" {
			q += " = " + set
		}
		var m string
		if err := db.QueryRow(q).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if got := journalMode("DELETE"); got != "delete" {
		t.Fatalf("journal_mode = %q after setting DELETE", got)
	}
	if out, err := spoorReprice(t, dbPath, "--dry-run"); err != nil || !strings.Contains(out, "1 of 1 spans would change") {
		t.Errorf("reprice --dry-run: %v\n%s", err, out)
	}
	if got := journalMode(""); got != "delete" {
		t.Errorf("journal_mode after reprice --dry-run = %q, want the file left as it was (delete)", got)
	}
	missing := filepath.Join(t.TempDir(), "spoor.db")
	if out, err := spoorReprice(t, missing, "--dry-run"); err == nil {
		t.Errorf("reprice --dry-run on a missing file succeeded:\n%s", out)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("reprice --dry-run created %s (stat: %v)", missing, err)
	}
}

// The help names every attribute whose cost reprice applies as sent
// (otlp.Reprice).
func TestRepriceHelpNamesEveryReportedCost(t *testing.T) {
	out, err := spoorReprice(t, "", "-h")
	if err != nil {
		t.Fatalf("reprice -h: %v\n%s", err, out)
	}
	for _, key := range []string{"spoor.cost_usd", "llm.cost.total", "gen_ai.cost.total_cost", "Claude Code's cost_usd"} {
		if !strings.Contains(out, key) {
			t.Errorf("reprice -h does not name %s:\n%s", key, out)
		}
	}
}
