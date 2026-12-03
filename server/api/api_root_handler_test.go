// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMountRootHandler(t *testing.T) {
	h := NewHandler(nil, nil, nil)

	h.APIRouter.HandleFunc("/runs", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	var sawUserHeader string
	h.MountRootHandler("/boards-source/v1/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawUserHeader = r.Header.Get("Mattermost-User-Id")
		w.WriteHeader(http.StatusNoContent)
	}))

	t.Run("is reachable without a user", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/boards-source/v1/query", nil))

		require.Equal(t, http.StatusNoContent, rec.Code)
		assert.Empty(t, sawUserHeader)
	})

	t.Run("the REST API still requires a user", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/runs", nil))

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("other paths are not served", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/boards-source/v2/query", nil))

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})
}
