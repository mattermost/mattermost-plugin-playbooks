// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func slashVal(elements ...string) slashCommandValue {
	return slashCommandValue{Elements: elements}
}

func slashMention(elements ...string) slashCommandValue {
	return slashCommandValue{Elements: elements, TrustedMention: true}
}

func slashLookup(values map[string]slashCommandValue, knownEmpty []string) func(string) (slashCommandValue, bool, error) {
	known := make(map[string]slashCommandValue, len(values))
	for name, value := range values {
		known[strings.ToLower(name)] = value
	}
	empty := make(map[string]struct{}, len(knownEmpty))
	for _, name := range knownEmpty {
		empty[strings.ToLower(name)] = struct{}{}
	}
	return func(name string) (slashCommandValue, bool, error) {
		key := strings.ToLower(strings.TrimSpace(name))
		if _, ok := empty[key]; ok {
			return slashCommandValue{}, true, nil
		}
		if value, ok := known[key]; ok {
			return value, true, nil
		}
		return slashCommandValue{}, false, nil
	}
}

func TestResolveSlashCommand(t *testing.T) {
	zone := map[string]slashCommandValue{"Zone": slashVal("us-east"), "Field Name": slashVal("east"), "SEQ": slashVal("INC-00042"), "OWNER": slashMention("@alice")}

	tests := []struct {
		name      string
		command   string
		values    map[string]slashCommandValue
		empty     []string
		dollar    map[string]string
		summary   string
		want      string
		wantErr   string
		identical bool
	}{
		{name: "trigger only", command: "/echo", want: "/echo", identical: true},
		{name: "several arguments", command: "/echo --zone={Zone} hi", values: zone, want: "/echo --zone=us-east hi"},
		{name: "multibyte space after the trigger becomes an ordinary space", command: "/notify\u00A0{Zone}", values: zone, want: "/notify us-east"},
		{name: "tabs newlines preserved", command: "/echo a\n\tb {Zone}", values: zone, want: "/echo a\n\tb us-east"},
		{name: "leading and trailing whitespace trimmed when substituting", command: "  /echo {Zone}  ", values: zone, want: "/echo us-east"},
		{name: "field name with spaces is one argument", command: "/echo { Field Name }", values: zone, want: "/echo east"},
		{name: "json without variables is pass-through", command: `/webhook {"a": 1}`, want: `/webhook {"a": 1}`, identical: true},
		{name: "json stays literal beside a variable", command: `/webhook {"a": 1} {Zone}`, values: zone, want: `/webhook {"a": 1} us-east`},
		{name: "unknown brace is literal", command: "/echo {Foo Bar} {Zone}", values: zone, want: "/echo {Foo Bar} us-east"},
		{name: "dollar inside literal braces", command: "/echo {$x}", dollar: map[string]string{"$x": "value"}, want: "/echo {value}"},
		{name: "dollar and brace are one argument", command: "/echo $x{Zone}", values: zone, dollar: map[string]string{"$x": "pre"}, want: "/echo preus-east"},
		{name: "dollar names are not prefixes", command: "/echo $a $ab", dollar: map[string]string{"$a": "one", "$ab": "two"}, want: "/echo one two"},
		{name: "undefined longer dollar", command: "/echo $ab", dollar: map[string]string{"$a": "one"}, wantErr: "undefined or empty variable"},
		{name: "dollar value containing '{' is rejected by the allowlist", command: "/echo $env", values: zone, dollar: map[string]string{"$env": "{OWNER}"}, wantErr: "not allowed"},
		{name: "field value is not expanded again", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("$env")}, dollar: map[string]string{"$env": "prod"}, wantErr: "not allowed"},
		{name: "leading dash as whole argument", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("-x")}, wantErr: "cannot start with '-'"},
		{name: "leading dash inside a flag is allowed", command: "/echo --zone={Zone}", values: map[string]slashCommandValue{"Zone": slashVal("-1")}, want: "/echo --zone=-1"},
		{name: "leading dash inside double quotes", command: "/cmd \"{Zone}\"", values: map[string]slashCommandValue{"Zone": slashVal("-x")}, wantErr: "cannot start with '-'"},
		{name: "leading dash inside single quotes", command: "/cmd '{Zone}'", values: map[string]slashCommandValue{"Zone": slashVal("-x")}, wantErr: "cannot start with '-'"},
		{name: "quoted value that is not a flag", command: "/cmd \"{Zone}\"", values: map[string]slashCommandValue{"Zone": slashVal("ok")}, want: "/cmd \"ok\""},
		{name: "dash after other quoted text is inside the argument", command: "/echo \"pre{Zone}\"", values: map[string]slashCommandValue{"Zone": slashVal("-x")}, want: "/echo \"pre-x\""},
		{name: "percent and ranges stay allowed", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("100%")}, want: "/echo 100%"},
		{name: "dotted range stays allowed", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("1..10")}, want: "/echo 1..10"},
		{name: "leading combining mark", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("\u0338-x")}, wantErr: "not allowed"},
		{name: "combining mark after a letter", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("a\u0338")}, want: "/echo a\u0338"},
		{name: "default ignorable mark", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("a\u034Fb")}, wantErr: "not allowed"},
		{name: "variation selector", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("a\uFE0F")}, wantErr: "not allowed"},
		{name: "dollar leading dash as whole argument", command: "/echo $x", dollar: map[string]string{"$x": "--force"}, wantErr: "cannot start with '-'"},
		{name: "variable in trigger SEQ", command: "/{SEQ} info", values: zone, wantErr: "command name"},
		{name: "dollar in trigger", command: "/x$y info", dollar: map[string]string{"$y": "ok"}, wantErr: "command name"},
		{name: "brace glued to trigger", command: "/{Zone}x info", values: zone, wantErr: "command name"},
		{name: "unknown brace in trigger passes through", command: "/{foo} info", want: "/{foo} info", identical: true},
		{name: "known name straddling the trigger", command: "/a{Field Name} x", values: zone, wantErr: "command name"},
		{name: "unknown name straddling the trigger passes through", command: "/a{Not A Field} x", values: zone, want: "/a{Not A Field} x", identical: true},
		{name: "slash at line start", command: "/echo hi\n{Zone}", values: map[string]slashCommandValue{"Zone": slashVal("/kick")}, wantErr: "beginning of a line"},
		{name: "slash inside an argument", command: "/echo a {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("/path")}, want: "/echo a /path"},
		{name: "multiuser joins with comma", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashMention("@alice", "@bob")}, want: "/echo @alice,@bob"},
		{name: "multiuser element that fails the allowlist", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashMention("@alice", "bad name")}, wantErr: "not allowed"},
		{name: "single user mention", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashMention("@alice")}, want: "/echo @alice"},
		{name: "summary trailing space", command: "/echo $env", summary: "$env=prod \n", want: "/echo prod"},
		{name: "summary crlf", command: "/echo $env", summary: "$env=prod\r\n", want: "/echo prod"},
		{name: "summary spaces only", command: "/echo $env", summary: "$env=   \n", wantErr: "undefined or empty variable"},
		{name: "hangul filler", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("a\u3164b")}, wantErr: "not allowed"},
		{name: "hangul choseong filler", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("\u115F")}, wantErr: "not allowed"},
		{name: "value over 256 runes", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal(strings.Repeat("a", 257))}, wantErr: "longer than 256"},
		{name: "total substituted length over 1024", command: "/echo {A} {B} {C} {D} {E}", values: map[string]slashCommandValue{
			"A": slashVal(strings.Repeat("a", 205)),
			"B": slashVal(strings.Repeat("b", 205)),
			"C": slashVal(strings.Repeat("c", 205)),
			"D": slashVal(strings.Repeat("d", 205)),
			"E": slashVal(strings.Repeat("e", 205)),
		}, wantErr: "longer than 1024"},
		{name: "long static command passes through", command: "/echo " + strings.Repeat("a", 2000), want: "/echo " + strings.Repeat("a", 2000), identical: true},
		{name: "known field without a value", command: "/echo {Zone}", empty: []string{"Zone"}, wantErr: "has no value"},
		{name: "unknown name is literal", command: "/echo {Nope}", values: zone, want: "/echo {Nope}", identical: true},
		{name: "legacy empty SEQ", command: "/echo {SEQ}", empty: []string{"SEQ"}, wantErr: "has no value"},
		{name: "odd whitespace without variables", command: "  /echo \t hi \n", want: "  /echo \t hi \n", identical: true},
		{name: "mention from the formatter", command: "/echo {OWNER}", values: zone, want: "/echo @alice"},
		{name: "accepted url", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("https://x.y/a?b=c&d=1%20")}, want: "/echo https://x.y/a?b=c&d=1%20"},
		{name: "accepted unicode", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("东京")}, want: "/echo 东京"},
		{name: "mention without formatter trust", command: "/echo {Zone}", values: map[string]slashCommandValue{"Zone": slashVal("@john.smith")}, wantErr: "not allowed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dollar := tt.dollar
			if tt.summary != "" {
				dollar = slashCommandDollarVars(tt.summary)
			}
			got, err := resolveSlashCommand(tt.command, slashCommandVars{
				Lookup: slashLookup(tt.values, tt.empty),
				Dollar: dollar,
			})
			if tt.wantErr != "" {
				require.Error(t, err)
				require.ErrorIs(t, err, ErrSlashCommandVariable)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.NotContains(t, err.Error(), "us-east")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			if tt.identical {
				assert.Equal(t, tt.command, got)
				return
			}
			fields := strings.Fields(got)
			trimmed := strings.TrimSpace(tt.command)
			trigger := trimmed[:indexOfFirstSpace(trimmed)]
			require.NotEmpty(t, fields)
			assert.Equal(t, trigger, fields[0])
			assert.NotContains(t, got, "`")
			summary := "ran the slash command: `" + got + "`"
			assert.Equal(t, 2, strings.Count(summary, "`"))
		})
	}
}

