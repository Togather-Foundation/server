package postgres

import (
	"context"
	"fmt"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/scraper"
	"github.com/rs/zerolog"
)

// SyncConfig persists a YAML configuration and its feed registrations atomically.
// Config names remain scraper labels; the provenance registry resolves the URLs.
func (r *ScraperSourceRepository) SyncConfig(ctx context.Context, params scraper.UpsertParams) (*scraper.Source, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin scraper config sync: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)
	// Lock the registry before the config table, as reconciliation does. Configs
	// can list overlapping feeds in any order, including aliases of the same
	// source. Serialize syncs so their URL and source row locks cannot deadlock.
	if err := q.LockSourceRegistryExclusive(ctx); err != nil {
		return nil, fmt.Errorf("lock source registry for config sync: %w", err)
	}
	source, err := persistScraperSource(ctx, q, params)
	if err != nil {
		return nil, err
	}
	feeds := params.URLs
	if len(feeds) == 0 && params.URL != "" {
		feeds = []string{params.URL}
	}
	registry := NewEventRepository(r.pool, zerolog.Nop())
	registry.tx = tx
	for _, feed := range feeds {
		lookup := events.SourceParamsForFeed(params.Name, feed, params.License, params.TrustLevel)
		lookup.SourceType = "scraper"
		lookup.RequirePolicyMatch = true
		lookup.AllowNameUpdate = true
		if _, err := registry.GetOrCreateSource(ctx, lookup); err != nil {
			return nil, fmt.Errorf("register feed %q for config %q: %w", feed, params.Name, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit scraper config sync: %w", err)
	}
	return source, nil
}
