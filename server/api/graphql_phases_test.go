// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"context"
	"fmt"
	"testing"

	graphql "github.com/graph-gophers/graphql-go"
	"github.com/stretchr/testify/require"
)

// Phases are a REST field. The GraphQL run query must keep rejecting them.
func TestGraphQLRunDoesNotExposePhases(t *testing.T) {
	schema, err := graphql.ParseSchema(SchemaFile, &RootResolver{}, baseGraphQLSchemaOpts()...)
	require.NoError(t, err)

	for _, field := range []string{
		"phases { title }",
		"customPhases { title }",
		"custom_phases { title }",
	} {
		t.Run(field, func(t *testing.T) {
			query := fmt.Sprintf(`query Phases { run(id: "x") { id %s } }`, field)
			resp := schema.Exec(context.Background(), query, "Phases", nil)
			require.NotEmpty(t, resp.Errors)
		})
	}
}
