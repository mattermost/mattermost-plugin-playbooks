// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"encoding/json"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func opts(pairs ...string) model.PropertyOptions[*model.PluginPropertyOption] {
	out := make(model.PropertyOptions[*model.PluginPropertyOption], 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		o := model.NewPluginPropertyOption(pairs[i], pairs[i+1])
		o.SetValue("color", "blue")
		out = append(out, o)
	}
	return out
}

func field(id, name string, typ model.PropertyFieldType, parentID string, options model.PropertyOptions[*model.PluginPropertyOption]) app.PropertyField {
	return app.PropertyField{
		PropertyField: model.PropertyField{ID: id, Name: name, Type: typ},
		Attrs:         app.Attrs{ParentID: parentID, Options: options},
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestToPlaybookValue(t *testing.T) {
	playbookFields := []app.PropertyField{
		field("pb_status", "Status", model.PropertyFieldTypeSelect, "", opts("pb_todo", "Todo", "pb_doing", "Doing", "pb_done", "Done")),
		field("pb_tags", "Tags", model.PropertyFieldTypeMultiselect, "", opts("pb_a", "Alpha", "pb_b", "Beta", "pb_c", "Gamma")),
		field("pb_owner", "Owner", model.PropertyFieldTypeUser, "", nil),
		field("pb_team", "Team", model.PropertyFieldTypeMultiuser, "", nil),
		field("pb_note", "Note", model.PropertyFieldTypeText, "", nil),
		field("pb_due", "Due", model.PropertyFieldTypeDate, "", nil),
		field("pb_renamed", "Priority", model.PropertyFieldTypeSelect, "", opts("pb_p1", "Urgent", "pb_p2", "Normal")),
		field("pb_reordered", "Size", model.PropertyFieldTypeSelect, "", opts("pb_l", "Large", "pb_m", "Medium", "pb_s", "Small")),
		field("pb_short", "Short", model.PropertyFieldTypeSelect, "", opts("pb_x", "X")),
	}
	runFields := []app.PropertyField{
		field("r_status", "Status", model.PropertyFieldTypeSelect, "pb_status", opts("r_todo", "Todo", "r_doing", "Doing", "r_done", "Done")),
		field("r_tags", "Tags", model.PropertyFieldTypeMultiselect, "pb_tags", opts("r_a", "Alpha", "r_b", "Beta", "r_c", "Gamma")),
		field("r_owner", "Owner", model.PropertyFieldTypeUser, "pb_owner", nil),
		field("r_team", "Team", model.PropertyFieldTypeMultiuser, "pb_team", nil),
		field("r_note", "Note", model.PropertyFieldTypeText, "pb_note", nil),
		field("r_due", "Due", model.PropertyFieldTypeDate, "pb_due", nil),
		// the playbook option was renamed after the run started
		field("r_renamed", "Priority", model.PropertyFieldTypeSelect, "pb_renamed", opts("r_p1", "High", "r_p2", "Normal")),
		// the playbook options were reordered after the run started
		field("r_reordered", "Size", model.PropertyFieldTypeSelect, "pb_reordered", opts("r_s", "Small", "r_m", "Medium", "r_l", "Large")),
		// the playbook lost options after the run started
		field("r_short", "Short", model.PropertyFieldTypeSelect, "pb_short", opts("r_x", "X", "r_y", "Y")),
		field("r_orphan", "Orphan", model.PropertyFieldTypeText, "pb_deleted", nil),
		field("r_noparent", "No parent", model.PropertyFieldTypeSelect, "", opts("r_n1", "One")),
		field("r_case", "Case", model.PropertyFieldTypeSelect, "pb_case", opts("r_c1", "  in progress ")),
	}
	playbookFields = append(playbookFields, field("pb_case", "Case", model.PropertyFieldTypeSelect, "", opts("pb_c0", "Zero", "pb_c1", "In Progress")))

	m := NewRunFieldMapper(playbookFields, runFields)

	tests := []struct {
		name        string
		runFieldID  string
		value       string
		wantField   string
		wantValue   string
		wantMapping bool
	}{
		{"select by name", "r_status", `"r_doing"`, "pb_status", `"pb_doing"`, true},
		{"multiselect by name", "r_tags", `["r_a","r_c"]`, "pb_tags", `["pb_a","pb_c"]`, true},
		{"multiselect preserves order", "r_tags", `["r_c","r_a"]`, "pb_tags", `["pb_c","pb_a"]`, true},
		{"multiselect dedupes", "r_tags", `["r_a","r_a","r_b"]`, "pb_tags", `["pb_a","pb_b"]`, true},
		{"multiselect partial mapping", "r_tags", `["r_a","unknown","r_b"]`, "pb_tags", `["pb_a","pb_b"]`, true},
		{"multiselect none mapped", "r_tags", `["unknown"]`, "", "", false},
		{"select unknown option", "r_status", `"unknown"`, "", "", false},
		{"renamed option falls back to index", "r_renamed", `"r_p1"`, "pb_renamed", `"pb_p1"`, true},
		{"unchanged name wins in renamed field", "r_renamed", `"r_p2"`, "pb_renamed", `"pb_p2"`, true},
		{"reordered options map by name", "r_reordered", `"r_s"`, "pb_reordered", `"pb_s"`, true},
		{"reordered options map by name 2", "r_reordered", `"r_l"`, "pb_reordered", `"pb_l"`, true},
		{"index fallback out of range is dropped", "r_short", `"r_y"`, "", "", false},
		{"name match still works when options removed", "r_short", `"r_x"`, "pb_short", `"pb_x"`, true},
		{"case-insensitive trimmed name match", "r_case", `"r_c1"`, "pb_case", `"pb_c1"`, true},
		{"user passthrough", "r_owner", `"user1"`, "pb_owner", `"user1"`, true},
		{"multiuser passthrough", "r_team", `["u1","u2"]`, "pb_team", `["u1","u2"]`, true},
		{"text passthrough", "r_note", `"hello"`, "pb_note", `"hello"`, true},
		{"date passthrough", "r_due", `"2024-01-02"`, "pb_due", `"2024-01-02"`, true},
		{"deleted playbook field dropped", "r_orphan", `"x"`, "", "", false},
		{"run field without parent dropped", "r_noparent", `"r_n1"`, "", "", false},
		{"unknown run field dropped", "nope", `"x"`, "", "", false},
		{"null dropped", "r_note", `null`, "", "", false},
		{"empty value dropped", "r_note", ``, "", "", false},
		{"empty string dropped", "r_note", `""`, "", "", false},
		{"empty array dropped", "r_tags", `[]`, "", "", false},
		{"empty select dropped", "r_status", `""`, "", "", false},
		{"malformed select dropped", "r_status", `["r_todo"]`, "", "", false},
		{"malformed multiselect dropped", "r_tags", `"r_a"`, "", "", false},
		{"invalid json dropped", "r_tags", `{`, "", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, mapped, ok := m.ToPlaybookValue(tt.runFieldID, raw(tt.value))
			require.Equal(t, tt.wantMapping, ok)
			if !tt.wantMapping {
				return
			}
			assert.Equal(t, tt.wantField, id)
			assert.JSONEq(t, tt.wantValue, string(mapped))
		})
	}
}

func TestToRunValue(t *testing.T) {
	playbookFields := []app.PropertyField{
		field("pb_status", "Status", model.PropertyFieldTypeSelect, "", opts("pb_todo", "Todo", "pb_doing", "Doing", "pb_done", "Done")),
		field("pb_tags", "Tags", model.PropertyFieldTypeMultiselect, "", opts("pb_a", "Alpha", "pb_b", "Beta", "pb_c", "Gamma", "pb_d", "Delta")),
		field("pb_owner", "Owner", model.PropertyFieldTypeUser, "", nil),
		field("pb_team", "Team", model.PropertyFieldTypeMultiuser, "", nil),
		field("pb_note", "Note", model.PropertyFieldTypeText, "", nil),
		field("pb_due", "Due", model.PropertyFieldTypeDate, "", nil),
		field("pb_renamed", "Priority", model.PropertyFieldTypeSelect, "", opts("pb_p1", "Urgent", "pb_p2", "Normal")),
		field("pb_reordered", "Size", model.PropertyFieldTypeSelect, "", opts("pb_l", "Large", "pb_m", "Medium", "pb_s", "Small")),
		field("pb_new", "Newer field", model.PropertyFieldTypeText, "", nil),
	}
	runFields := []app.PropertyField{
		field("r_status", "Status", model.PropertyFieldTypeSelect, "pb_status", opts("r_todo", "Todo", "r_doing", "Doing", "r_done", "Done")),
		field("r_tags", "Tags", model.PropertyFieldTypeMultiselect, "pb_tags", opts("r_a", "Alpha", "r_b", "Beta", "r_c", "Gamma")),
		field("r_owner", "Owner", model.PropertyFieldTypeUser, "pb_owner", nil),
		field("r_team", "Team", model.PropertyFieldTypeMultiuser, "pb_team", nil),
		field("r_note", "Note", model.PropertyFieldTypeText, "pb_note", nil),
		field("r_due", "Due", model.PropertyFieldTypeDate, "pb_due", nil),
		field("r_renamed", "Priority", model.PropertyFieldTypeSelect, "pb_renamed", opts("r_p1", "High", "r_p2", "Normal")),
		field("r_reordered", "Size", model.PropertyFieldTypeSelect, "pb_reordered", opts("r_s", "Small", "r_m", "Medium", "r_l", "Large")),
		field("r_orphan", "Orphan", model.PropertyFieldTypeText, "pb_deleted", nil),
	}
	m := NewRunFieldMapper(playbookFields, runFields)

	tests := []struct {
		name      string
		fieldID   string
		value     string
		wantField string
		wantValue string
		wantErr   error
	}{
		{"select by name", "pb_status", `"pb_doing"`, "r_status", `"r_doing"`, nil},
		{"multiselect by name", "pb_tags", `["pb_a","pb_c"]`, "r_tags", `["r_a","r_c"]`, nil},
		{"multiselect dedupes", "pb_tags", `["pb_a","pb_a"]`, "r_tags", `["r_a"]`, nil},
		{"renamed option falls back to index", "pb_renamed", `"pb_p1"`, "r_renamed", `"r_p1"`, nil},
		{"reordered options map by name", "pb_reordered", `"pb_l"`, "r_reordered", `"r_l"`, nil},
		{"reordered options map by name 2", "pb_reordered", `"pb_s"`, "r_reordered", `"r_s"`, nil},
		{"option added after run start, index out of range", "pb_tags", `["pb_d"]`, "", "", ErrOptionNotMapped},
		{"multiselect fails when any option is unmapped", "pb_tags", `["pb_a","pb_d"]`, "", "", ErrOptionNotMapped},
		{"option not in playbook field", "pb_status", `"nope"`, "", "", ErrOptionNotMapped},
		{"option of another field", "pb_status", `"pb_a"`, "", "", ErrOptionNotMapped},
		{"malformed select", "pb_status", `["pb_todo"]`, "", "", ErrOptionNotMapped},
		{"malformed multiselect", "pb_tags", `"pb_a"`, "", "", ErrOptionNotMapped},
		{"unknown playbook field", "pb_deleted", `"x"`, "", "", ErrUnknownField},
		{"run field id is not a playbook field", "r_status", `"r_todo"`, "", "", ErrUnknownField},
		{"run predates field", "pb_new", `"x"`, "", "", ErrFieldNotOnRun},
		{"user passthrough", "pb_owner", `"user1"`, "r_owner", `"user1"`, nil},
		{"multiuser passthrough", "pb_team", `["u1","u2"]`, "r_team", `["u1","u2"]`, nil},
		{"text passthrough", "pb_note", `"hello"`, "r_note", `"hello"`, nil},
		{"date passthrough", "pb_due", `"2024-01-02"`, "r_due", `"2024-01-02"`, nil},
		{"null passes through", "pb_status", `null`, "r_status", `null`, nil},
		{"empty string passes through", "pb_note", `""`, "r_note", `""`, nil},
		{"empty array passes through", "pb_tags", `[]`, "r_tags", `[]`, nil},
		{"empty value passes through", "pb_status", ``, "r_status", ``, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runField, mapped, err := m.ToRunValue(tt.fieldID, raw(tt.value))
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, runField)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, runField)
			assert.Equal(t, tt.wantField, runField.ID)
			assert.Equal(t, tt.wantValue, string(mapped))
		})
	}
}

