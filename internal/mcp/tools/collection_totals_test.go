package tools

import (
	"context"
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/organizations"
	"github.com/Togather-Foundation/server/internal/domain/places"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

type collectionTotalsPlaceRepo struct {
	places.Repository
	total func(bool) *int64
}

func (r collectionTotalsPlaceRepo) List(_ context.Context, _ places.Filters, pagination places.Pagination) (places.ListResult, error) {
	return places.ListResult{Total: r.total(pagination.IncludeTotal)}, nil
}

type collectionTotalsOrganizationRepo struct {
	organizations.Repository
	total func(bool) *int64
}

func (r collectionTotalsOrganizationRepo) List(_ context.Context, _ organizations.Filters, pagination organizations.Pagination) (organizations.ListResult, error) {
	return organizations.ListResult{Total: r.total(pagination.IncludeTotal)}, nil
}

func TestCollectionTotals(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want bool
	}{
		{"omitted", nil, false},
		{"disabled", map[string]any{"include_total": false}, false},
		{"requested", map[string]any{"include_total": true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total := func(includeTotal bool) *int64 {
				require.Equal(t, tc.want, includeTotal)
				if includeTotal {
					return new(int64)
				}
				return nil
			}
			eventRepo := eventListStubRepo{listFn: func(filters events.Filters, pagination events.Pagination) (events.ListResult, error) {
				require.True(t, filters.PublicOnly)
				return events.ListResult{Total: total(pagination.IncludeTotal)}, nil
			}}
			eventTool := NewEventTools(events.NewService(eventRepo), nil, "")
			placeTool := NewPlaceTools(places.NewService(collectionTotalsPlaceRepo{total: total}), "")
			orgTool := NewOrganizationTools(organizations.NewService(collectionTotalsOrganizationRepo{total: total}), "")
			for _, tool := range []struct {
				name    string
				handler func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
			}{
				{"events", eventTool.EventsHandler},
				{"places", placeTool.PlacesHandler},
				{"organizations", orgTool.OrganizationsHandler},
			} {
				t.Run(tool.name, func(t *testing.T) {
					result, err := callTool(context.Background(), tool.handler, tc.args)
					require.NoError(t, err)
					require.False(t, result.IsError)
					payload, ok := result.StructuredContent.(map[string]any)
					require.True(t, ok)
					require.Contains(t, payload, "items")
					require.Contains(t, payload, "next_cursor")
					if tc.want {
						require.EqualValues(t, 0, payload["total"])
					} else {
						require.NotContains(t, payload, "total")
					}
				})
			}
		})
	}
}
