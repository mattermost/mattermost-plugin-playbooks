// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	graphql "github.com/graph-gophers/graphql-go"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// webappDocuments reads every document the webapp can send, from the generated client and from
// inline gql templates, appending all fragments to each operation as the client does.
func webappDocuments(t *testing.T) map[string]string {
	t.Helper()

	source, err := os.ReadFile("../../webapp/src/graphql/generated/gql.ts")
	require.NoError(t, err)

	block := regexp.MustCompile(`(?s)const documents = \{\n(.*?)\n\};`).FindSubmatch(source)
	require.NotNil(t, block, "documents map not found in gql.ts")

	// Each key holds every definition of one source file; the generated documents the client
	// sends hold one operation each.
	entry := regexp.MustCompile(`(?m)^\s*("(?:[^"\\]|\\.)*"): types\.\w+,?$`)
	definition := regexp.MustCompile(`(?m)^[ \t]*(?:query|mutation|subscription|fragment)\s`)
	var operations, fragments []string
	for _, match := range entry.FindAllSubmatch(block[1], -1) {
		source, err := strconv.Unquote(string(match[1]))
		require.NoError(t, err)

		starts := definition.FindAllStringIndex(source, -1)
		require.NotEmpty(t, starts, "no definitions in: %s", source)
		for i, start := range starts {
			end := len(source)
			if i+1 < len(starts) {
				end = starts[i+1][0]
			}
			document := source[start[0]:end]
			if strings.HasPrefix(strings.TrimSpace(document), "fragment") {
				fragments = append(fragments, document)
			} else {
				operations = append(operations, document)
			}
		}
	}
	require.NotEmpty(t, operations)

	inline := regexp.MustCompile("(?s)gql`(.*?)`")
	err = filepath.WalkDir("../../webapp/src", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(path, "generated") || !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range inline.FindAllSubmatch(content, -1) {
			operations = append(operations, string(match[1]))
		}
		return nil
	})
	require.NoError(t, err)

	documents := map[string]string{}
	name := regexp.MustCompile(`(?:query|mutation)\s+(\w+)`)
	for _, operation := range operations {
		match := name.FindStringSubmatch(operation)
		require.NotNil(t, match, "operation without a name: %s", operation)
		documents[match[1]] = operation + strings.Join(fragments, "\n")
	}

	return documents
}

func repeated(format string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, format+"\n", i)
	}
	return b.String()
}

func TestCheckGraphQLQueryLimitsAllowsWebappDocuments(t *testing.T) {
	documents := webappDocuments(t)
	require.Greater(t, len(documents), 5, "expected to find the webapp's operations")

	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, checkGraphQLQueryLimits(document))
		})
	}
}

