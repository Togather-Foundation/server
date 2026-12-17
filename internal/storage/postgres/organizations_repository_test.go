package postgres

import (
	"context"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/tests/testhelpers/clock"

	"github.com/stretchr/testify/require"
)

func TestOrganizationRepositoryListFiltersAndPagination(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &OrganizationRepository{pool: pool}

	orgA := insertOrganization(t, ctx, pool, "Toronto Arts Org")
	setOrganizationLegalName(t, ctx, pool, orgA.ID, "Toronto Arts Organization")
	setOrganizationCreatedAt(t, ctx, pool, orgA.ID, clock.PastTimeAt(3, 9, 0))

	orgB := insertOrganization(t, ctx, pool, "City Gallery")
	setOrganizationCreatedAt(t, ctx, pool, orgB.ID, clock.PastTimeAt(2, 9, 0))

	orgC := insertOrganization(t, ctx, pool, "Ottawa Tourism")
	setOrganizationCreatedAt(t, ctx, pool, orgC.ID, clock.PastTimeAt(1, 9, 0))

	page1, err := repo.List(ctx, organizations.Filters{}, organizations.Pagination{Limit: 1})
	require.NoError(t, err)
	require.Len(t, page1.Organizations, 1)
	require.Equal(t, "Toronto Arts Org", page1.Organizations[0].Name)
	require.NotEmpty(t, page1.NextCursor)

	page2, err := repo.List(ctx, organizations.Filters{}, organizations.Pagination{Limit: 1, IncludeTotal: true, After: page1.NextCursor})
	require.NoError(t, err)
	require.Nil(t, page1.Total)
	require.NotNil(t, page2.Total)
	require.EqualValues(t, 3, *page2.Total)
	require.Len(t, page2.Organizations, 1)
	require.Equal(t, "City Gallery", page2.Organizations[0].Name)
	require.NotEmpty(t, page2.NextCursor)

	page3, err := repo.List(ctx, organizations.Filters{}, organizations.Pagination{Limit: 1, After: page2.NextCursor})
	require.NoError(t, err)
	require.Len(t, page3.Organizations, 1)
	require.Equal(t, "Ottawa Tourism", page3.Organizations[0].Name)
	require.Empty(t, page3.NextCursor)

	queryResult, err := repo.List(ctx, organizations.Filters{Query: "Gallery"}, organizations.Pagination{Limit: 10, IncludeTotal: true})
	require.NoError(t, err)
	require.NotNil(t, queryResult.Total)
	require.EqualValues(t, 1, *queryResult.Total)
	require.Len(t, queryResult.Organizations, 1)
	require.Equal(t, orgB.ULID, queryResult.Organizations[0].ULID)
}

func TestOrganizationRepositoryGetByULID(t *testing.T) {
	ctx := context.Background()
	pool, _ := setupPostgres(t, ctx)

	repo := &OrganizationRepository{pool: pool}

	org := insertOrganization(t, ctx, pool, "Toronto Arts Org")

	result, err := repo.GetByULID(ctx, org.ULID)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, org.ULID, result.ULID)
	require.Equal(t, "Toronto Arts Org", result.Name)

	missing, err := repo.GetByULID(ctx, "01J0KXMQZ8RPXJPN8J9Q6TK0WP")
	require.ErrorIs(t, err, organizations.ErrNotFound)
	require.Nil(t, missing)
}
