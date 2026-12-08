// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"math"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseInsightsPaginationParams(t *testing.T) {
	maxPage := strconv.Itoa(math.MaxInt / MaxPerPage)
	tooLargePage := strconv.Itoa(math.MaxInt/MaxPerPage + 1)

	tests := []struct {
		name            string
		page            string
		perPage         string
		expectedPage    int
		expectedPerPage int
		expectErr       bool
	}{
		{name: "valid values", page: "2", perPage: "10", expectedPage: 2, expectedPerPage: 10},
		{name: "zero per_page is accepted", page: "0", perPage: "0", expectedPage: 0, expectedPerPage: 0},
		{name: "per_page at max", page: "0", perPage: strconv.Itoa(MaxPerPage), expectedPage: 0, expectedPerPage: MaxPerPage},
		{name: "per_page above max is clamped", page: "0", perPage: "1000", expectedPage: 0, expectedPerPage: MaxPerPage},
		{name: "huge per_page is clamped", page: "0", perPage: strconv.Itoa(math.MaxInt), expectedPage: 0, expectedPerPage: MaxPerPage},
		{name: "largest allowed page", page: maxPage, perPage: "1", expectedPage: math.MaxInt / MaxPerPage, expectedPerPage: 1},
		{name: "per_page -1 is rejected", page: "0", perPage: "-1", expectErr: true},
		{name: "per_page -2 is rejected", page: "0", perPage: "-2", expectErr: true},
		{name: "per_page min int is rejected", page: "0", perPage: strconv.Itoa(math.MinInt), expectErr: true},
		{name: "negative page is rejected", page: "-1", perPage: "10", expectErr: true},
		{name: "page that would overflow is rejected", page: tooLargePage, perPage: "10", expectErr: true},
		{name: "page beyond int range is rejected", page: "99999999999999999999999", perPage: "10", expectErr: true},
		{name: "non-numeric page is rejected", page: "abc", perPage: "10", expectErr: true},
		{name: "non-numeric per_page is rejected", page: "0", perPage: "abc", expectErr: true},
		{name: "missing page is rejected", page: "", perPage: "10", expectErr: true},
		{name: "missing per_page is rejected", page: "0", perPage: "", expectErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params := url.Values{}
			if tc.page != "" {
				params.Set("page", tc.page)
			}
			if tc.perPage != "" {
				params.Set("per_page", tc.perPage)
			}

			page, perPage, err := parseInsightsPaginationParams(params)
			if tc.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.expectedPage, page)
			assert.Equal(t, tc.expectedPerPage, perPage)
		})
	}
}