func TestCheckGraphQLQueryLimitsRejectsRepeatedFields(t *testing.T) {
	const runID = "abcdefghijklmnopqrstuvwxyz"

	for name, tc := range map[string]struct {
		query string
		want  string
	}{
		"a run text field under many aliases": {
			query: `query Probe { run(id: "` + runID + `") { ` + repeated("a%d: retrospective", 700) + ` } }`,
			want:  `"retrospective" more than 1 time`,
		},
		"followers under two aliases": {
			query: `query Probe { run(id: "` + runID + `") { followers again: followers } }`,
			want:  `"followers" more than 1 time`,
		},
		"property fields under two aliases": {
			query: `query Probe { run(id: "` + runID + `") { a: propertyFields { id } b: propertyFields { id } } }`,
			want:  `"propertyFields" more than 1 time`,
		},
		"the run summary under many aliases": {
			query: `query Probe { run(id: "` + runID + `") { ` + repeated("a%d: summary", 700) + ` } }`,
			want:  `"summary" more than 1 time`,
		},
		"playbook property fields under two aliases": {
			query: `query Probe { playbook(id: "` + runID + `") { a: propertyFields { id } b: propertyFields { id } } }`,
			want:  `"propertyFields" more than 1 time`,
		},
		"root playbook property lookups beyond the root limit": {
			query: `query Probe { ` + repeated(`a%d: playbookProperty(playbookID: "`+runID+`", propertyID: "`+runID+`") { id }`, 4) + ` }`,
			want:  `"playbookProperty" more than 3 times`,
		},
		"playbook checklists under many aliases": {
			query: `query Probe { playbook(id: "` + runID + `") { ` + repeated("a%d: checklists { items { description } }", 150) + ` } }`,
			want:  `"checklists" more than 1 time`,
		},
		"the playbook description under many aliases": {
			query: `query Probe { playbook(id: "` + runID + `") { ` + repeated("a%d: description", 700) + ` } }`,
			want:  `"description" more than 1 time`,
		},
		"run checklists under many aliases": {
			query: `query Probe { run(id: "` + runID + `") { ` + repeated("a%d: checklists { items { description } }", 150) + ` } }`,
			want:  `"checklists" more than 1 time`,
		},
		"a field repeated deeper in the tree": {
			query: `query Probe { run(id: "` + runID + `") { checklists { items { a: description b: description } } } }`,
			want:  `"description" more than 1 time`,
		},
		"root run lookups beyond the root limit": {
			query: `query Probe { ` + repeated(`a%d: run(id: "`+runID+`") { id }`, 4) + ` }`,
			want:  `"run" more than 3 times`,
		},
		"root playbook lookups for hundreds of ids": {
			query: `query Probe { ` + repeated(`a%d: playbook(id: "`+runID+`") { id }`, 500) + ` }`,
			want:  `"playbook" more than 3 times`,
		},
		"root mutations beyond the root limit": {
			query: `mutation Probe { ` + repeated(`a%d: setRunFavorite(id: "`+runID+`", fav: true)`, 4) + ` }`,
			want:  `"setRunFavorite" more than 3 times`,
		},
		"aliases stacked through a fragment": {
			query: `query Probe { ` + repeated(`r%d: run(id: "`+runID+`") { ...F }`, 3) + ` }
				fragment F on Run { ` + repeated("a%d: followers", 20) + ` }`,
			want: `"followers" more than 1 time`,
		},
		"aliases split across two fragments": {
			query: `query Probe { run(id: "` + runID + `") { ...F ...G } }
				fragment F on Run { a: followers }
				fragment G on Run { b: followers }`,
			want: `"followers" more than 1 time`,
		},
		"aliases split across an inline fragment": {
			query: `query Probe { run(id: "` + runID + `") { followers ... on Run { again: followers } } }`,
			want:  `"followers" more than 1 time`,
		},
		"aliases split across a directive-only inline fragment": {
			query: `query Probe { run(id: "` + runID + `") { followers ... @include(if: true) { again: followers } } }`,
			want:  `"followers" more than 1 time`,
		},
		"aliases split across two selections of the same root key": {
			query: `query Probe {
				r: run(id: "` + runID + `") { a: followers }
				r: run(id: "` + runID + `") { b: followers }
			}`,
			want: `"followers" more than 1 time`,
		},
		"aliases hidden in an operation that was not named": {
			query: `query Fine { run(id: "` + runID + `") { id } }
				query Probe { run(id: "` + runID + `") { followers again: followers } }`,
			want: `one operation`,
		},
		"one response key used for two fields": {
			query: `query Probe { run(id: "` + runID + `") { a: name a: summary } }`,
			want:  `response key "a"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkGraphQLQueryLimits(tc.query)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestCheckGraphQLQueryLimitsAllowsMergedSelections(t *testing.T) {
	const runID = "abcdefghijklmnopqrstuvwxyz"

	for name, query := range map[string]string{
		"the same field twice under one key": `query Q { run(id: "` + runID + `") { id id name } }`,
		"one alias per field":                `query Q { run(id: "` + runID + `") { runName: name summary } }`,
		"the same fragment spread twice":     `query Q { run(id: "` + runID + `") { ...F ...F } } fragment F on Run { followers }`,
		"a fragment and a field with the same key": `query Q { run(id: "` + runID + `") { followers ...F } }
			fragment F on Run { followers }`,
		"three root lookups":                            `query Q { ` + repeated(`a%d: run(id: "`+runID+`") { id }`, 3) + ` }`,
		"the same nested field under different parents": `query Q { run(id: "` + runID + `") { checklists { title items { title } } } }`,
		"punctuation and keywords inside strings":       `query Q { run(id: "{ a: followers b: followers } ... on \" #") { id } }`,
		"comments": "query Q { # a: followers b: followers {\n run(id: \"" + runID + "\") { id } }",
		"variables with defaults and directives": `query Q($id: String! = "x", $flag: Boolean = true) @dir {
			run(id: $id) { id @include(if: $flag) name @skip(if: false) }
		}`,
		"an anonymous query": `{ run(id: "` + runID + `") { id } }`,
		"one operation with several fragments": `query Q($id: String!) { run(id: $id) { ...F ...G } playbook(id: $id) { ...H } }
			fragment F on Run { id name }
			fragment G on Run { summary ...I }
			fragment H on Playbook { id title }
			fragment I on Run { followers }`,
		"fragments before and after the operation": `fragment F on Run { id }
			query Q { run(id: "` + runID + `") { ...F ...G } }
			fragment G on Run { name }`,
		"one operation with many fragments": `query Q { run(id: "` + runID + `") { ` + repeated("...F%d", 50) + ` } }` +
			repeated("fragment F%d on Run { id }", 50),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, checkGraphQLQueryLimits(query))
		})
	}
}

func TestCheckGraphQLQueryLimitsFailsClosed(t *testing.T) {
	for name, tc := range map[string]struct {
		query string
		want  string
	}{
		"an empty document":      {query: "", want: "no operation"},
		"an unterminated string": {query: `query Q { run(id: "abc) { id } }`, want: "unterminated string"},
		"an unterminated block":  {query: `query Q { run(id: "x") { id }`, want: "unexpected end"},
		"an unknown character":   {query: `query Q { run(id: "x") { id; } }`, want: "unexpected character"},
		"a block string":         {query: `query Q { run(id: """x""") { id } }`, want: "block strings are not supported"},
		"aliases hidden by a block string": {
			query: `query Q { run(id: [""" "]) { id } ` + repeated(`a%d: run(id: "x") { id }`, 10) + ` b: run(id: [" """]) { id } }`,
			want:  "block strings are not supported",
		},
		"a variable description": {query: `query Q($ "d" id: String!) { run(id: $id) { id } }`, want: "variable descriptions are not supported"},
		"adjacent strings":       {query: `query Q { run(id: ["a""b"]) { id } }`, want: "directly followed by a quote"},
		"aliases hidden by a variable description": {
			query: `query Q($"a""x\""" id: String!) { run(id: $id) { id } ` + repeated(`a%d: run(id: $id) { id }`, 10) + " } # \") { run(id: \"x\") { id } }",
			want:  "variable descriptions are not supported",
		},
		"an unknown fragment":         {query: `query Q { run(id: "x") { ...Missing } }`, want: `unknown fragment "Missing"`},
		"a fragment defined twice":    {query: `query Q { run(id: "x") { ...F } } fragment F on Run { id } fragment F on Run { name }`, want: "defined more than once"},
		"a fragment spreading itself": {query: `query Q { run(id: "x") { ...F } } fragment F on Run { id ...F }`, want: `fragment "F" spreads itself`},
		"fragments spreading each other": {
			query: `query Q { run(id: "x") { ...F } } fragment F on Run { ...G } fragment G on Run { id ...F }`,
			want:  "spreads itself",
		},
		"a fragment cycle through a nested field": {
			query: `query Q { run(id: "x") { ...F } } fragment F on Run { playbook { runs { ...F } } }`,
			want:  `fragment "F" spreads itself`,
		},
		"an over-long query": {
			query: `query Q { run(id: "x") { id } }` + strings.Repeat(" ", maxGraphQLQueryLength),
			want:  "maximum length",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkGraphQLQueryLimits(tc.query)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}

	t.Run("fragments that double at every level", func(t *testing.T) {
		// Each fragment uses the next twice under different fields, so the expanded query is
		// 2^n times larger than its text.
		var query strings.Builder
		query.WriteString(`query Q { run(id: "x") { ...F0 } }`)
		for i := range 14 {
			fmt.Fprintf(&query, " fragment F%d on Run { a { ...F%d } b { ...F%d } }", i, i+1, i+1)
		}
		query.WriteString(" fragment F14 on Run { id }")

		err := checkGraphQLQueryLimits(query.String())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "maximum of 2000 field selections")
	})

	t.Run("fragments spread twice on the same object", func(t *testing.T) {
		// Response keys merge, but execution expands each spread separately: 2^24 selections.
		var query strings.Builder
		query.WriteString(`query Q { run(id: "x") { ...F0 } }`)
		for i := range 24 {
			fmt.Fprintf(&query, " fragment F%d on Run { ...F%d ...F%d }", i, i+1, i+1)
		}
		query.WriteString(" fragment F24 on Run { id }")

		err := checkGraphQLQueryLimits(query.String())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "maximum of 2000 field selections")
	})

	t.Run("a fragment spread up to the limit", func(t *testing.T) {
		var query strings.Builder
		query.WriteString(`query Q { run(id: "x") { ...F0 } }`)
		for i := range 9 {
			fmt.Fprintf(&query, " fragment F%d on Run { ...F%d ...F%d }", i, i+1, i+1)
		}
		query.WriteString(" fragment F9 on Run { id name summary }")

		// 1 run + 2^9 * 3 fields = 1537 selections.
		assert.NoError(t, checkGraphQLQueryLimits(query.String()))
	})
}

func TestCheckGraphQLQueryLimitsRejectsMultipleOperations(t *testing.T) {
	const runID = "abcdefghijklmnopqrstuvwxyz"

	for name, query := range map[string]string{
		"two named queries":                 `query A { run(id: "` + runID + `") { id } } query B { run(id: "` + runID + `") { name } }`,
		"two named queries sharing a name":  `query Q { __typename } query Q { __typename }`,
		"two anonymous queries":             `{ __typename } { __typename }`,
		"an anonymous and a named query":    `{ __typename } query B { __typename }`,
		"a named and an anonymous query":    `query A { __typename } { __typename }`,
		"a query and a mutation":            `query A { __typename } mutation B { setRunFavorite(id: "` + runID + `", fav: true) }`,
		"a query and a subscription":        `query A { __typename } subscription B { __typename }`,
		"an anonymous query and a mutation": `{ __typename } mutation { setRunFavorite(id: "` + runID + `", fav: true) }`,
		"operations with variable definitions": `query A($id: String!) { run(id: $id) { id } }
			query B($id: String!, $flag: Boolean = true) { run(id: $id) { name @include(if: $flag) } }`,
		"operations sharing a fragment":      `query A { ...F } query B { ...F } fragment F on Query { __typename }`,
		"operations separated by a fragment": `query A { ...F } fragment F on Query { __typename } query B { ...F }`,
		"three mixed operations":             `query A { __typename } mutation B { __typename } { __typename }`,
	} {
		t.Run(name, func(t *testing.T) {
			err := checkGraphQLQueryLimits(query)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "one operation")
		})
	}
}

// operationsSharingFragment builds a document of many operations that all spread one fragment.
// graphql-go validates the fragment's variable uses once per operation that spreads it.
func operationsSharingFragment(operations int, operation func(i int) string, fragment string) string {
	var b strings.Builder
	for i := range operations {
		b.WriteString(operation(i))
		b.WriteString("\n")
	}
	b.WriteString(fragment)
	return b.String()
}

func variableUsesFragment(uses int) string {
	return `fragment F on Query{run(id:[` + strings.Repeat("$a ", uses) + `]){id}}`
}

func TestCheckGraphQLQueryLimitsRejectsManyOperationsSharingFragment(t *testing.T) {
	for name, query := range map[string]string{
		"operations without variable definitions": operationsSharingFragment(1000,
			func(i int) string { return fmt.Sprintf("query Q%d{...F}", i) },
			variableUsesFragment(5000)),
		"operations alternating variable types": operationsSharingFragment(200,
			func(i int) string {
				if i%2 == 0 {
					return fmt.Sprintf("query Q%d($a:String){...F}", i)
				}
				return fmt.Sprintf("query Q%d($a:Int){...F}", i)
			},
			variableUsesFragment(300)),
		"operations with an unknown variable type": operationsSharingFragment(400,
			func(i int) string { return fmt.Sprintf("query Q%d($a:Bogus){...F}", i) },
			variableUsesFragment(1000)),
		"operations sharing one variable type": operationsSharingFragment(700,
			func(i int) string { return fmt.Sprintf("query Q%d($a:String){...F}", i) },
			variableUsesFragment(4000)),
		"identical operations sharing one name": operationsSharingFragment(1300,
			func(int) string { return "query Q($a:[ID]){...F}" },
			`fragment F on Query{__typename}`),
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(query), maxGraphQLQueryLength)

			start := time.Now()
			err := checkGraphQLQueryLimits(query)
			assert.Less(t, time.Since(start), time.Second)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "one operation")
		})
	}
}

