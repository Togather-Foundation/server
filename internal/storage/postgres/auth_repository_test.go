package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/auth"
	"github.com/Togather-Foundation/server/internal/domain/developers"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyRepositoryLookupByPrefixAndUpdate(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &APIKeyRepository{pool: pool}

	_, err := pool.Exec(ctx, `
INSERT INTO api_keys (prefix, key_hash, hash_version, name, role, rate_limit_tier, is_active, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
`, "tok_123", "hash", 2, "Test Key", "agent", "agent", true, time.Now().Add(24*time.Hour))
	require.NoError(t, err)

	key, err := repo.LookupByPrefix(ctx, "tok_123")
	require.NoError(t, err)
	require.Equal(t, "tok_123", key.Prefix)
	require.Equal(t, "hash", key.Hash)
	require.Equal(t, "agent", key.Role)
	require.Equal(t, "agent", key.RateLimitTier)
	require.Empty(t, key.DeveloperID, "keys without a developer binding must scan as empty")

	err = repo.UpdateLastUsed(ctx, key.ID)
	require.NoError(t, err)

	var lastUsed time.Time
	err = pool.QueryRow(ctx, `SELECT last_used_at FROM api_keys WHERE id = $1`, key.ID).Scan(&lastUsed)
	require.NoError(t, err)
	require.False(t, lastUsed.IsZero())
}

// TestAPIKeyRepositoryLookupByPrefixPopulatesDeveloperID guards the storage
// half of the account-tool binding: the developer_id column must be selected
// and surfaced on auth.APIKey so MCP tools can derive the caller's identity.
func TestAPIKeyRepositoryLookupByPrefixPopulatesDeveloperID(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &APIKeyRepository{pool: pool}

	var developerID string
	err := pool.QueryRow(ctx,
		`INSERT INTO developers (email, name) VALUES ($1, $2) RETURNING id`,
		"dev@example.com", "Dev",
	).Scan(&developerID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `
INSERT INTO api_keys (prefix, key_hash, hash_version, name, role, rate_limit_tier, is_active, developer_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
`, "dev_123", "hash", 2, "Developer Key", "agent", "agent", true, developerID)
	require.NoError(t, err)

	key, err := repo.LookupByPrefix(ctx, "dev_123")
	require.NoError(t, err)
	require.Equal(t, developerID, key.DeveloperID)
}

func TestAPIKeyRepositoryLookupMissing(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &APIKeyRepository{pool: pool}

	key, err := repo.LookupByPrefix(ctx, "missing")
	require.ErrorIs(t, err, auth.ErrInvalidAPIKey)
	require.Nil(t, key)
}

func TestDeveloperKeyLifecycle(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)
	repo := NewDeveloperRepositoryAdapter(pool)
	keys := &APIKeyRepository{pool: pool}

	developer, err := repo.CreateDeveloper(ctx, developers.CreateDeveloperDBParams{
		Email: "lifecycle@example.com", Name: "Developer Lifecycle", MaxKeys: 5,
	})
	require.NoError(t, err)
	require.Positive(t, developer.SessionVersion)
	initialVersion := developer.SessionVersion

	mint := func(key string, version int64) error {
		t.Helper()
		_, err := repo.CreateAPIKey(ctx, developers.CreateAPIKeyDBParams{
			Prefix: key[:8], KeyHash: auth.HashAPIKeySHA256(key), HashVersion: auth.HashVersionSHA256,
			Name: "Developer Key", DeveloperID: developer.ID, Role: "agent", RateLimitTier: "agent",
			IsActive: true, SessionVersion: version,
		})
		return err
	}
	validate := func(key string) (*auth.APIKey, error) {
		t.Helper()
		return auth.ValidateAPIKey(ctx, keys, "Bearer "+key)
	}

	const oldKey = "old-key-123"
	const newKey = "new-key-123"
	require.NoError(t, mint(oldKey, initialVersion))
	key, err := validate(oldKey)
	require.NoError(t, err)
	require.Equal(t, initialVersion, key.DeveloperSessionVersion)

	// An old inactive developer could have a still-active key from before the
	// revocation workflow. The auth lookup must independently reject its use.
	_, err = pool.Exec(ctx, `UPDATE developers SET is_active = false WHERE id = $1`, developer.ID)
	require.NoError(t, err)
	_, err = validate(oldKey)
	require.ErrorIs(t, err, auth.ErrInvalidAPIKey)
	_, err = pool.Exec(ctx, `UPDATE developers SET is_active = true WHERE id = $1`, developer.ID)
	require.NoError(t, err)

	inactive := false
	developer, err = repo.UpdateDeveloper(ctx, developer.ID, developers.UpdateDeveloperParams{IsActive: &inactive})
	require.NoError(t, err)
	require.False(t, developer.IsActive)
	require.Equal(t, initialVersion+1, developer.SessionVersion)
	_, err = validate(oldKey)
	require.ErrorIs(t, err, auth.ErrInvalidAPIKey)
	require.ErrorIs(t, mint(newKey, developer.SessionVersion), developers.ErrDeveloperInactive)

	active := true
	developer, err = repo.UpdateDeveloper(ctx, developer.ID, developers.UpdateDeveloperParams{IsActive: &active})
	require.NoError(t, err)
	require.True(t, developer.IsActive)
	require.Equal(t, initialVersion+1, developer.SessionVersion)
	_, err = validate(oldKey)
	require.ErrorIs(t, err, auth.ErrInvalidAPIKey)
	require.ErrorIs(t, mint(newKey, initialVersion), developers.ErrDeveloperInactive)
	require.NoError(t, mint(newKey, developer.SessionVersion))
	_, err = validate(newKey)
	require.NoError(t, err)

	count, err := repo.DeactivateDeveloper(ctx, developer.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	_, err = validate(newKey)
	require.ErrorIs(t, err, auth.ErrInvalidAPIKey)
}
