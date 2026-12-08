// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"fmt"

	"github.com/pkg/errors"
)

const (
	// maxGraphQLQueryLength bounds the query document. The largest document the webapp sends is
	// about 5 KB; checklists in updatePlaybook travel in variables, which this does not count.
	maxGraphQLQueryLength = 32 * 1024

	// maxGraphQLOverlapPairs bounds the overlapping-field comparisons graphql-go makes while
	// validating a document, including fragments no operation uses. Webapp documents need under 100.
	maxGraphQLOverlapPairs = 10_000

	// maxRootFieldKeys bounds how many response keys may resolve the same root field. Root
	// lookups each hydrate a record, and the webapp asks for at most two of the same kind.
	maxRootFieldKeys = 3

	// maxNestedFieldKeys bounds how many response keys may resolve the same nested field. Every
	// alias of a field resolves it again, so one key is all a client needs below the root.
	maxNestedFieldKeys = 1

	// maxQueryFieldSelections bounds the field selections an operation expands into. Execution
	// expands every fragment spread separately, so fragments that spread the next one twice grow
	// exponentially while the query text grows linearly.
	maxQueryFieldSelections = 2000

	// maxGraphQLOperations bounds the operations in a document. graphql-go validates variable uses
	// once per operation that spreads a fragment or shares the requested name, so validation cost
	// grows with the operation count. Webapp documents each hold one operation.
	maxGraphQLOperations = 1

	// maxVariableTypeListDepth bounds the list nesting of a variable type. graphql-go builds a path
	// string per element of a variable value that grows with the nesting. Webapp variable types
	// nest at most one list.
	maxVariableTypeListDepth = 3

	// maxVariableNameLength bounds a variable name. graphql-go formats a path that starts with the
	// name for every list element and input object field of the supplied value. The longest
	// webapp variable name is under 20 characters.
	maxVariableNameLength = 32

	// maxVariableObjects bounds the JSON objects across all supplied variables. graphql-go
	// validates every field of an input object's type for each object supplied, whether the
	// object sets it or not. The largest webapp payload, updatePlaybook's checklists, needs about
	// 150 bytes per item, so the body limit admits a few thousand real items.
	maxVariableObjects = 10_000

	maxQuerySelectionDepth = 16
)

// checkGraphQLVariableLimits rejects supplied variables holding more JSON objects than
// maxVariableObjects. It walks the values without recursion, so nesting depth cannot exhaust
// the stack.
func checkGraphQLVariableLimits(variables map[string]interface{}) error {
	pending := make([]interface{}, 0, len(variables))
	for _, value := range variables {
		pending = append(pending, value)
	}

	objects := 0
	for len(pending) > 0 {
		value := pending[len(pending)-1]
		pending = pending[:len(pending)-1]

		switch t := value.(type) {
		case map[string]interface{}:
			objects++
			if objects > maxVariableObjects {
				return errors.Errorf("variables exceed the maximum of %d objects", maxVariableObjects)
			}
			for _, child := range t {
				pending = append(pending, child)
			}
		case []interface{}:
			pending = append(pending, t...)
		}
	}

	return nil
}

// checkGraphQLQueryLimits rejects documents that would resolve the same field under several
// response keys, which multiplies resolver and response cost without growing the request,
// documents with more than one operation, and variable definitions that make validating the
// supplied variables costly. It runs before validation and execution and fails closed: anything
// it cannot parse is rejected.
func checkGraphQLQueryLimits(query string) error {
	if len(query) > maxGraphQLQueryLength {
		return errors.Errorf("query exceeds the maximum length of %d bytes", maxGraphQLQueryLength)
	}

	doc, err := parseGraphQLDocument(query)
	if err != nil {
		return errors.Wrap(err, "unable to parse query")
	}
	if len(doc.operations) > maxGraphQLOperations {
		return errors.New("query must contain exactly one operation")
	}

	expansion := &expansionCounter{fragments: doc.fragments, costs: map[string]int{}, expanding: map[string]bool{}}
	checker := &queryLimitChecker{fragments: doc.fragments}
	for _, operation := range doc.operations {
		cost, err := expansion.selectionSetCost(operation)
		if err != nil {
			return err
		}
		if cost > maxQueryFieldSelections {
			return errors.Errorf("query exceeds the maximum of %d field selections", maxQueryFieldSelections)
		}

		if err := checker.checkSelectionSets([][]gqlSelection{operation}, 0); err != nil {
			return err
		}
	}

	return nil
}

