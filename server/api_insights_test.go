// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/api"
	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

// TestTopPlaybooksInsightsPagination guards against MM-72389: invalid pagination
// values on the insights endpoints must be rejected instead of crashing the plugin.
func TestTopPlaybooksInsightsPagination(t *testing.T) {
	e := Setup(t)
	e.CreateClients()
	e.CreateBasicServer()
	e.SetEnterpriseLicence()
	e.CreateBasicPlaybook()

	endpoints := map[string]string{
		"user": "/api/v0/playbooks/insights/user/me?team_id=" + e.BasicTeam.Id + "&time_range=today",
		"team": "/api/v0/playbooks/insights/teams/" + e.BasicTeam.Id + "?time_range=today",
	}

	tests := []struct {
		name           string
		page           string
		perPage        string
		expectedStatus int
	}{
		{name: "valid", page: "0", perPage: "10", expectedStatus: http.StatusOK},
		{name: "zero per_page", page: "0", perPage: "0", expectedStatus: http.StatusOK},
		{name: "huge per_page is clamped", page: "0", perPage: fmt.Sprint(math.MaxInt), expectedStatus: http.StatusOK},
		{name: "per_page -1", page: "0", perPage: "-1", expectedStatus: http.StatusBadRequest},
		{name: "per_page -2", page: "0", perPage: "-2", expectedStatus: http.StatusBadRequest},
		{name: "per_page min int", page: "0", perPage: fmt.Sprint(math.MinInt), expectedStatus: http.StatusBadRequest},
		{name: "page -1", page: "-1", perPage: "10", expectedStatus: http.StatusBadRequest},
		{name: "huge page", page: fmt.Sprint(math.MaxInt), perPage: "10", expectedStatus: http.StatusBadRequest},
	}

	for endpointName, path := range endpoints {
		for _, tc := range tests {
			t.Run(endpointName+"/"+tc.name, func(t *testing.T) {
				url := fmt.Sprintf("%s&page=%s&per_page=%s", path, tc.page, tc.perPage)
				resp, err := e.ServerClient.DoAPIRequestWithHeaders(context.Background(), http.MethodGet, e.ServerClient.URL+"/plugins/"+manifest.Id+url, "", nil)
				require.NotNil(t, resp)
				defer resp.Body.Close()
				assert.Equal(t, tc.expectedStatus, resp.StatusCode)

				if tc.expectedStatus != http.StatusOK {
					require.Error(t, err)
					assert.NotContains(t, err.Error(), "strconv")
					return
				}
				require.NoError(t, err)

				var list app.PlaybooksInsightsList
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&list))
				assert.LessOrEqual(t, len(list.Items), api.MaxPerPage)
			})
		}
	}

	// The plugin must still be serving requests after all of the above.
	resp, err := e.ServerClient.DoAPIRequestWithHeaders(context.Background(), http.MethodGet, e.ServerClient.URL+"/plugins/"+manifest.Id+endpoints["user"]+"&page=0&per_page=10", "", nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}