func TestResolveSlashCommandAllowlist(t *testing.T) {
	rejected := []string{
		"x y", "x\ty", "x\ny", "x\ry", "x\u00A0y", "x\u2028y", "x\x00y", "x\u200By", "x\u202Ey",
		`"`, "'", "`", `\`, "[", "]", "(", ")", "<", ">", "*", "|", ";", "~", "{", "}", "$", "@", "@channel",
		"a\u1160b", "a\uFFA0b",
	}
	for _, bad := range rejected {
		t.Run("reject "+strconv.Quote(bad), func(t *testing.T) {
			secret := "secret" + bad
			_, err := resolveSlashCommand("/echo {Zone}", slashCommandVars{
				Lookup: slashLookup(map[string]slashCommandValue{"Zone": slashVal(secret)}, nil),
			})
			require.ErrorIs(t, err, ErrSlashCommandVariable)
			assert.NotContains(t, err.Error(), "secret")
		})
	}

	accepted := []string{"INC-00042", "2026-12-07", "us-east", "https://x.y/a?b=c&d=1%20", "München"}
	for _, ok := range accepted {
		t.Run("accept "+ok, func(t *testing.T) {
			got, err := resolveSlashCommand("/echo {Zone}", slashCommandVars{
				Lookup: slashLookup(map[string]slashCommandValue{"Zone": slashVal(ok)}, nil),
			})
			require.NoError(t, err)
			assert.Equal(t, "/echo "+ok, got)
			assert.True(t, slashElementAllowed(ok, false))
		})
	}

	got, err := resolveSlashCommand("/echo {Zone}", slashCommandVars{
		Lookup: slashLookup(map[string]slashCommandValue{"Zone": slashMention("@john.smith")}, nil),
	})
	require.NoError(t, err)
	assert.Equal(t, "/echo @john.smith", got)
}

func TestResolveSlashCommandInvariantHolds(t *testing.T) {
	got, err := resolveSlashCommand("/playbook  --zone={Zone}\tnow", slashCommandVars{
		Lookup: slashLookup(map[string]slashCommandValue{"Zone": slashVal("us-east")}, nil),
	})
	require.NoError(t, err)
	assert.Equal(t, "/playbook  --zone=us-east\tnow", got)
	assert.Equal(t, []string{"/playbook", "--zone=us-east", "now"}, strings.Fields(got))
}

func TestValidateChecklistItemCommand(t *testing.T) {
	names := []string{"SEQ", "OWNER", "CREATOR", "Zone", "Field Name"}
	existing := map[string]struct{}{"/{SEQ} stay": {}}

	require.NoError(t, ValidateChecklistItemCommand("/{SEQ} stay", existing, names))
	err := ValidateChecklistItemCommand("/{SEQ} new", nil, names)
	require.ErrorIs(t, err, ErrSlashCommandVariable)
	assert.Contains(t, err.Error(), "command name")

	err = ValidateChecklistItemCommand("/a{Field Name} x", map[string]struct{}{}, names)
	require.ErrorIs(t, err, ErrSlashCommandVariable)

	require.NoError(t, ValidateChecklistItemCommand("/{foo} info", nil, names))
	require.NoError(t, ValidateChecklistItemCommand("/x$y info", nil, names))
	require.NoError(t, ValidateChecklistItemCommand("/echo {Zone}", nil, names))
	require.NoError(t, ValidateChecklistItemCommand("/echo {Nope}", nil, names))

	err = ValidateChecklistItemCommand("/{\u017Ftatus} list", nil, []string{"Status"})
	require.ErrorIs(t, err, ErrSlashCommandVariable)
	assert.Contains(t, err.Error(), "command name")
}

func TestResolveSlashCommandHidesLookupCause(t *testing.T) {
	_, err := resolveSlashCommand("/echo {Zone}", slashCommandVars{
		Lookup: func(string) (slashCommandValue, bool, error) {
			return slashCommandValue{}, true, errors.New("dial tcp secret-host:5432")
		},
	})
	require.ErrorIs(t, err, ErrSlashCommandVariable)
	assert.Contains(t, err.Error(), "could not be resolved")
	assert.NotContains(t, err.Error(), "secret-host")
}

var fuzzSeeds = []struct{ command, value string }{
	{"/echo", "us-east"},
	{"/echo {Zone}", "us-east"},
	{"/echo {Zone} {Zone}", "us-east"},
	{`/webhook {"a": 1}`, "us-east"},
	{`/webhook {"a": 1} {Zone}`, "east"},
	{"/echo {$x}", "value"},
	{"/echo $x{Zone}", "pre"},
	{"/echo $a $ab", "one"},
	{"/{SEQ}", "INC-00042"},
	{"/a{Field Name} x", "east"},
	{"/echo hi\n{Zone}", "/kick"},
	{"/echo a {Zone}", "/path"},
	{"  /echo \t hi \n", "us-east"},
	{"/echo {Foo Bar}", "us-east"},
	{"/echo " + strings.Repeat("a", 300), "us-east"},
	{"/echo {Zone} $env", "us-east"},
}

func TestFuzzOracleAgreesOnSeeds(t *testing.T) {
	for _, seed := range fuzzSeeds {
		t.Run(seed.command, func(t *testing.T) {
			got, err := resolveSlashCommand(seed.command, fuzzVars(seed.value))
			if errors.Is(err, errSlashCommandInvariant) {
				t.Fatalf("invariant violation: %v", err)
			}
			require.NoError(t, fuzzOracle(seed.command, seed.value, got, err))
		})
	}
}

func FuzzResolveSlashCommand(f *testing.F) {
	for _, seed := range fuzzSeeds {
		f.Add(seed.command, seed.value)
	}

	f.Fuzz(func(t *testing.T, command, value string) {
		got, err := resolveSlashCommand(command, fuzzVars(value))
		if errors.Is(err, errSlashCommandInvariant) {
			t.Fatalf("invariant violation: command=%q value=%q err=%v", command, value, err)
		}
		if err != nil {
			if !errors.Is(err, ErrSlashCommandVariable) {
				t.Fatalf("unexpected error: %v", err)
			}
			return
		}
		if checkErr := fuzzOracle(command, value, got, nil); checkErr != nil {
			t.Fatal(checkErr)
		}
	})
}

func fuzzNameKnown(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "zone", "field name", "seq", "owner":
		return true
	default:
		return false
	}
}

func fuzzVars(value string) slashCommandVars {
	return slashCommandVars{
		Lookup: func(name string) (slashCommandValue, bool, error) {
			if !fuzzNameKnown(name) {
				return slashCommandValue{}, false, nil
			}
			if strings.EqualFold(strings.TrimSpace(name), "owner") {
				return slashMention("@" + value), true, nil
			}
			return slashVal(value), true, nil
		},
		Dollar: map[string]string{"$x": value, "$env": value, "$a": value, "$ab": value, "$y": value},
	}
}

func TestUnclosedBraceDoesNotHideDollar(t *testing.T) {
	got, err := resolveSlashCommand("/echo { $x", slashCommandVars{Dollar: map[string]string{"$x": "ok"}})
	require.NoError(t, err)
	assert.Equal(t, "/echo { ok", got)
}

func TestPlaceholderRuneCap(t *testing.T) {
	atCap := strings.Repeat("n", maxSlashPlaceholderRunes)
	over := strings.Repeat("n", maxSlashPlaceholderRunes+1)
	lookups := 0
	vars := slashCommandVars{
		Lookup: func(name string) (slashCommandValue, bool, error) {
			lookups++
			if name == "Zone" || name == atCap {
				return slashVal("us-east"), true, nil
			}
			return slashCommandValue{}, false, nil
		},
	}

	got, err := resolveSlashCommand("/echo {"+atCap+"} {Zone}", vars)
	require.NoError(t, err)
	assert.Equal(t, "/echo us-east us-east", got)

	lookups = 0
	got, err = resolveSlashCommand("/echo {"+over+"} {Zone}", vars)
	require.NoError(t, err)
	assert.Equal(t, "/echo {"+over+"} us-east", got)
	assert.Equal(t, 1, lookups)

	require.NoError(t, ValidateChecklistItemCommand("/{"+over+"}", nil, []string{over}))
	err = ValidateChecklistItemCommand("/{Zone}", nil, []string{"Zone"})
	require.ErrorIs(t, err, ErrSlashCommandVariable)
}

func TestSlashCommandBraceScanIsLinear(t *testing.T) {
	const n = 256 * 1024
	braces := strings.Repeat("{", n)
	command := "/echo " + braces + " $x"
	closed := "/echo " + braces + "}"

	resolve := func(cmd string, wantSuffix string) {
		start := time.Now()
		got, err := resolveSlashCommand(cmd, slashCommandVars{Dollar: map[string]string{"$x": "ok"}})
		elapsed := time.Since(start)
		require.NoError(t, err)
		require.True(t, strings.HasSuffix(got, wantSuffix))
		require.Less(t, elapsed, 100*time.Millisecond, "resolve took %s", elapsed)
	}
	validate := func(cmd string) {
		start := time.Now()
		err := ValidateChecklistItemCommand(cmd, nil, []string{"Zone"})
		elapsed := time.Since(start)
		require.NoError(t, err)
		require.Less(t, elapsed, 100*time.Millisecond, "validate took %s", elapsed)
	}

	resolve(command, " ok")
	resolve(closed, "}")
	validate(command)
	validate(closed)
}

// fuzzTemplateFields counts arguments after replacing each known variable with one token.
// The scan matches resolveSlashCommand: unknown braces are not tokens, and every $name is.
func fuzzTemplateFields(command string) int {
	trimmed := strings.TrimSpace(command)
	nextClose := closingBraces(trimmed)
	var b strings.Builder
	for i := 0; i < len(trimmed); {
		if trimmed[i] == '{' {
			if matchLen, name, ok := slashBraceAt(trimmed, i, nextClose); ok && fuzzNameKnown(name) {
				b.WriteByte('X')
				i += matchLen
				continue
			}
			b.WriteByte('{')
			i++
			continue
		}
		rest := trimmed[i:]
		if rest[0] == '$' {
			if m := slashDollarPattern.FindString(rest); m != "" {
				b.WriteByte('X')
				i += len(m)
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(rest)
		if size < 1 {
			size = 1
		}
		b.WriteString(rest[:size])
		i += size
	}
	return len(strings.Fields(b.String()))
}

// fuzzOracle checks the security invariant independently of assembleSlashCommand's own check.
func fuzzOracle(command, value, out string, resolveErr error) error {
	if resolveErr != nil {
		return nil
	}
	if n := len(strings.Fields(out)); n != fuzzTemplateFields(command) {
		return errors.Errorf("argument count %d, template fields %d, out %q", n, fuzzTemplateFields(command), out)
	}
	if out == command {
		return nil
	}
	trimmed := strings.TrimSpace(command)
	trigger := trimmed[:indexOfFirstSpace(trimmed)]
	fields := strings.Fields(out)
	if len(fields) == 0 || fields[0] != trigger {
		return errors.Errorf("trigger changed: got %q want %q", fields, trigger)
	}
	if value != "" && strings.Contains(out, value) && strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return errors.Errorf("substituted value contains whitespace: %q", value)
	}
	if value != "" && strings.Contains(out, value) {
		for _, r := range value {
			if r < 0x20 || r == 0x7f || isBlankLetter(r) {
				return errors.Errorf("substituted value contains a control or blank letter: %q", value)
			}
		}
	}
	// Every field after the trigger is a single token. Values that survived must be allowlisted
	// when they were inserted as a whole field.
	for _, field := range fields[1:] {
		if field == value || field == "@"+value {
			trusted := strings.HasPrefix(field, "@")
			body := field
			if trusted {
				body = strings.TrimPrefix(field, "@")
			}
			if !slashElementAllowed(body, false) && !slashElementAllowed(field, trusted) {
				return errors.Errorf("substituted field %q is outside the allowlist", field)
			}
		}
	}
	if utf8.RuneCountInString(value) > maxSlashCommandValueRunes && strings.Contains(out, value) {
		return errors.Errorf("oversized value was inserted")
	}
	return nil
}