func TestToRunValueFieldNotOnRunWithEmptyValue(t *testing.T) {
	m := NewRunFieldMapper(
		[]app.PropertyField{field("pb_new", "New", model.PropertyFieldTypeText, "", nil)},
		nil,
	)
	_, _, err := m.ToRunValue("pb_new", raw(`null`))
	require.ErrorIs(t, err, ErrFieldNotOnRun)
}

func TestDuplicateNamesTakeFirst(t *testing.T) {
	m := NewRunFieldMapper(
		[]app.PropertyField{field("pb_s", "S", model.PropertyFieldTypeSelect, "", opts("pb_1", "Same", "pb_2", "Same"))},
		[]app.PropertyField{field("r_s", "S", model.PropertyFieldTypeSelect, "pb_s", opts("r_1", "Same", "r_2", "Same"))},
	)

	_, mapped, err := m.ToRunValue("pb_s", raw(`"pb_2"`))
	require.NoError(t, err)
	assert.Equal(t, `"r_1"`, string(mapped))

	id, mapped, ok := m.ToPlaybookValue("r_s", raw(`"r_2"`))
	require.True(t, ok)
	assert.Equal(t, "pb_s", id)
	assert.Equal(t, `"pb_1"`, string(mapped))
}

func TestPlaybookField(t *testing.T) {
	m := NewRunFieldMapper(
		[]app.PropertyField{field("pb_status", "Status", model.PropertyFieldTypeSelect, "", nil)},
		nil,
	)

	f, ok := m.PlaybookField("pb_status")
	require.True(t, ok)
	require.NotNil(t, f)
	assert.Equal(t, "Status", f.Name)

	f, ok = m.PlaybookField("missing")
	assert.False(t, ok)
	assert.Nil(t, f)
}
