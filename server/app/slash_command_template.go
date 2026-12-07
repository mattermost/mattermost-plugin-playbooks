// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

const (
	maxSlashCommandValueRunes  = 256
	maxSlashCommandValuesRunes = MaxRunNameLength
	// maxSlashPlaceholderRunes is the longest {name} treated as a variable.
	// A longer span, or a brace with no closing '}', is literal text. That keeps
	// the scan linear and avoids a lookup of an unbounded name.
	maxSlashPlaceholderRunes = 255
)

// slashCommandValue is one substituted value, already split into elements that are
// validated on their own and then joined with a comma. TrustedMention allows a single
// leading @ on each element; only the username formatters set it.
type slashCommandValue struct {
	Elements       []string
	TrustedMention bool
}

// slashCommandVars supplies values for one resolution. Lookup is called once per {Name}.
// known is false when the name is neither a system token nor a run field; those braces stay literal.
// Dollar maps $name (including the dollar sign) to an already-trimmed summary value.
type slashCommandVars struct {
	Lookup func(name string) (slashCommandValue, bool, error)
	Dollar map[string]string
}

type slashCommandVariableError struct {
	msg string
}

func (e *slashCommandVariableError) Error() string { return e.msg }

func (e *slashCommandVariableError) Unwrap() error { return ErrSlashCommandVariable }

func slashCommandVariableErrorf(format string, args ...any) error {
	return &slashCommandVariableError{msg: fmt.Sprintf(format, args...)}
}

var (
	slashDollarPattern  = regexp.MustCompile(`^\$[A-Za-z0-9_]+`)
	slashElementPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}._:/+,#=?&%-]+$`)
)

var errSlashCommandInvariant = errors.New("slash command variable substitution broke argument boundaries")

// resolveSlashCommand substitutes {Name} and $name in a slash command.
// The command is tokenized once, before any value is inserted, so a value cannot add
// arguments, flags, lines, or a second command. Commands with no variables are returned unchanged.
func resolveSlashCommand(command string, vars slashCommandVars) (string, error) {
	if vars.Lookup == nil {
		vars.Lookup = func(string) (slashCommandValue, bool, error) {
			return slashCommandValue{}, false, nil
		}
	}
	if vars.Dollar == nil {
		vars.Dollar = map[string]string{}
	}

	trimmed := strings.TrimSpace(command)
	triggerEnd := indexOfFirstSpace(trimmed)
	pieces, hasVar, err := scanSlashPieces(trimmed, triggerEnd, vars)
	if err != nil {
		return "", err
	}
	if !hasVar {
		return command, nil
	}

	built, nArgs, trigger, err := assembleSlashCommand(trimmed[:triggerEnd], pieces)
	if err != nil {
		return "", err
	}
	if err := checkSlashCommandInvariant(built, trigger, nArgs); err != nil {
		return "", err
	}
	return built, nil
}

// closingBraces is the index of the next '}' at or after each byte, or -1.
// Built once so every '{' does not rescan the rest of the command.
func closingBraces(s string) []int {
	next := make([]int, len(s)+1)
	next[len(s)] = -1
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '}' {
			next[i] = i
		} else {
			next[i] = next[i+1]
		}
	}
	return next
}

// slashBraceAt returns the {name} that starts at s[i]. The name is trimmed.
// A missing '}', an empty {}, or a name longer than maxSlashPlaceholderRunes is not a placeholder.
func slashBraceAt(s string, i int, nextClose []int) (matchLen int, name string, ok bool) {
	closeAt := nextClose[i+1]
	if closeAt < 0 {
		return 0, "", false
	}
	raw := s[i+1 : closeAt]
	if raw == "" || len(raw) > maxSlashPlaceholderRunes*utf8.UTFMax {
		return 0, "", false
	}
	if utf8.RuneCountInString(raw) > maxSlashPlaceholderRunes {
		return 0, "", false
	}
	return closeAt - i + 1, strings.TrimSpace(raw), true
}

type slashPiece struct {
	literal   string
	isVar     bool
	label     string
	value     slashCommandValue
	lookupErr error
}

