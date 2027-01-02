// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/analytics/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const insertEventSQL = `
INSERT INTO analytics.events (
    occurred_at, service, route_class, outcome, status, latency_ms, bytes,
    source, launcher_version, channel, platform, arch, package_kind, priority,
    user_agent, client_ip, user_agent_class, ip_hash_daily, install_id_hash,
    inconsistent, inconsistency_reasons, request_id, upstream, error_code,
    ingested_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
    $17, $18, $19, $20, $21::jsonb, $22, $23, $24, $25
)`

const upsertRollupSQL = `
INSERT INTO analytics.daily_rollups (
    day, service, route_class, outcome, source, launcher_version, channel,
    platform, arch, package_kind, user_agent_class, requests, failures, bytes,
    inconsistent_requests, latency_sum_ms, latency_count
) VALUES (
    $1::text::date, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 1, $12, $13,
    $14, $15, $16
)
ON CONFLICT (
    day, service, route_class, outcome, source, launcher_version, channel,
    platform, arch, package_kind, user_agent_class
) DO UPDATE SET
    requests = analytics.daily_rollups.requests + EXCLUDED.requests,
    failures = analytics.daily_rollups.failures + EXCLUDED.failures,
    bytes = analytics.daily_rollups.bytes + EXCLUDED.bytes,
    inconsistent_requests = analytics.daily_rollups.inconsistent_requests + EXCLUDED.inconsistent_requests,
    latency_sum_ms = analytics.daily_rollups.latency_sum_ms + EXCLUDED.latency_sum_ms,
    latency_count = analytics.daily_rollups.latency_count + EXCLUDED.latency_count`

const upsertFailureSQL = `
INSERT INTO analytics.daily_failure_rollups (day, route_class, error_code, failures)
VALUES ($1::text::date, $2, $3, 1)
ON CONFLICT (day, route_class, error_code) DO UPDATE SET
    failures = analytics.daily_failure_rollups.failures + 1`

const insertEgressSQL = `
INSERT INTO analytics.daily_egress_ips (day, route_class, ip_hash)
VALUES ($1::text::date, $2, $3)
ON CONFLICT DO NOTHING`

const upsertTrafficSQL = `
INSERT INTO analytics.traffic_5m (bucket_start, ip_hash, requests)
VALUES ($1, $2, 1)
ON CONFLICT (bucket_start, ip_hash) DO UPDATE SET
    requests = analytics.traffic_5m.requests + 1`

const rawEventColumns = `
id, occurred_at, service, route_class, outcome, status, latency_ms, bytes,
source, launcher_version, channel, platform, arch, package_kind, priority,
user_agent, client_ip, user_agent_class, COALESCE(ip_hash_daily, ''),
COALESCE(install_id_hash, ''), inconsistent, inconsistency_reasons, request_id,
upstream, error_code, ingested_at`

// PostgresStore is the pgx-backed Store implementation. It stores all data in
// the analytics schema.
type PostgresStore struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

var _ Store = (*PostgresStore)(nil)

// NewPostgresStore connects to PostgreSQL using dsn. The caller is expected
// to run Migrate before serving traffic.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	if dsn == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &PostgresStore{pool: pool, now: time.Now}, nil
}

// Ping checks database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Close releases the connection pool.
func (s *PostgresStore) Close() { s.pool.Close() }

// IngestEvents inserts raw events and applies all rollup upserts in one
// transaction.
func (s *PostgresStore) IngestEvents(ctx context.Context, events []domain.Event) error {
	if len(events) == 0 {
		return nil
	}
	ingestedAt := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &pgx.Batch{}
	queued := 0
	for _, e := range events {
		reasons := e.InconsistencyReasons
		if reasons == nil {
			reasons = []string{}
		}
		reasonsJSON, err := json.Marshal(reasons)
		if err != nil {
			return fmt.Errorf("marshal inconsistency reasons: %w", err)
		}
		day := e.OccurredAt.UTC().Format(dateLayout)
		failures := int64(0)
		if domain.IsFailureOutcome(e.Outcome) {
			failures = 1
		}
		inconsistent := int64(0)
		if e.Inconsistent {
			inconsistent = 1
		}
		var latencySum, latencyCount int64
		if e.LatencyMS != nil {
			latencySum = int64(roundLatency(*e.LatencyMS))
			latencyCount = 1
		}
		var statusArg any
		if e.Status != nil {
			statusArg = *e.Status
		}
		var latencyArg any
		if e.LatencyMS != nil {
			latencyArg = *e.LatencyMS
		}
		var ipHashArg any
		if e.IPHashDaily != "" {
			ipHashArg = e.IPHashDaily
		}
		var installHashArg any
		if e.InstallIDHash != "" {
			installHashArg = e.InstallIDHash
		}

		batch.Queue(insertEventSQL,
			e.OccurredAt.UTC(), e.Service, e.RouteClass, e.Outcome, statusArg, latencyArg,
			e.Bytes, e.Source, e.LauncherVersion, e.Channel, e.Platform, e.Arch,
			e.PackageKind, e.Priority, e.UserAgent, e.ClientIP, e.UserAgentClass,
			ipHashArg, installHashArg, e.Inconsistent, string(reasonsJSON), e.RequestID,
			e.Upstream, e.ErrorCode, ingestedAt,
		)
		queued++

		batch.Queue(upsertRollupSQL,
			day, e.Service, e.RouteClass, e.Outcome, e.Source, e.LauncherVersion,
			e.Channel, e.Platform, e.Arch, e.PackageKind, e.UserAgentClass,
			failures, e.Bytes, inconsistent, latencySum, latencyCount,
		)
		queued++

		if failures == 1 {
			batch.Queue(upsertFailureSQL, day, e.RouteClass, failureCode(e))
			queued++
		}
		if e.IPHashDaily != "" {
			batch.Queue(insertEgressSQL, day, e.RouteClass, e.IPHashDaily)
			queued++
		}
		batch.Queue(upsertTrafficSQL, e.OccurredAt.UTC().Truncate(domain.TrafficInterval), e.IPHashDaily)
		queued++
	}

	br := tx.SendBatch(ctx, batch)
	for i := 0; i < queued; i++ {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return fmt.Errorf("ingest batch: %w", err)
		}
	}
	if err := br.Close(); err != nil {
		return fmt.Errorf("close ingest batch: %w", err)
	}
	return tx.Commit(ctx)
}

// RouteClassAggregates sums rollups per route class over the inclusive UTC day
// range.
func (s *PostgresStore) RouteClassAggregates(ctx context.Context, q RangeQuery) ([]OverviewRow, error) {
	where := "day >= $1::text::date AND day <= $2::text::date"
	args := []any{q.fromDate(), q.toDate()}
	if q.RouteClass != "" {
		where += " AND route_class = $3"
		args = append(args, q.RouteClass)
	}
	query := `
