// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	graphql "github.com/graph-gophers/graphql-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func repeatedVariableDefinitions(count int, definition string) string {
	return "query Q(" + strings.Repeat(definition, count) + "){__typename}"
}

func nestedListType(depth int, named string) string {
	return strings.Repeat("[", depth) + named + strings.Repeat("]", depth)
}

func nestedListValue(depth int, leaves []any) any {
	var value any = leaves
	for range depth - 1 {
		value = []any{value}
	}
	return value
}

func emptyStrings(n int) []any {
	values := make([]any, n)
	for i := range values {
		values[i] = ""
	}
	return values
}

// graphql-go validates a supplied variable once per definition carrying its name, and builds a
// path string for every list element that grows with the list type's nesting.
func TestCheckGraphQLQueryLimitsRejectsCostlyVariableDefinitions(t *testing.T) {
	for name, query := range map[string]string{
		"one variable defined twice":                       `query Q($a: String, $a: String) { __typename }`,
		"one variable defined twice among others":          `query Q($a: String, $b: Int, $a: Int) { __typename }`,
		"many definitions of one variable":                 repeatedVariableDefinitions(2900, "$a:[String]"),
		"many definitions with defaults":                   repeatedVariableDefinitions(700, `$a:[String]=["","","","","","","",""]`),
		"a list type nested 900 levels":                    `query Q($a: ` + nestedListType(900, "String") + `) { __typename }`,
		"a deeply nested list type after another variable": `query Q($b: Int = 1, $a: ` + nestedListType(500, "String!") + `!) { __typename }`,
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(query), maxGraphQLQueryLength)
			assert.Error(t, checkGraphQLQueryLimits(query))
		})
	}
}

func TestCheckGraphQLQueryLimitsAllowsOrdinaryVariableDefinitions(t *testing.T) {
	for name, query := range map[string]string{
		"distinct variables":             `query Q($a: String!, $b: [String!], $c: Int = 1) { __typename }`,
		"a list of non-null items":       `query Q($a: [String!]!) { __typename }`,
		"a list of lists":                `query Q($a: [[String!]!]) { __typename }`,
		"a list variable with a default": `query Q($a: [String!] = ["x", "y"]) { __typename }`,
		"a variable beside a fragment":   `query Q($a: String!) { run(id: $a) { ...F } } fragment F on Run { id }`,
	} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, checkGraphQLQueryLimits(query))
		})
	}
}

func TestGraphQLHandlerBoundsVariableValidation(t *testing.T) {
	router := mux.NewRouter()
	handler := NewGraphQLHandler(router, nil, nil, nil, nil, nil, productionConfig{}, nil, nil, nil, nil)
	require.NotNil(t, handler)

	for name, tc := range map[string]struct {
		query     string
		variables map[string]any
	}{
		"many definitions of one list variable": {
			query:     repeatedVariableDefinitions(200, "$a:[String]"),
			variables: map[string]any{"a": emptyStrings(90000)},
		},
		"a deeply nested list variable": {
			query:     `query Q($a: ` + nestedListType(990, "String") + `) { __typename }`,
			variables: map[string]any{"a": nestedListValue(990, emptyStrings(90000))},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(tc.query), maxGraphQLQueryLength)

			start := time.Now()
			response := postGraphQL(t, router, tc.query, "Q", tc.variables)
			assert.Less(t, time.Since(start), 500*time.Millisecond)

			require.NotEmpty(t, response.Errors)
			assert.Empty(t, response.Data)
		})
	}
}

func emptyObjects(n int) []any {
	values := make([]any, n)
	for i := range values {
		values[i] = map[string]any{}
	}
	return values
}

// listVariableElements is how many three-byte elements fit beside a variable name that appears
// in both the query and the variables, within the handler's body limit.
func listVariableElements(name string) int {
	return (300*1024 - 2*len(name) - 512) / 3
}