func scanSlashPieces(trimmed string, triggerEnd int, vars slashCommandVars) ([]slashPiece, bool, error) {
	var pieces []slashPiece
	var literal strings.Builder
	hasVar := false

	flush := func() {
		if literal.Len() == 0 {
			return
		}
		pieces = append(pieces, slashPiece{literal: literal.String()})
		literal.Reset()
	}

	nextClose := closingBraces(trimmed)
	for i := 0; i < len(trimmed); {
		if trimmed[i] == '{' {
			if matchLen, name, ok := slashBraceAt(trimmed, i, nextClose); ok {
				value, known, lookupErr := vars.Lookup(name)
				if known || (lookupErr != nil && errors.Is(lookupErr, ErrSlashCommandVariable)) {
					if i < triggerEnd {
						return nil, false, slashCommandVariableErrorf("variables are not allowed in the command name: {%s}", name)
					}
					flush()
					label := "{" + name + "}"
					if lookupErr != nil && !errors.Is(lookupErr, ErrSlashCommandVariable) {
						logrus.WithError(lookupErr).WithField("variable", name).Warn("slash command variable could not be resolved")
						lookupErr = slashCommandVariableErrorf("{%s} could not be resolved", name)
					}
					pieces = append(pieces, slashPiece{
						isVar:     true,
						label:     label,
						value:     value,
						lookupErr: lookupErr,
					})
					hasVar = true
					i += matchLen
					continue
				}
			}
			literal.WriteByte('{')
			i++
			continue
		}
		rest := trimmed[i:]
		if rest[0] == '$' {
			if m := slashDollarPattern.FindString(rest); m != "" {
				if i < triggerEnd {
					return nil, false, slashCommandVariableErrorf("variables are not allowed in the command name: %s", m)
				}
				flush()
				val, ok := vars.Dollar[m]
				var lookupErr error
				var value slashCommandValue
				if !ok || val == "" {
					lookupErr = slashCommandVariableErrorf("Found undefined or empty variable in slash command: %s", m)
				} else {
					value = slashCommandValue{Elements: []string{val}}
				}
				pieces = append(pieces, slashPiece{
					isVar:     true,
					label:     m,
					value:     value,
					lookupErr: lookupErr,
				})
				hasVar = true
				i += len(m)
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(rest)
		if size < 1 {
			size = 1
		}
		literal.WriteString(rest[:size])
		i += size
	}
	flush()
	return pieces, hasVar, nil
}

type slashArgPiece struct {
	text       string
	variable   *slashPiece
	startsArg  bool
	startsLine bool
}

func assembleSlashCommand(trigger string, pieces []slashPiece) (string, int, string, error) {
	inTrigger := true
	var pendingSep strings.Builder
	var current []slashArgPiece
	argOpen := false
	var args [][]slashArgPiece
	var seps []string
	var trailing string

	endArg := func() {
		if !argOpen {
			return
		}
		args = append(args, current)
		seps = append(seps, pendingSep.String())
		current = nil
		pendingSep.Reset()
		argOpen = false
	}

	writeLiteral := func(text string, isSpace bool) {
		if text == "" {
			return
		}
		if isSpace {
			if inTrigger {
				inTrigger = false
				pendingSep.WriteString(text)
				return
			}
			if argOpen {
				endArg()
			}
			pendingSep.WriteString(text)
			return
		}
		if inTrigger {
			return
		}
		current = append(current, slashArgPiece{text: text})
		argOpen = true
	}

	for i := range pieces {
		piece := &pieces[i]
		if !piece.isVar {
			for _, part := range splitKeepingSpaces(piece.literal) {
				writeLiteral(part.text, part.space)
			}
			continue
		}
		if inTrigger {
			return "", 0, trigger, errSlashCommandInvariant
		}
		startsArg := !argOpen
		startsLine := false
		if startsArg {
			startsLine = strings.ContainsAny(pendingSep.String(), "\n\r")
		} else if argTextIsOnlyQuotes(current) {
			// /cmd "{Zone}" still starts an argument once a quote-aware parser strips the quotes.
			startsArg = true
		}
		current = append(current, slashArgPiece{
			variable:   piece,
			startsArg:  startsArg,
			startsLine: startsLine,
		})
		argOpen = true
	}
	if argOpen {
		endArg()
	} else if !inTrigger {
		trailing = pendingSep.String()
	}

	var out strings.Builder
	out.WriteString(trigger)
	var totalRunes int
	for i, arg := range args {
		sep := seps[i]
		if i == 0 {
			// Mattermost splits the trigger with IndexFunc(unicode.IsSpace) but then
			// skips only one byte. A multibyte space would leave invalid UTF-8 in the
			// argument text, so a substituted command uses an ordinary space there.
			sep = normalizeMultibyteTriggerSeparator(sep)
		}
		out.WriteString(sep)
		for _, part := range arg {
			if part.variable == nil {
				out.WriteString(part.text)
				continue
			}
			joined, err := validateSlashVariable(part.variable, part.startsArg, part.startsLine)
			if err != nil {
				return "", 0, trigger, err
			}
			totalRunes += utf8.RuneCountInString(joined)
			if totalRunes > maxSlashCommandValuesRunes {
				return "", 0, trigger, slashCommandVariableErrorf("substituted slash command values are longer than %d characters", maxSlashCommandValuesRunes)
			}
			out.WriteString(joined)
		}
	}
	out.WriteString(trailing)
	return out.String(), len(args), trigger, nil
}

func validateSlashVariable(piece *slashPiece, startsArg, startsLine bool) (string, error) {
	if piece.lookupErr != nil {
		return "", piece.lookupErr
	}
	joined := strings.Join(piece.value.Elements, ",")
	if joined == "" || len(piece.value.Elements) == 0 {
		return "", slashCommandVariableErrorf("Variable %s has no value", piece.label)
	}
	for _, element := range piece.value.Elements {
		if !slashElementAllowed(element, piece.value.TrustedMention) {
			return "", slashCommandVariableErrorf("Variable %s contains characters that are not allowed in slash commands; only letters, numbers and . _ - : / + , # = ? & %% are allowed.", piece.label)
		}
	}
	if utf8.RuneCountInString(joined) > maxSlashCommandValueRunes {
		return "", slashCommandVariableErrorf("Variable %s is longer than %d characters", piece.label, maxSlashCommandValueRunes)
	}
	if startsArg && strings.HasPrefix(joined, "-") {
		return "", slashCommandVariableErrorf("Variable %s cannot start with '-' when it is a separate argument", piece.label)
	}
	if startsLine && strings.HasPrefix(joined, "/") {
		return "", slashCommandVariableErrorf("Variable %s cannot start with '/' at the beginning of a line", piece.label)
	}
	return joined, nil
}

func argTextIsOnlyQuotes(parts []slashArgPiece) bool {
	if len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if part.variable != nil || part.text == "" {
			return false
		}
		for _, r := range part.text {
			if r != '"' && r != '\'' {
				return false
			}
		}
	}
	return true
}

func slashElementAllowed(element string, trustedMention bool) bool {
	if element == "" {
		return false
	}
	body := element
	if trustedMention && strings.HasPrefix(element, "@") {
		body = strings.TrimPrefix(element, "@")
		if body == "" || strings.Contains(body, "@") {
			return false
		}
	}
	first := true
	for _, r := range body {
		if first && unicode.IsMark(r) {
			return false
		}
		first = false
		if isBlankLetter(r) || isDefaultIgnorable(r) {
			return false
		}
	}
	return slashElementPattern.MatchString(body)
}

func isDefaultIgnorable(r rune) bool {
	switch r {
	case '\u034F', '\u115F', '\u1160', '\u17B4', '\u17B5', '\u180E':
		return true
	}
	if r >= '\u180B' && r <= '\u180F' {
		return true
	}
	if r >= '\uFE00' && r <= '\uFE0F' {
		return true
	}
	return r >= '\U000E0100' && r <= '\U000E01EF'
}

func isBlankLetter(r rune) bool {
	switch r {
	case '\u115F', '\u1160', '\u3164', '\uFFA0':
		return true
	default:
		return false
	}
}

func checkSlashCommandInvariant(out, trigger string, nArgs int) error {
	fields := strings.Fields(out)
	if len(fields) == 0 || fields[0] != trigger || len(fields) != 1+nArgs {
		return errSlashCommandInvariant
	}
	return nil
}

type spacePart struct {
	text  string
	space bool
}

func splitKeepingSpaces(s string) []spacePart {
	var parts []spacePart
	var buf strings.Builder
	var wasSpace bool
	started := false
	for _, r := range s {
		sp := unicode.IsSpace(r)
		if !started {
			wasSpace = sp
			started = true
		}
		if sp != wasSpace {
			parts = append(parts, spacePart{text: buf.String(), space: wasSpace})
			buf.Reset()
			wasSpace = sp
		}
		buf.WriteRune(r)
	}
	if buf.Len() > 0 {
		parts = append(parts, spacePart{text: buf.String(), space: wasSpace})
	}
	return parts
}

func normalizeMultibyteTriggerSeparator(sep string) string {
	r, size := utf8.DecodeRuneInString(sep)
	if size > 1 && unicode.IsSpace(r) {
		return " " + sep[size:]
	}
	return sep
}

func indexOfFirstSpace(s string) int {
	for i, r := range s {
		if unicode.IsSpace(r) {
			return i
		}
	}
	return len(s)
}

// slashCommandDollarVars parses $name=value lines and trims each value.
// A value that is empty after trimming is omitted so it counts as undefined.
func slashCommandDollarVars(summary string) map[string]string {
	parsed := parseVariablesAndValues(summary)
	if len(parsed) == 0 {
		return nil
	}
	out := make(map[string]string, len(parsed))
	for name, value := range parsed {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SlashCommandKnownNames is the system tokens plus the given field names.
func SlashCommandKnownNames(fields []PropertyField) []string {
	names := make([]string, 0, len(systemTokens)+len(fields))
	names = append(names, systemTokens...)
	for _, field := range fields {
		if strings.TrimSpace(field.Name) == "" {
			continue
		}
		names = append(names, field.Name)
	}
	return names
}

// ChecklistCommandSet is every command string currently stored on these checklists.
func ChecklistCommandSet(checklists []Checklist) map[string]struct{} {
	set := make(map[string]struct{})
	for _, checklist := range checklists {
		for _, item := range checklist.Items {
			set[item.Command] = struct{}{}
		}
	}
	return set
}

// ValidateChecklistItemCommand rejects a new or changed command whose trigger contains a known
// {Name}, including a placeholder that straddles the command name. Commands already stored are
// not re-validated. A $variable in the trigger is left to run time.
func ValidateChecklistItemCommand(newCommand string, existingCommands map[string]struct{}, knownNames []string) error {
	if _, ok := existingCommands[newCommand]; ok {
		return nil
	}
	trimmed := strings.TrimSpace(newCommand)
	triggerEnd := indexOfFirstSpace(trimmed)
	nextClose := closingBraces(trimmed)
	for i := 0; i < len(trimmed); {
		if trimmed[i] == '{' {
			if matchLen, name, ok := slashBraceAt(trimmed, i, nextClose); ok && slashCommandNameKnown(name, knownNames) {
				if i < triggerEnd {
					return slashCommandVariableErrorf("variables are not allowed in the command name: {%s}", name)
				}
				i += matchLen
				continue
			}
			i++
			continue
		}
		rest := trimmed[i:]
		_, size := utf8.DecodeRuneInString(rest)
		if size < 1 {
			size = 1
		}
		i += size
	}
	return nil
}

// slashCommandNameKnown reports whether name matches a known token the way runtime lookup does,
// including Unicode case folding. strings.ToLower does not.
func slashCommandNameKnown(name string, knownNames []string) bool {
	for _, known := range knownNames {
		if strings.EqualFold(strings.TrimSpace(known), name) {
			return true
		}
	}
	return false
}

func rewriteChecklistCommands(checklists []Checklist, oldName, newName string) bool {
	changed := false
	for i := range checklists {
		for j := range checklists[i].Items {
			next := ReplaceFieldInTemplate(checklists[i].Items[j].Command, oldName, newName)
			if next != checklists[i].Items[j].Command {
				checklists[i].Items[j].Command = next
				changed = true
			}
		}
	}
	return changed
}
