package sqlite

import (
	"context"
	"fmt"

	"github.com/jhisse/spoor/internal/store"
)

func (s *Store) TraceTotals(ctx context.Context, q store.TraceQuery) (store.TraceTotals, error) {
	whereClause, args := traceWhere(q, false)
	t := store.TraceTotals{CacheWrites: map[string]int64{}}
	// Each trace is summed first: a model call that reports usage and has no
	// cost is counted only in a trace that has one, the others being counted
	// as uncosted.
	// #nosec G202 -- whereClause is built by traceWhere from placeholders only.
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(cost IS NULL), 0), SUM(cost),
		COALESCE(SUM(input), 0), COALESCE(SUM(output), 0), COALESCE(SUM(unknown), 0),
		COALESCE(SUM(CASE WHEN cost IS NOT NULL THEN unpriced END), 0)
		FROM (SELECT SUM(sp.cost_usd) cost, SUM(sp.input_tokens) input, SUM(sp.output_tokens) output,
			`+cacheUnknownSQL+` unknown, SUM(sp.kind = 'generation' AND sp.cost_usd IS NULL
				AND (sp.input_tokens > 0 OR sp.output_tokens > 0)) unpriced
			FROM traces t LEFT JOIN spans sp ON sp.trace_id = t.id `+whereClause+` GROUP BY t.id)`, args...).Scan(
		&t.Traces, &t.Uncosted, &t.CostUSD, &t.InputTokens, &t.OutputTokens, &t.CacheUnknown, &t.Unpriced)
	if err != nil {
		return t, fmt.Errorf("summing traces: %w", err)
	}
	type write struct {
		pattern string
		tokens  int64
	}
	// #nosec G202 -- as above.
	writes, err := queryAll(ctx, s.db, func(sc scanner) (w write, err error) { return w, sc.Scan(&w.pattern, &w.tokens) },
		`SELECT sp.price_pattern, SUM(sp.cache_write_tokens) FROM traces t JOIN spans sp ON sp.trace_id = t.id
		AND sp.price_pattern IS NOT NULL AND sp.cache_write_tokens IS NOT NULL `+whereClause+` GROUP BY sp.price_pattern`, args...)
	if err != nil {
		return t, fmt.Errorf("summing cache writes: %w", err)
	}
	for _, w := range writes {
		t.CacheWrites[w.pattern] = w.tokens
	}
	return t, nil
}