func TestGraphQLOverlapValidationLimit(t *testing.T) {
	schema, err := graphql.ParseSchema(SchemaFile, &RootResolver{}, baseGraphQLSchemaOpts()...)
	require.NoError(t, err)

	for name, query := range map[string]string{
		"unused fragment repeating one field": `query Q { __typename } fragment F on Run { ` + strings.Repeat("id ", 10000) + ` }`,
		// ~45k pairs: above the 10k cap but below graphql-go's own default of 100k.
		"unused fragment between the cap and the library default": `query Q { __typename } fragment F on Run { ` + strings.Repeat("id ", 300) + ` }`,
		"unused fragment pair": `query Q { __typename } fragment F on Playbook { ` + strings.Repeat("id ", 150) + ` } fragment G on Query { playbook(id: "a") { ...F } playbook(id: "a") { ...F } }`,
	} {
		t.Run(name, func(t *testing.T) {
			require.LessOrEqual(t, len(query), maxGraphQLQueryLength)

			start := time.Now()
			resp := schema.Exec(context.Background(), query, "Q", nil)
			assert.Less(t, time.Since(start), 30*time.Second)

			require.NotEmpty(t, resp.Errors)
			rules := []string{}
			for _, e := range resp.Errors {
				rules = append(rules, e.Rule)
			}
			assert.Contains(t, rules, "OverlapValidationLimitExceeded")
		})
	}

	t.Run("webapp documents still validate", func(t *testing.T) {
		for name, document := range webappDocuments(t) {
			for _, e := range schema.Validate(document) {
				assert.NotEqual(t, "OverlapValidationLimitExceeded", e.Rule, name)
			}
		}
	})
}