SELECT route_class,
       COALESCE(SUM(requests), 0)::bigint,
       COALESCE(SUM(failures), 0)::bigint,
       COALESCE(SUM(bytes), 0)::bigint,
       COALESCE(SUM(inconsistent_requests), 0)::bigint
FROM analytics.daily_rollups
WHERE ` + where + `
GROUP BY route_class
ORDER BY route_class ASC`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OverviewRow, 0)
	for rows.Next() {
		var row OverviewRow
		if err := rows.Scan(&row.RouteClass, &row.Requests, &row.Failures, &row.Bytes, &row.InconsistentRequests); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// LatencyPercentiles computes p50/p95 latency over retained raw events in the
// inclusive UTC day range.
func (s *PostgresStore) LatencyPercentiles(ctx context.Context, q RangeQuery) (map[string]LatencySummary, error) {
	from := dayOf(q.FromDay)
	to := dayOf(q.ToDay).AddDate(0, 0, 1)
	where := "occurred_at >= $1 AND occurred_at < $2 AND latency_ms IS NOT NULL"
	args := []any{from, to}
	if q.RouteClass != "" {
		where += " AND route_class = $3"
		args = append(args, q.RouteClass)
	}
	query := `
SELECT route_class,
       percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms),
       percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)
FROM analytics.events
WHERE ` + where + `
GROUP BY route_class`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]LatencySummary)
	for rows.Next() {
		var class string
		var p50, p95 float64
		if err := rows.Scan(&class, &p50, &p95); err != nil {
			return nil, err
		}
		out[class] = LatencySummary{P50MS: p50, P95MS: p95}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Breakdown groups requests by a client dimension over the inclusive UTC day
// range.
func (s *PostgresStore) Breakdown(ctx context.Context, q BreakdownQuery) ([]BreakdownRow, error) {
	column, ok := domain.DimensionColumn[q.Dimension]
	if !ok {
		return nil, fmt.Errorf("unknown dimension %q", q.Dimension)
	}
	where := "day >= $1::text::date AND day <= $2::text::date"
	args := []any{q.fromDate(), q.toDate()}
	if q.RouteClass != "" {
		where += " AND route_class = $3"
		args = append(args, q.RouteClass)
	}
	query := fmt.Sprintf(`
SELECT %s AS value, COALESCE(SUM(requests), 0)::bigint AS total
FROM analytics.daily_rollups
WHERE %s
GROUP BY %s
ORDER BY total DESC, %s ASC`, column, where, column, column)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BreakdownRow, 0)
	for rows.Next() {
		var row BreakdownRow
		if err := rows.Scan(&row.Value, &row.Requests); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// FailureCounts returns failure counts grouped by route class and error code.
func (s *PostgresStore) FailureCounts(ctx context.Context, q RangeQuery) ([]FailureRow, error) {
	where := "day >= $1::text::date AND day <= $2::text::date"
	args := []any{q.fromDate(), q.toDate()}
	if q.RouteClass != "" {
		where += " AND route_class = $3"
		args = append(args, q.RouteClass)
	}
	query := `
