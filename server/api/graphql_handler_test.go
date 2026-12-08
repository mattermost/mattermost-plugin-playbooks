// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
)

// productionConfig reports a server that is not configured for development and testing, so the
// handler uses its production schema options.
type productionConfig struct {
	config.Service
}

func (productionConfig) IsConfiguredForDevelopmentAndTesting() bool { return false }

type graphQLTestResponse struct {
	Data   map[string]any
	Errors []struct {
		Message string
	}
}

func postGraphQL(t *testing.T, router *mux.Router, query, operationName string, variables map[string]any) graphQLTestResponse {
	t.Helper()

	body, err := json.Marshal(map[string]any{"query": query, "operationName": operationName, "variables": variables})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/query", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, recorder.Code)

	var response graphQLTestResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func TestGraphQLHandlerRejectsMultipleOperations(t *testing.T) {
	router := mux.NewRouter()
	handler := NewGraphQLHandler(router, nil, nil, nil, nil, nil, productionConfig{}, nil, nil, nil, nil)
	require.NotNil(t, handler)

	t.Run("a single operation is answered", func(t *testing.T) {
		response := postGraphQL(t, router, `query A { __typename }`, "A", nil)

		require.Empty(t, response.Errors)
		assert.Equal(t, "Query", response.Data["__typename"])
	})

	t.Run("a single operation with fragments is answered", func(t *testing.T) {
		response := postGraphQL(t, router, `query A { ...F ...G } fragment F on Query { __typename } fragment G on Query { __typename }`, "A", nil)

		require.Empty(t, response.Errors)
		assert.Equal(t, "Query", response.Data["__typename"])
	})

	for name, tc := range map[string]struct {
		query         string
		operationName string
		variables     map[string]any
	}{
		"two named operations": {
			query:         `query A { __typename } query B { __typename }`,
			operationName: "A",
		},
		"two anonymous operations": {
			query:         `{ __typename } { __typename }`,
			operationName: "A",
		},
		"many operations sharing a name and a fragment, with a list variable": {
			query: operationsSharingFragment(1300,
				func(int) string { return "query Q($a:[ID]){...F}" },
				`fragment F on Query{__typename}`),
			operationName: "Q",
			variables:     map[string]any{"a": repeatedOnes(1000)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(tc.query), maxGraphQLQueryLength)

			start := time.Now()
			response := postGraphQL(t, router, tc.query, tc.operationName, tc.variables)
			assert.Less(t, time.Since(start), time.Second)

			require.Len(t, response.Errors, 1)
			assert.Contains(t, response.Errors[0].Message, "one operation")
			assert.Empty(t, response.Data)
		})
	}
}

func repeatedOnes(n int) []any {
	ones := make([]any, n)
	for i := range ones {
		ones[i] = 1
	}
	return ones
}