func TestStripTypenameKeys(t *testing.T) {
	vars := map[string]interface{}{
		"__typename": "X",
		"updates": map[string]interface{}{
			"checklists": []interface{}{
				map[string]interface{}{"__typename": "Checklist", "title": "t", "items": []interface{}{
					map[string]interface{}{"__typename": "ChecklistItem", "title": "i"},
				}},
			},
		},
	}
	vars["__typename"] = "playbook-id" // a variable that happens to be named __typename
	stripVariableTypenames(vars)
	stripVariableTypenames(nil)

	item := vars["updates"].(map[string]interface{})["checklists"].([]interface{})[0].(map[string]interface{})
	assert.Equal(t, "playbook-id", vars["__typename"])
	assert.NotContains(t, item, "__typename")
	assert.Equal(t, "t", item["title"])
	assert.NotContains(t, item["items"].([]interface{})[0], "__typename")
}

func TestSafeExecRecoversParserPanics(t *testing.T) {
	schema, err := graphql.ParseSchema(SchemaFile, &RootResolver{}, graphql.UseFieldResolvers())
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		query         string
		bareExecPanic bool
	}{
		"invalid escape in overlapping args": {query: `query Q { playbook(id: "\777") { id } playbook(id: "\777") { id } }`, bareExecPanic: true},
		// graphql-go v1.11.2 no longer panics here; safeExec must still return an error response.
		"out of range int in overlapping args": {query: `query Q { playbook(id: 99999999999999999999) { id } playbook(id: 99999999999999999999) { id } }`},
	} {
		query := tc.query
		t.Run(name, func(t *testing.T) {
			if tc.bareExecPanic {
				require.Panics(t, func() { schema.Exec(context.Background(), query, "Q", nil) }, "bare Exec should panic")
			}

			var resp *graphql.Response
			require.NotPanics(t, func() {
				resp = safeExec(schema, context.Background(), query, "Q", nil, logrus.New())
			})
			require.NotEmpty(t, resp.Errors)
		})
	}
}