// graphql-go formats the variable's path, which starts with its name, for every list element and
// every input object field it validates.
func TestGraphQLHandlerBoundsVariableValidationFanOut(t *testing.T) {
	router := mux.NewRouter()
	handler := NewGraphQLHandler(router, nil, nil, nil, nil, nil, productionConfig{}, nil, nil, nil, nil)
	require.NotNil(t, handler)

	shortName := "a"
	longName := strings.Repeat("a", 3000)
	mediumName := strings.Repeat("a", 100)

	for name, tc := range map[string]struct {
		query     string
		variables map[string]any
	}{
		"a short name with a list of strings": {
			query:     `query Q($` + shortName + `: [String]) { __typename }`,
			variables: map[string]any{shortName: emptyStrings(listVariableElements(shortName))},
		},
		"a long name with a list of strings": {
			query:     `query Q($` + longName + `: [String]) { __typename }`,
			variables: map[string]any{longName: emptyStrings(listVariableElements(longName))},
		},
		"a long name with a nested list of strings": {
			query:     `query Q($` + longName + `: [[[String]]]) { __typename }`,
			variables: map[string]any{longName: nestedListValue(3, emptyStrings(listVariableElements(longName)))},
		},
		"a short name with a list of input objects": {
			query:     `query Q($` + shortName + `: [PlaybookUpdates]) { __typename }`,
			variables: map[string]any{shortName: emptyObjects(listVariableElements(shortName))},
		},
		"a medium name with a list of input objects": {
			query:     `query Q($` + mediumName + `: [PlaybookUpdates]) { __typename }`,
			variables: map[string]any{mediumName: emptyObjects(listVariableElements(mediumName))},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(tc.query), maxGraphQLQueryLength)

			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			start := time.Now()
			response := postGraphQL(t, router, tc.query, "Q", tc.variables)
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)

			assert.Less(t, elapsed, 500*time.Millisecond)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200<<20), "bytes allocated")

			require.NotEmpty(t, response.Errors)
			assert.Empty(t, response.Data)
		})
	}
}

// Text that only looks like a second operation, inside comments or strings, must not change the
// operation count; graphql-go must read the same single operation.
func TestCheckGraphQLQueryLimitsCountsOperationsLikeGraphQLGo(t *testing.T) {
	schema, err := graphql.ParseSchema(SchemaFile, &RootResolver{}, baseGraphQLSchemaOpts()...)
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		query    string
		accepted bool
	}{
		"an operation inside a comment":                 {query: "query A { __typename } # query B { __typename }", accepted: true},
		"an operation after a comment ending in CR":     {query: "query A { __typename } #\rquery B { __typename }"},
		"an operation after a comment ending in CRLF":   {query: "query A { __typename } #\r\nquery B { __typename }"},
		"an operation inside a string argument":         {query: `query A { __typename @include(if: true) __type(name: "} query B { __typename") { name } }`, accepted: true},
		"an operation after an escaped quote":           {query: `query A { __type(name: "\" } query B { __typename } \"") { name } }`, accepted: true},
		"an operation after an escaped backslash":       {query: `query A { __type(name: "\\") { name } } query B { __typename }`},
		"an operation after a unicode-escaped quote":    {query: `query A { __type(name: "\u0022 } query B { __typename } #") { name } }`, accepted: true},
		"an operation after a braced unicode escape":    {query: `query A { __type(name: "\u{22} } query B { __typename } #") { name } }`, accepted: true},
		"an operation hidden by a block string":         {query: `query A { __type(name: """ } query B { __typename } """) { name } }`},
		"an operation after a string ending in a quote": {query: `query A { __type(name: "x""") { name } } query B { __typename }`},
		"operations separated by commas":                {query: `query A { __typename },,, query B { __typename }`},
		"operations after a byte order mark":            {query: "\uFEFFquery A { __typename } \uFEFFquery B { __typename }"},
		"an operation named query":                      {query: `query query { __typename } query on { __typename }`},
		"an operation named fragment":                   {query: `query fragment { __typename } { __typename }`},
		"a spread of a fragment named on":               {query: `query A { ...on } fragment on on Query { __typename }`},
		"a capitalized keyword":                         {query: `query A { __typename } Query B { __typename }`},
		"a description before an operation":             {query: `query A { __typename } "text" query B { __typename }`},
		"a type definition after an operation":          {query: `query A { __typename } type B { a: Int }`},
		"a schema extension after an operation":         {query: `query A { __typename } extend type Query { b: Int }`},
		"an operation inside a variable default":        {query: `query A($a: String = "} query B {") { __type(name: $a) { name } }`, accepted: true},
		"an operation inside directive arguments":       {query: `query A @skip(if: "query B { __typename }") { __typename }`, accepted: true},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkGraphQLQueryLimits(tc.query)
			if !tc.accepted {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)

			for _, e := range schema.Exec(context.Background(), tc.query, "", nil).Errors {
				assert.NotContains(t, e.Message, "more than one operation")
				assert.NotEqual(t, "LoneAnonymousOperationRule", e.Rule)
				assert.NotEqual(t, "UniqueOperationNamesRule", e.Rule)
			}
		})
	}
}