SELECT route_class, error_code, COALESCE(SUM(failures), 0)::bigint AS total
FROM analytics.daily_failure_rollups
WHERE ` + where + `
GROUP BY route_class, error_code
ORDER BY total DESC, route_class ASC, error_code ASC`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FailureRow, 0)
	for rows.Next() {
		var row FailureRow
		if err := rows.Scan(&row.RouteClass, &row.Code, &row.Count); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ActiveDaily builds the per-day activity series for every UTC day in the
// inclusive range, including days without data.
func (s *PostgresStore) ActiveDaily(ctx context.Context, q RangeQuery) ([]ActiveRow, error) {
	from, to := q.fromDate(), q.toDate()
	ipsByDay := make(map[string]int64)
	ipRows, err := s.pool.Query(ctx, `
SELECT day::text, COUNT(DISTINCT ip_hash)::bigint
FROM analytics.daily_egress_ips
WHERE day >= $1::text::date AND day <= $2::text::date
GROUP BY day`, from, to)
	if err != nil {
		return nil, err
	}
	for ipRows.Next() {
		var day string
		var count int64
		if err := ipRows.Scan(&day, &count); err != nil {
			ipRows.Close()
			return nil, err
		}
		ipsByDay[day] = count
	}
	if err := ipRows.Err(); err != nil {
		ipRows.Close()
		return nil, err
	}
	ipRows.Close()

	type counts struct{ check, download, security int64 }
	reqByDay := make(map[string]*counts)
	reqRows, err := s.pool.Query(ctx, `
SELECT day::text, route_class, COALESCE(SUM(requests), 0)::bigint
FROM analytics.daily_rollups
WHERE day >= $1::text::date AND day <= $2::text::date
  AND route_class IN ('update_check', 'download_resolve', 'download_fetch', 'security_fetch')
GROUP BY day, route_class`, from, to)
	if err != nil {
		return nil, err
	}
	for reqRows.Next() {
		var day, class string
		var requests int64
		if err := reqRows.Scan(&day, &class, &requests); err != nil {
			reqRows.Close()
			return nil, err
		}
		c := reqByDay[day]
		if c == nil {
			c = &counts{}
			reqByDay[day] = c
		}
		switch class {
		case domain.RouteUpdateCheck:
			c.check += requests
		case domain.RouteDownloadResolve, domain.RouteDownloadFetch:
			c.download += requests
		case domain.RouteSecurityFetch:
			c.security += requests
		}
	}
	if err := reqRows.Err(); err != nil {
		reqRows.Close()
		return nil, err
	}
	reqRows.Close()

	fromDay, toDay := dayOf(q.FromDay), dayOf(q.ToDay)
	out := make([]ActiveRow, 0, int(toDay.Sub(fromDay)/(24*time.Hour))+1)
	for d := fromDay; !d.After(toDay); d = d.AddDate(0, 0, 1) {
		date := d.Format(dateLayout)
		row := ActiveRow{Date: date, DistinctEgressIPs: ipsByDay[date]}
		if c := reqByDay[date]; c != nil {
			row.CheckRequests = c.check
			row.DownloadRequests = c.download
			row.SecurityRequests = c.security
		}
		out = append(out, row)
	}
	return out, nil
}

// Traffic returns non-empty five-minute buckets in [from, to). The primary
// key already deduplicates hashes across requests, routes and ingest batches.
func (s *PostgresStore) Traffic(ctx context.Context, from, to time.Time) (map[time.Time]TrafficCounts, error) {
	rows, err := s.pool.Query(ctx, `
SELECT bucket_start, COUNT(*) FILTER (WHERE ip_hash <> ''), SUM(requests)::bigint
FROM analytics.traffic_5m
WHERE bucket_start >= $1 AND bucket_start < $2
GROUP BY bucket_start`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[time.Time]TrafficCounts)
	for rows.Next() {
		var start time.Time
		var counts TrafficCounts
		if err := rows.Scan(&start, &counts.DistinctEgressIPs, &counts.Requests); err != nil {
			return nil, err
		}
		out[start.UTC()] = counts
	}
	return out, rows.Err()
}

// DistinctEgressByDay returns the number of distinct daily IP hashes per day
// for days with at least one matching row.
func (s *PostgresStore) DistinctEgressByDay(ctx context.Context, fromDay, toDay time.Time, routeClass string) (map[string]int64, error) {
	from := dayOf(fromDay).Format(dateLayout)
	to := dayOf(toDay).Format(dateLayout)
	where := "day >= $1::text::date AND day <= $2::text::date"
	args := []any{from, to}
	if routeClass != "" {
		where += " AND route_class = $3"
		args = append(args, routeClass)
	}
	query := `