func TestCheckGraphQLQueryLimitsBoundsVariableNameLength(t *testing.T) {
	assert.NoError(t, checkGraphQLQueryLimits(`query Q($`+strings.Repeat("a", maxVariableNameLength)+`: String) { __typename }`))
	assert.Error(t, checkGraphQLQueryLimits(`query Q($`+strings.Repeat("a", maxVariableNameLength+1)+`: String) { __typename }`))
}

func TestCheckGraphQLVariableLimits(t *testing.T) {
	objects := func(n int) []interface{} {
		values := make([]interface{}, n)
		for i := range values {
			values[i] = map[string]interface{}{}
		}
		return values
	}
	var deep interface{} = map[string]interface{}{}
	for range 9000 {
		deep = []interface{}{deep}
	}

	for name, tc := range map[string]struct {
		variables map[string]interface{}
		accepted  bool
	}{
		"no variables":                 {accepted: true},
		"scalars only":                 {variables: map[string]interface{}{"a": "x", "b": []interface{}{"x", 1.0, true, nil}}, accepted: true},
		"objects at the limit":         {variables: map[string]interface{}{"a": objects(maxVariableObjects)}, accepted: true},
		"a deeply nested list":         {variables: map[string]interface{}{"a": deep}, accepted: true},
		"objects past the limit":       {variables: map[string]interface{}{"a": objects(maxVariableObjects + 1)}},
		"objects split across names":   {variables: map[string]interface{}{"a": objects(maxVariableObjects / 2), "b": objects(maxVariableObjects/2 + 1)}},
		"objects nested inside object": {variables: map[string]interface{}{"a": map[string]interface{}{"checklists": []interface{}{map[string]interface{}{"items": objects(maxVariableObjects)}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkGraphQLVariableLimits(tc.variables)
			if tc.accepted {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}