// expansionCounter counts field selections the way execution expands them: every spread of a
// fragment adds all of its selections again. Fragment costs are memoized and saturate just above
// the limit, so the count stays linear in the query text however much it would expand.
type expansionCounter struct {
	fragments map[string][]gqlSelection
	costs     map[string]int
	expanding map[string]bool
}

func (e *expansionCounter) selectionSetCost(set []gqlSelection) (int, error) {
	total := 0
	for _, selection := range set {
		var cost int
		var err error
		switch {
		case selection.field != nil:
			cost, err = e.selectionSetCost(selection.field.children)
			cost++
		case selection.spread != "":
			cost, err = e.fragmentCost(selection.spread)
		default:
			cost, err = e.selectionSetCost(selection.inline)
		}
		if err != nil {
			return 0, err
		}
		total = min(total+cost, maxQueryFieldSelections+1)
	}
	return total, nil
}

func (e *expansionCounter) fragmentCost(name string) (int, error) {
	if cost, ok := e.costs[name]; ok {
		return cost, nil
	}
	if e.expanding[name] {
		return 0, errors.Errorf("fragment %q spreads itself", name)
	}
	fragment, ok := e.fragments[name]
	if !ok {
		return 0, errors.Errorf("unknown fragment %q", name)
	}

	e.expanding[name] = true
	cost, err := e.selectionSetCost(fragment)
	delete(e.expanding, name)
	if err != nil {
		return 0, err
	}

	e.costs[name] = cost
	return cost, nil
}

// queryLimitChecker runs after expansionCounter, which has rejected unknown fragments and
// cycles and bounded the expanded size.
type queryLimitChecker struct {
	fragments map[string][]gqlSelection
}

type fieldGroup struct {
	name     string
	children [][]gqlSelection
}

// checkSelectionSets checks the merged selection sets of one response object: the same response
// key requested in several places, including through fragments, resolves once with the union of
// its sub-selections, so those are checked together one level down.
func (c *queryLimitChecker) checkSelectionSets(sets [][]gqlSelection, depth int) error {
	if depth > maxQuerySelectionDepth {
		return errors.Errorf("query exceeds the maximum selection depth of %d", maxQuerySelectionDepth)
	}

	groups := map[string]*fieldGroup{}
	var keys []string
	if err := c.collectFields(sets, groups, &keys, map[string]bool{}); err != nil {
		return err
	}

	limit := maxNestedFieldKeys
	if depth == 0 {
		limit = maxRootFieldKeys
	}
	keysPerField := map[string]int{}
	for _, key := range keys {
		name := groups[key].name
		keysPerField[name]++
		if keysPerField[name] > limit {
			return errors.Errorf("query requests the field %q more than %d %s", name, limit, pluralTimes(limit))
		}
	}

	for _, key := range keys {
		if children := groups[key].children; len(children) > 0 {
			if err := c.checkSelectionSets(children, depth+1); err != nil {
				return err
			}
		}
	}

	return nil
}

