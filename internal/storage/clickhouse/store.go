package clickhouse

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/slim/kubeco/internal/config"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Store wraps a ClickHouse connection and the kubeco schema.
type Store struct {
	conn driver.Conn
}

func Open(ctx context.Context, cfg config.ClickHouseConfig) (*Store, error) {
	opts, err := clickhouse.ParseDSN(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("parse clickhouse dsn: %w", err)
	}
	db := opts.Auth.Database
	if cfg.Database != "" {
		db = cfg.Database
	}
	if db == "" {
		db = "default"
	}
	if db != "default" {
		if !identRe.MatchString(db) {
			return nil, fmt.Errorf("invalid clickhouse database name %q", db)
		}
		bootstrap := *opts
		bootstrap.Auth.Database = "default"
		boot, err := clickhouse.Open(&bootstrap)
		if err != nil {
			return nil, fmt.Errorf("open clickhouse bootstrap: %w", err)
		}
		if err := boot.Exec(ctx, "CREATE DATABASE IF NOT EXISTS "+db); err != nil {
			_ = boot.Close()
			return nil, fmt.Errorf("create database %s: %w", db, err)
		}
		_ = boot.Close()
	}
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open clickhouse: %w", err)
	}
	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ping clickhouse: %w", err)
	}
	s := &Store{conn: conn}
	if err := s.Migrate(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := s.applyRetention(ctx, cfg); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) applyRetention(ctx context.Context, cfg config.ClickHouseConfig) error {
	type policy struct {
		table string
		days  int
	}
	for _, p := range []policy{
		{"cost_samples", cfg.RawRetentionDays},
		{"cost_rollups", cfg.RollupRetentionDays},
		{"label_rollups", cfg.RollupRetentionDays},
		{"node_assets", cfg.RollupRetentionDays},
		{"pv_assets", cfg.RollupRetentionDays},
		{"pv_waste", cfg.RollupRetentionDays},
	} {
		if p.days <= 0 {
			continue
		}
		stmt := fmt.Sprintf("ALTER TABLE %s MODIFY TTL toDateTime(window_start) + INTERVAL %d DAY DELETE", p.table, p.days)
		if err := s.conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("apply retention on %s: %w", p.table, err)
		}
	}
	return nil
}

func (s *Store) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := fs.ReadFile(migrationsFS, "migrations/"+name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		for _, stmt := range splitSQL(string(data)) {
			if err := s.conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("migration %s: %w", name, err)
			}
		}
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error { return s.conn.Ping(ctx) }

func (s *Store) Close() error { return s.conn.Close() }

func splitSQL(script string) []string {
	var cleaned strings.Builder
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		cleaned.WriteString(line)
		cleaned.WriteByte('\n')
	}
	parts := strings.Split(cleaned.String(), ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if stmt := strings.TrimSpace(p); stmt != "" {
			out = append(out, stmt)
		}
	}
	return out
}