SELECT day::text, COUNT(DISTINCT ip_hash)::bigint
FROM analytics.daily_egress_ips
WHERE ` + where + `
GROUP BY day`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var day string
		var count int64
		if err := rows.Scan(&day, &count); err != nil {
			return nil, err
		}
		if count > 0 {
			out[day] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// QueryRawEvents returns retained raw events in [From, To) ordered by
// occurred_at DESC, id DESC, records a raw access audit row in the same
// transaction, and returns at most Limit+1 rows.
func (s *PostgresStore) QueryRawEvents(ctx context.Context, q RawQuery, audit RawAccessLogEntry) ([]domain.Event, error) {
	q = normalizeRawQuery(q)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	where := "occurred_at >= $1 AND occurred_at < $2"
	args := []any{q.From.UTC(), q.To.UTC()}
	if q.RouteClass != "" {
		args = append(args, q.RouteClass)
		where += fmt.Sprintf(" AND route_class = $%d", len(args))
	}
	if q.Before != nil {
		args = append(args, q.Before.OccurredAt.UTC(), q.Before.ID)
		where += fmt.Sprintf(" AND (occurred_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}
	args = append(args, q.Limit+1)
	query := fmt.Sprintf("SELECT %s FROM analytics.events WHERE %s ORDER BY occurred_at DESC, id DESC LIMIT $%d", rawEventColumns, where, len(args))

	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Event, 0)
	for rows.Next() {
		ev, err := scanRawEvent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	params := audit.QueryParams
	if params == nil {
		params = map[string]string{}
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal raw access query params: %w", err)
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO analytics.raw_access_log (actor, request_id, query_params, occurred_at)
VALUES ($1, $2, $3::jsonb, $4)`, audit.Actor, audit.RequestID, string(paramsJSON), s.now().UTC()); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func scanRawEvent(rows pgx.Rows) (domain.Event, error) {
	var (
		e          domain.Event
		status     sql.NullInt32
		latency    sql.NullFloat64
		reasonsRaw []byte
	)
	if err := rows.Scan(
		&e.ID, &e.OccurredAt, &e.Service, &e.RouteClass, &e.Outcome, &status,
		&latency, &e.Bytes, &e.Source, &e.LauncherVersion, &e.Channel,
		&e.Platform, &e.Arch, &e.PackageKind, &e.Priority, &e.UserAgent,
		&e.ClientIP, &e.UserAgentClass, &e.IPHashDaily, &e.InstallIDHash,
		&e.Inconsistent, &reasonsRaw, &e.RequestID, &e.Upstream, &e.ErrorCode,
		&e.IngestedAt,
	); err != nil {
		return domain.Event{}, err
	}
	e.OccurredAt = e.OccurredAt.UTC()
	e.IngestedAt = e.IngestedAt.UTC()
	if status.Valid {
		v := int(status.Int32)
		e.Status = &v
	}
	if latency.Valid {
		v := latency.Float64
		e.LatencyMS = &v
	}
	if len(reasonsRaw) > 0 {
		if err := json.Unmarshal(reasonsRaw, &e.InconsistencyReasons); err != nil {
			return domain.Event{}, fmt.Errorf("decode inconsistency reasons: %w", err)
		}
	}
	if e.InconsistencyReasons == nil {
		e.InconsistencyReasons = []string{}
	}
	return e, nil
}

// Prune applies independent retention cutoffs and keeps all daily aggregates.
func (s *PostgresStore) Prune(ctx context.Context, rawCutoff, accessCutoff, trafficCutoff time.Time) (PruneResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PruneResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	result := PruneResult{}
	tag, err := tx.Exec(ctx, `DELETE FROM analytics.events WHERE occurred_at < $1`, rawCutoff.UTC())
	if err != nil {
		return PruneResult{}, err
	}
	result.EventsDeleted = tag.RowsAffected()
	tag, err = tx.Exec(ctx, `DELETE FROM analytics.raw_access_log WHERE occurred_at < $1`, accessCutoff.UTC())
	if err != nil {
		return PruneResult{}, err
	}
	result.AccessLogDeleted = tag.RowsAffected()
	tag, err = tx.Exec(ctx, `DELETE FROM analytics.traffic_5m WHERE bucket_start < $1`, trafficCutoff.UTC())
	if err != nil {
		return PruneResult{}, err
	}
	result.TrafficDeleted = tag.RowsAffected()
	if err := tx.Commit(ctx); err != nil {
		return PruneResult{}, err
	}
	return result, nil
}