// collectFields gathers the fields of merged selection sets by response key. A fragment spread
// more than once adds the same keys again, so each is collected once per object.
func (c *queryLimitChecker) collectFields(sets [][]gqlSelection, groups map[string]*fieldGroup, keys *[]string, visited map[string]bool) error {
	for _, set := range sets {
		for _, selection := range set {
			switch {
			case selection.field != nil:
				field := selection.field
				group, ok := groups[field.key]
				if !ok {
					group = &fieldGroup{name: field.name}
					groups[field.key] = group
					*keys = append(*keys, field.key)
				} else if group.name != field.name {
					return errors.Errorf("response key %q is used for different fields", field.key)
				}
				if len(field.children) > 0 {
					group.children = append(group.children, field.children)
				}

			case selection.spread != "":
				if visited[selection.spread] {
					continue
				}
				visited[selection.spread] = true
				if err := c.collectFields([][]gqlSelection{c.fragments[selection.spread]}, groups, keys, visited); err != nil {
					return err
				}

			default:
				if err := c.collectFields([][]gqlSelection{selection.inline}, groups, keys, visited); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func pluralTimes(n int) string {
	if n == 1 {
		return "time"
	}
	return "times"
}

// gqlSelection is one entry of a selection set: a field, a fragment spread or an inline fragment.
type gqlSelection struct {
	field  *gqlField
	spread string
	inline []gqlSelection
}

type gqlField struct {
	name     string
	key      string
	children []gqlSelection
}

type gqlDocument struct {
	operations [][]gqlSelection
	fragments  map[string][]gqlSelection
}

// parseGraphQLDocument reads only what the limit check needs: operations, their variable
// definitions, fragment definitions and their selection sets. Arguments, default values and
// directives are skipped, since the schema validates them during execution.
func parseGraphQLDocument(query string) (*gqlDocument, error) {
	p := &gqlParser{lexer: gqlLexer{src: query}}
	if err := p.advance(); err != nil {
		return nil, err
	}

	doc := &gqlDocument{fragments: map[string][]gqlSelection{}}
	for p.tok.kind != tokEOF {
		switch {
		case p.isPunct("{"):
			set, err := p.parseSelectionSet()
			if err != nil {
				return nil, err
			}
			doc.operations = append(doc.operations, set)

		case p.isName("query"), p.isName("mutation"), p.isName("subscription"):
			if err := p.advance(); err != nil {
				return nil, err
			}
			if p.tok.kind == tokName {
				if err := p.advance(); err != nil {
					return nil, err
				}
			}
			if p.isPunct("(") {
				if err := p.parseVariableDefinitions(); err != nil {
					return nil, err
				}
			}
			if err := p.skipDirectives(); err != nil {
				return nil, err
			}
			set, err := p.parseSelectionSet()
			if err != nil {
				return nil, err
			}
			doc.operations = append(doc.operations, set)

		case p.isName("fragment"):
			if err := p.advance(); err != nil {
				return nil, err
			}
			name, err := p.expectName()
			if err != nil {
				return nil, err
			}
			if _, exists := doc.fragments[name]; exists {
				return nil, errors.Errorf("fragment %q is defined more than once", name)
			}
			if !p.isName("on") {
				return nil, p.unexpected()
			}
			if err = p.advance(); err != nil {
				return nil, err
			}
			if _, err = p.expectName(); err != nil {
				return nil, err
			}
			if err = p.skipDirectives(); err != nil {
				return nil, err
			}
			set, err := p.parseSelectionSet()
			if err != nil {
				return nil, err
			}
			doc.fragments[name] = set

		default:
			return nil, p.unexpected()
		}
	}

	if len(doc.operations) == 0 {
		return nil, errors.New("document has no operation")
	}

	return doc, nil
}

type gqlParser struct {
	lexer gqlLexer
	tok   gqlToken
}

func (p *gqlParser) advance() error {
	tok, err := p.lexer.next()
	if err != nil {
		return err
	}
	p.tok = tok
	return nil
}

func (p *gqlParser) isPunct(value string) bool {
	return p.tok.kind == tokPunct && p.tok.value == value
}

func (p *gqlParser) isName(value string) bool {
	return p.tok.kind == tokName && p.tok.value == value
}

func (p *gqlParser) unexpected() error {
	if p.tok.kind == tokEOF {
		return errors.New("unexpected end of query")
	}
	return errors.Errorf("unexpected %q at offset %d", p.tok.value, p.tok.offset)
}

func (p *gqlParser) expectName() (string, error) {
	if p.tok.kind != tokName {
		return "", p.unexpected()
	}
	name := p.tok.value
	return name, p.advance()
}

func (p *gqlParser) expectPunct(value string) error {
	if !p.isPunct(value) {
		return p.unexpected()
	}
	return p.advance()
}

// parseVariableDefinitions reads `( $name: Type = Default @directives ... )`. graphql-go validates
// a supplied value once per definition of its name, so each name may be defined only once, and
// no longer than maxVariableNameLength.
func (p *gqlParser) parseVariableDefinitions() error {
	if err := p.expectPunct("("); err != nil {
		return err
	}

	defined := map[string]bool{}
	for !p.isPunct(")") {
		if err := p.expectPunct("$"); err != nil {
			return err
		}
		name, err := p.expectName()
		if err != nil {
			return err
		}
		if len(name) > maxVariableNameLength {
			return errors.Errorf("variable name exceeds the maximum length of %d characters", maxVariableNameLength)
		}
		if defined[name] {
			return errors.Errorf("variable %q is defined more than once", "$"+name)
		}
		defined[name] = true

		if err = p.expectPunct(":"); err != nil {
			return err
		}
		if err = p.parseVariableType(name); err != nil {
			return err
		}
		if p.isPunct("=") {
			if err = p.advance(); err != nil {
				return err
			}
			if err = p.skipValue(); err != nil {
				return err
			}
		}
		if err = p.skipDirectives(); err != nil {
			return err
		}
	}

	return p.advance()
}

// parseVariableType reads a type, which is a name wrapped in lists, each level optionally non-null.
func (p *gqlParser) parseVariableType(variable string) error {
	depth := 0
	for p.isPunct("[") {
		depth++
		if depth > maxVariableTypeListDepth {
			return errors.Errorf("variable %q type nests lists more than %d levels", "$"+variable, maxVariableTypeListDepth)
		}
		if err := p.advance(); err != nil {
			return err
		}
	}

	if _, err := p.expectName(); err != nil {
		return err
	}
	for range depth {
		if p.isPunct("!") {
			if err := p.advance(); err != nil {
				return err
			}
		}
		if err := p.expectPunct("]"); err != nil {
			return err
		}
	}
	if p.isPunct("!") {
		return p.advance()
	}
	return nil
}

func (p *gqlParser) skipValue() error {
	switch {
	case p.isPunct("["):
		return p.skipBalanced("[", "]")
	case p.isPunct("{"):
		return p.skipBalanced("{", "}")
	case p.tok.kind == tokValue, p.tok.kind == tokName:
		return p.advance()
	}
	return p.unexpected()
}

func (p *gqlParser) parseSelectionSet() ([]gqlSelection, error) {
	if err := p.expectPunct("{"); err != nil {
		return nil, err
	}

	var set []gqlSelection
	for !p.isPunct("}") {
		selection, err := p.parseSelection()
		if err != nil {
			return nil, err
		}
		set = append(set, selection)
	}
	if len(set) == 0 {
		return nil, errors.New("empty selection set")
	}

	return set, p.advance()
}

func (p *gqlParser) parseSelection() (gqlSelection, error) {
	if p.isPunct("...") {
		if err := p.advance(); err != nil {
			return gqlSelection{}, err
		}

		if p.tok.kind == tokName && p.tok.value != "on" {
			name := p.tok.value
			if err := p.advance(); err != nil {
				return gqlSelection{}, err
			}
			return gqlSelection{spread: name}, p.skipDirectives()
		}

		if p.isName("on") {
			if err := p.advance(); err != nil {
				return gqlSelection{}, err
			}
			if _, err := p.expectName(); err != nil {
				return gqlSelection{}, err
			}
		}
		if err := p.skipDirectives(); err != nil {
			return gqlSelection{}, err
		}
		set, err := p.parseSelectionSet()
		return gqlSelection{inline: set}, err
	}

	name, err := p.expectName()
	if err != nil {
		return gqlSelection{}, err
	}
	field := &gqlField{name: name, key: name}
	if p.isPunct(":") {
		if err = p.advance(); err != nil {
			return gqlSelection{}, err
		}
		if field.name, err = p.expectName(); err != nil {
			return gqlSelection{}, err
		}
	}
	if p.isPunct("(") {
		if err = p.skipBalanced("(", ")"); err != nil {
			return gqlSelection{}, err
		}
	}
	if err = p.skipDirectives(); err != nil {
		return gqlSelection{}, err
	}
	if p.isPunct("{") {
		if field.children, err = p.parseSelectionSet(); err != nil {
			return gqlSelection{}, err
		}
	}

	return gqlSelection{field: field}, nil
}

func (p *gqlParser) skipDirectives() error {
	for p.isPunct("@") {
		if err := p.advance(); err != nil {
			return err
		}
		if _, err := p.expectName(); err != nil {
			return err
		}
		if p.isPunct("(") {
			if err := p.skipBalanced("(", ")"); err != nil {
				return err
			}
		}
	}
	return nil
}

// skipBalanced skips from an opening punctuator to its matching close. Strings are single tokens,
// so delimiters inside argument values cannot unbalance it.
func (p *gqlParser) skipBalanced(open, closing string) error {
	depth := 0
	for {
		switch {
		case p.tok.kind == tokEOF:
			return p.unexpected()
		case p.isPunct(open):
			depth++
		case p.isPunct(closing):
			depth--
		}
		if err := p.advance(); err != nil {
			return err
		}
		if depth == 0 {
			return nil
		}
	}
}

type gqlTokenKind int

const (
	tokEOF gqlTokenKind = iota
	tokName
	tokPunct
	tokValue
)

type gqlToken struct {
	kind   gqlTokenKind
	value  string
	offset int
}

type gqlLexer struct {
	src         string
	pos         int
	afterDollar bool
}

func (l *gqlLexer) next() (gqlToken, error) {
	tok, err := l.scan()
	l.afterDollar = err == nil && tok.kind == tokPunct && tok.value == "$"
	return tok, err
}

func (l *gqlLexer) scan() (gqlToken, error) {
	l.skipIgnored()
	if l.pos >= len(l.src) {
		return gqlToken{kind: tokEOF, offset: l.pos}, nil
	}

	start := l.pos
	ch := l.src[l.pos]
	switch {
	case isNameStart(ch):
		for l.pos < len(l.src) && isNameContinue(l.src[l.pos]) {
			l.pos++
		}
		return gqlToken{kind: tokName, value: l.src[start:l.pos], offset: start}, nil

	case ch == '-' || isDigit(ch):
		l.pos++
		for l.pos < len(l.src) && (isNameContinue(l.src[l.pos]) || l.src[l.pos] == '.' || l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		return gqlToken{kind: tokValue, value: l.src[start:l.pos], offset: start}, nil

	case ch == '"':
		// graphql-go reads a string after `$` as a variable description, and reads a description
		// directly followed by a quote as raw text up to the next `"""`, ignoring escapes.
		if l.afterDollar {
			return gqlToken{}, errors.Errorf("variable descriptions are not supported at offset %d", start)
		}
		if err := l.skipString(); err != nil {
			return gqlToken{}, err
		}
		if l.pos < len(l.src) && l.src[l.pos] == '"' {
			return gqlToken{}, errors.Errorf("a string directly followed by a quote is not supported at offset %d", start)
		}
		return gqlToken{kind: tokValue, value: `""`, offset: start}, nil

	case ch == '.':
		if len(l.src)-l.pos >= 3 && l.src[l.pos:l.pos+3] == "..." {
			l.pos += 3
			return gqlToken{kind: tokPunct, value: "...", offset: start}, nil
		}

	case ch == '!' || ch == '$' || ch == '&' || ch == '(' || ch == ')' || ch == ':' || ch == '=' ||
		ch == '@' || ch == '[' || ch == ']' || ch == '{' || ch == '|' || ch == '}':
		l.pos++
		return gqlToken{kind: tokPunct, value: string(ch), offset: start}, nil
	}

	return gqlToken{}, fmt.Errorf("unexpected character %q at offset %d", ch, start)
}

func (l *gqlLexer) skipIgnored() {
	for l.pos < len(l.src) {
		switch ch := l.src[l.pos]; {
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ',':
			l.pos++
		case ch == '#':
			for l.pos < len(l.src) && l.src[l.pos] != '\n' && l.src[l.pos] != '\r' {
				l.pos++
			}
		case len(l.src)-l.pos >= 3 && l.src[l.pos:l.pos+3] == "\uFEFF":
			l.pos += 3
		default:
			return
		}
	}
}

func (l *gqlLexer) skipString() error {
	start := l.pos
	// graphql-go reads `"""` in a query as an empty string followed by a new string, so a block
	// string here would hide selections from this check that the executor still runs.
	if len(l.src)-l.pos >= 3 && l.src[l.pos:l.pos+3] == `"""` {
		return errors.Errorf("block strings are not supported at offset %d", start)
	}

	l.pos++
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case '\\':
			l.pos += 2
		case '"':
			l.pos++
			return nil
		case '\n', '\r':
			return errors.Errorf("unterminated string at offset %d", start)
		default:
			l.pos++
		}
	}
	return errors.Errorf("unterminated string at offset %d", start)
}

func isNameStart(ch byte) bool {
	return ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

func isNameContinue(ch byte) bool {
	return isNameStart(ch) || isDigit(ch)
}

func isDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}
