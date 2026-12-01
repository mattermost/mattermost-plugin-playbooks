// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package sqlstore

import (
	"fmt"
	"math"
	"testing"

	sq "github.com/Masterminds/squirrel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func makeInsights(n int) []*app.PlaybookInsight {
	insights := make([]*app.PlaybookInsight, n)
	for i := range insights {
		insights[i] = &app.PlaybookInsight{PlaybookID: string(rune('a' + i))}
	}
	return insights
}

func TestGetTopPlaybooksInsightsListWithPagination(t *testing.T) {
	tests := []struct {
		name          string
		rows          int
		limit         int
		expectedItems int
		expectedNext  bool
	}{
		{name: "negative limit with no rows does not panic", rows: 0, limit: -1, expectedItems: 0},
		{name: "limit -2 with no rows does not panic", rows: 0, limit: -2, expectedItems: 0},
		{name: "negative limit with rows does not panic", rows: 1, limit: -1, expectedItems: 1},
		{name: "zero limit returns at most one row", rows: 1, limit: 0, expectedItems: 1},
		{name: "full page without look-ahead row", rows: 3, limit: 3, expectedItems: 3},
		{name: "look-ahead row sets hasNext", rows: 4, limit: 3, expectedItems: 3, expectedNext: true},
		{name: "partial page", rows: 2, limit: 3, expectedItems: 2},
		{name: "huge limit", rows: 2, limit: math.MaxInt, expectedItems: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var list *app.PlaybooksInsightsList
			require.NotPanics(t, func() {
				list = GetTopPlaybooksInsightsListWithPagination(makeInsights(tc.rows), tc.limit)
			})
			assert.Len(t, list.Items, tc.expectedItems)
			assert.Equal(t, tc.expectedNext, list.HasNext)
		})
	}
}

func TestInsightsQueryBuilderPagination(t *testing.T) {
	store := &playbookStore{queryBuilder: sq.StatementBuilder.PlaceholderFormat(sq.Dollar)}

	tests := []struct {
		name     string
		page     int
		perPage  int
		expected string
	}{
		{name: "regular values", page: 2, perPage: 10, expected: "LIMIT 11 OFFSET 20"},
		{name: "zero per_page", page: 0, perPage: 0, expected: "LIMIT 1 OFFSET 0"},
		{name: "per_page -1 is clamped", page: 0, perPage: -1, expected: "LIMIT 1 OFFSET 0"},
		{name: "per_page -2 is clamped", page: 3, perPage: -2, expected: "LIMIT 1 OFFSET 0"},
		{name: "negative page is clamped", page: -5, perPage: 10, expected: "LIMIT 11 OFFSET 0"},
		{name: "min int values are clamped", page: math.MinInt, perPage: math.MinInt, expected: "LIMIT 1 OFFSET 0"},
		{name: "largest non-overflowing offset", page: math.MaxInt / 10, perPage: 10, expected: fmt.Sprintf("LIMIT 11 OFFSET %d", (math.MaxInt/10)*10)},
		{name: "first overflowing offset is saturated", page: math.MaxInt/10 + 1, perPage: 10, expected: fmt.Sprintf("LIMIT 11 OFFSET %d", math.MaxInt)},
		{name: "max page is saturated", page: math.MaxInt, perPage: 10, expected: fmt.Sprintf("LIMIT 11 OFFSET %d", math.MaxInt)},
	}

	for _, queryType := range []string{insightsQueryTypeTeam, insightsQueryTypeUser} {
		for _, tc := range tests {
			t.Run(queryType+"/"+tc.name, func(t *testing.T) {
				query := insightsQueryBuilder(store, "team_id", "user_id", &app.InsightsOpts{Page: tc.page, PerPage: tc.perPage}, queryType)
				sql, _, err := query.ToSql()
				require.NoError(t, err)
				assert.Contains(t, sql, tc.expected)
			})
		}
	}
}
