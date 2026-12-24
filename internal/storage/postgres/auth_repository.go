package postgres

import (
	"context"
	"fmt"

	"github.com/Togather-Foundation/server/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type APIKeyRepository struct {
	pool *pgxpool.Pool
	tx   pgx.Tx
}

func (r *APIKeyRepository) LookupByPrefix(ctx context.Context, prefix string) (*auth.APIKey, error) {
	data, err := New(r.queryer()).GetAPIKeyByPrefix(ctx, prefix)
	if err == pgx.ErrNoRows {
		return nil, auth.ErrInvalidAPIKey
	}
	if err != nil {
		return nil, fmt.Errorf("lookup api key: %w", err)
	}

	key := &auth.APIKey{
		ID:            pgUUIDToUUID(data.ID).String(),
		Prefix:        data.Prefix,
		Hash:          data.KeyHash,
		HashVersion:   int(data.HashVersion),
		Name:          data.Name,
		Role:          data.Role,
		RateLimitTier: data.RateLimitTier,
		IsActive:      data.IsActive,
	}
	if data.ExpiresAt.Valid {
		key.ExpiresAt = &data.ExpiresAt.Time
	}
	if data.SourceID.Valid {
		key.SourceID = pgUUIDToUUID(data.SourceID).String()
	}
	if data.FederationNodeID.Valid {
		key.FederationNodeID = pgUUIDToUUID(data.FederationNodeID).String()
	}
	if data.DeveloperID.Valid {
		key.DeveloperID = pgUUIDToUUID(data.DeveloperID).String()
		key.DeveloperSessionVersion = data.DeveloperSessionVersion
	}
	return key, nil
}

func (r *APIKeyRepository) UpdateLastUsed(ctx context.Context, id string) error {
	var keyID pgtype.UUID
	if err := keyID.Scan(id); err != nil {
		return fmt.Errorf("parse API key ID: %w", err)
	}
	if err := New(r.queryer()).UpdateAPIKeyLastUsed(ctx, keyID); err != nil {
		return fmt.Errorf("update API key last used: %w", err)
	}
	return nil
}

func (r *APIKeyRepository) queryer() DBTX {
	if r.tx != nil {
		return r.tx
	}
	return r.pool
}
