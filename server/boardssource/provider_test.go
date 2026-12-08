// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

type choiceResp struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type optionsResp struct {
	Options []struct {
		Key      string       `json:"key"`
		Label    string       `json:"label"`
		Type     string       `json:"type"`
		Required bool         `json:"required"`
		Choices  []choiceResp `json:"choices"`
	} `json:"options"`
}

type fieldsResp struct {
	Fields []struct {
		ID    string         `json:"id"`
		Name  string         `json:"name"`
		Type  string         `json:"type"`
		Attrs map[string]any `json:"attrs"`
	} `json:"fields"`
}

type recordsResp struct {
	Records    []record `json:"records"`
	HasMore    bool     `json:"has_more"`
	Next       string   `json:"next"`
	DeletedIDs []string `json:"deleted_ids"`
}

func valueOf(t *testing.T, rec record, fieldID string) (json.RawMessage, bool) {
	t.Helper()
	for _, v := range rec.Values {
		if v.FieldID == fieldID {
			assert.Equal(t, rec.ID, v.TargetID)
			assert.Equal(t, "run", v.TargetType)
			return v.Value, true
		}
	}
	return nil, false
}

func (f *fake) addPlaybook(title, teamID string) app.Playbook {
	pb := app.Playbook{ID: model.NewId(), Title: title, TeamID: teamID}
	f.playbooks[pb.ID] = pb
	return pb
}

func TestConfigOptions(t *testing.T) {
	t.Run("lists viewable playbooks of the team sorted by title", func(t *testing.T) {
		f := newFake()
		f.playbooks[f.playbookID] = app.Playbook{ID: f.playbookID, Title: "Mango", TeamID: f.teamID}
		zebra := f.addPlaybook("zebra", f.teamID)
		apple := f.addPlaybook("Apple", f.teamID)
		private := f.addPlaybook("Private", f.teamID)
		f.deniedPlaybooks[private.ID] = true
		f.addPlaybook("Elsewhere", f.otherTeamID)
		archived := f.addPlaybook("Archived", f.teamID)
		archived.DeleteAt = 5
		f.playbooks[archived.ID] = archived

		rec := f.call(t, opConfigOptions, f.body(map[string]any{"config": map[string]any{}}))

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		resp := decodeBody[optionsResp](t, rec)
		require.Len(t, resp.Options, 1)
		assert.Equal(t, "playbook_id", resp.Options[0].Key)
		assert.Equal(t, "select", resp.Options[0].Type)
		assert.True(t, resp.Options[0].Required)
		assert.Equal(t, []choiceResp{
			{ID: apple.ID, Name: "Apple"},
			{ID: f.playbookID, Name: "Mango"},
			{ID: zebra.ID, Name: "zebra"},
		}, resp.Options[0].Choices)
	})

	t.Run("pages through the playbooks and stops at the limit", func(t *testing.T) {
		f := newFake()
		for i := 0; i < maxChoices+20; i++ {
			f.addPlaybook(fmt.Sprintf("Playbook %04d", i), f.teamID)
		}

		rec := f.call(t, opConfigOptions, f.body(nil))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Len(t, decodeBody[optionsResp](t, rec).Options[0].Choices, maxChoices)
	})

	t.Run("no playbooks gives an empty list", func(t *testing.T) {
		f := newFake()
		delete(f.playbooks, f.playbookID)

		rec := f.call(t, opConfigOptions, f.body(nil))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"choices":[]`)
	})

	t.Run("requires a valid team", func(t *testing.T) {
		f := newFake()

		rec := f.call(t, opConfigOptions, f.body(map[string]any{"board": map[string]any{"team_id": "nope"}}))

		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

func TestValidate(t *testing.T) {
	t.Run("normalizes the config", func(t *testing.T) {
		f := newFake()

		rec := f.call(t, opValidate, f.body(map[string]any{
			"config": map[string]any{"playbook_id": f.playbookID, "stale": "x"},
		}))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, fmt.Sprintf(`{"config":{"playbook_id":%q}}`, f.playbookID), rec.Body.String())
	})

	t.Run("another team", func(t *testing.T) {
		f := newFake()
		other := f.addPlaybook("Other", f.otherTeamID)

		rec := f.call(t, opValidate, f.body(map[string]any{"config": map[string]any{"playbook_id": other.ID}}))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, messageOtherTeam, errorMessage(t, rec))
	})

	t.Run("a playbook the user cannot view looks like a missing one", func(t *testing.T) {
		f := newFake()
		private := f.addPlaybook("Private", f.teamID)
		f.deniedPlaybooks[private.ID] = true

		denied := f.call(t, opValidate, f.body(map[string]any{"config": map[string]any{"playbook_id": private.ID}}))
		missing := f.call(t, opValidate, f.body(map[string]any{"config": map[string]any{"playbook_id": model.NewId()}}))

		require.Equal(t, http.StatusForbidden, denied.Code)
		require.Equal(t, http.StatusForbidden, missing.Code)
		assert.Equal(t, messageCantUse, errorMessage(t, denied))
		assert.Equal(t, denied.Body.String(), missing.Body.String())
	})

	t.Run("a private playbook of another team does not leak its team", func(t *testing.T) {
		f := newFake()
		private := f.addPlaybook("Private", f.otherTeamID)
		f.deniedPlaybooks[private.ID] = true

		rec := f.call(t, opValidate, f.body(map[string]any{"config": map[string]any{"playbook_id": private.ID}}))

		require.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, messageCantUse, errorMessage(t, rec))
	})

	t.Run("archived playbook", func(t *testing.T) {
		f := newFake()
		pb := f.playbooks[f.playbookID]
		pb.DeleteAt = 10
		f.playbooks[f.playbookID] = pb

		rec := f.call(t, opValidate, f.body(nil))

		require.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, messageCantUse, errorMessage(t, rec))
	})

	t.Run("malformed config", func(t *testing.T) {
		for name, config := range map[string]any{
			"missing":        map[string]any{},
			"not an object":  "playbook",
			"not a string":   map[string]any{"playbook_id": 12},
			"not a valid id": map[string]any{"playbook_id": "abc"},
		} {
			t.Run(name, func(t *testing.T) {
				f := newFake()

				rec := f.call(t, opValidate, f.body(map[string]any{"config": config}))

				require.Equal(t, http.StatusBadRequest, rec.Code)
				assert.Equal(t, messageChoosePlaybook, errorMessage(t, rec))
			})
		}
	})
}

func TestPlaybookAccessChecks(t *testing.T) {
	for _, op := range []string{opFields, opQuery, opChanges, opUpdate} {
		t.Run(op, func(t *testing.T) {
			f := newFake()
			run := f.addRun(f.newRun(100))
			extra := map[string]any{"since": 1, "record_id": run.ID, "field_id": "f_notes", "value": "x"}

			f.deniedPlaybooks[f.playbookID] = true
			denied := f.call(t, op, f.body(extra))
			require.Equal(t, http.StatusForbidden, denied.Code)
			assert.Equal(t, messageCantUse, errorMessage(t, denied))
			assert.Empty(t, f.listCalls)
			assert.Empty(t, f.setCalls)

			f.deniedPlaybooks[f.playbookID] = false
			wrongTeam := f.call(t, op, f.body(map[string]any{
				"since": 1, "record_id": run.ID, "field_id": "f_notes", "value": "x",
				"board": map[string]any{"team_id": f.otherTeamID},
			}))
			require.Equal(t, http.StatusBadRequest, wrongTeam.Code)
			assert.Equal(t, messageOtherTeam, errorMessage(t, wrongTeam))
			assert.Empty(t, f.setCalls)
		})
	}

	t.Run("archived playbooks stay readable", func(t *testing.T) {
		f := newFake()
		pb := f.playbooks[f.playbookID]
		pb.DeleteAt = 10
		f.playbooks[f.playbookID] = pb

		assert.Equal(t, http.StatusOK, f.call(t, opFields, f.body(nil)).Code)
		assert.Equal(t, http.StatusOK, f.call(t, opQuery, f.body(nil)).Code)
	})
}

func TestFields(t *testing.T) {
	f := newFake()

	rec := f.call(t, opFields, f.body(nil))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	resp := decodeBody[fieldsResp](t, rec)

	ids := make([]string, 0, len(resp.Fields))
	for _, field := range resp.Fields {
		ids = append(ids, field.ID)
		assert.False(t, strings.HasPrefix(field.ID, "__"))
		assert.Regexp(t, boardsIDPattern, field.ID)
	}
	var generic struct {
		Fields []map[string]any `json:"fields"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &generic))
	for _, field := range generic.Fields {
		assert.Len(t, field, 4, "only id, name, type and attrs are emitted")
	}

	assert.Equal(t, []string{
		"run_status", "run_owner", "run_participants", "run_started", "run_ended", "run_last_status_update",
		"f_status", "f_notes", "f_owner", "f_link", "f_due",
	}, ids)

	for _, field := range resp.Fields[:6] {
		assert.Equal(t, true, field.Attrs["read_only"], field.ID)
	}
	for _, field := range resp.Fields[6:] {
		assert.NotContains(t, field.Attrs, "read_only", field.ID)
	}

	byID := map[string]int{}
	for i, field := range resp.Fields {
		byID[field.ID] = i
	}
	types := map[string]string{
		"run_status": "select", "run_owner": "user", "run_participants": "multiuser",
		"run_started": "date", "run_ended": "date", "run_last_status_update": "date",
		"f_status": "select", "f_notes": "text", "f_owner": "user", "f_link": "text", "f_due": "date",
	}
	for id, typ := range types {
		assert.Equal(t, typ, resp.Fields[byID[id]].Type, id)
	}

	assert.Equal(t, []any{
		map[string]any{"id": "InProgress", "name": "In progress", "color": "blue"},
		map[string]any{"id": "Finished", "name": "Finished", "color": "green"},
	}, resp.Fields[byID["run_status"]].Attrs["options"])
	assert.Equal(t, []any{
		map[string]any{"id": "pb_todo", "name": "Todo", "color": "blue"},
		map[string]any{"id": "pb_done", "name": "Done", "color": "blue"},
	}, resp.Fields[byID["f_status"]].Attrs["options"])
	assert.Equal(t, "url", resp.Fields[byID["f_link"]].Attrs["value_type"])
	assert.NotContains(t, resp.Fields[byID["f_notes"]].Attrs, "value_type")
	assert.NotContains(t, resp.Fields[byID["f_notes"]].Attrs, "options")
}

func TestFieldsWithoutAttributesLicense(t *testing.T) {
	f := newFake()
	f.attributesAllowed = false

	rec := f.call(t, opFields, f.body(nil))

	require.Equal(t, http.StatusOK, rec.Code)
	resp := decodeBody[fieldsResp](t, rec)
	require.Len(t, resp.Fields, 6)
	assert.Equal(t, "run_status", resp.Fields[0].ID)
}

func TestFieldsSkipFieldsBoardsRejects(t *testing.T) {
	f := newFake()
	f.fields = append(f.fields,
		field("__reserved", "Reserved", model.PropertyFieldTypeText, "", nil),
		field("has space", "Spaced", model.PropertyFieldTypeText, "", nil),
		field(strings.Repeat("a", 65), "Long", model.PropertyFieldTypeText, "", nil),
	)

	rec := f.call(t, opFields, f.body(nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Len(t, decodeBody[fieldsResp](t, rec).Fields, 11)
}

func TestQuery(t *testing.T) {
	t.Run("filters the runs by the viewer, board team and playbook", func(t *testing.T) {
		f := newFake()
		f.addRun(f.newRun(100))

		rec := f.call(t, opQuery, f.body(nil))

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Len(t, f.listCalls, 1)
		call := f.listCalls[0]
		assert.Equal(t, app.RequesterInfo{UserID: f.userID, TeamID: f.teamID}, call.info)
		assert.Equal(t, app.PlaybookRunFilterOptions{
			PlaybookID: f.playbookID,
			TeamID:     f.teamID,
			Sort:       app.SortByCreateAt,
			Direction:  app.DirectionDesc,
			Page:       0,
			PerPage:    defaultPerPage,
			SkipExtras: true,
		}, call.opts)
	})

	t.Run("a playbook the user cannot view returns nothing", func(t *testing.T) {
		f := newFake()
		f.addRun(f.newRun(100))
		f.deniedPlaybooks[f.playbookID] = true

		rec := f.call(t, opQuery, f.body(nil))

		require.Equal(t, http.StatusForbidden, rec.Code)
		assert.NotContains(t, rec.Body.String(), "records")
		assert.Empty(t, f.listCalls)
	})

	t.Run("pages with an opaque cursor", func(t *testing.T) {
		f := newFake()
		for i := 0; i < 5; i++ {
			f.addRun(f.newRun(int64(100 - i)))
		}

		first := decodeBody[recordsResp](t, f.call(t, opQuery, f.body(map[string]any{"per_page": 2})))
		require.Len(t, first.Records, 2)
		assert.True(t, first.HasMore)
		assert.Equal(t, "1:runspage", first.Next)

		second := decodeBody[recordsResp](t, f.call(t, opQuery, f.body(map[string]any{"per_page": 2, "before": first.Next})))
		require.Len(t, second.Records, 2)
		assert.Equal(t, 1, f.listCalls[1].opts.Page)
		assert.Equal(t, "2:runspage", second.Next)

		last := decodeBody[recordsResp](t, f.call(t, opQuery, f.body(map[string]any{"per_page": 2, "before": second.Next})))
		require.Len(t, last.Records, 1)
		assert.False(t, last.HasMore)
		assert.Empty(t, last.Next)

		ids := map[string]bool{}
		for _, page := range []recordsResp{first, second, last} {
			for _, r := range page.Records {
				ids[r.ID] = true
			}
		}
		assert.Len(t, ids, 5)
	})

	t.Run("bad cursors", func(t *testing.T) {
		for _, cursor := range []string{"abc", "1", "-1:runspage", "x:runspage", "1:other", "99999999999:runspage", "1:runspage:2"} {
			f := newFake()

			rec := f.call(t, opQuery, f.body(map[string]any{"before": cursor}))

			require.Equal(t, http.StatusBadRequest, rec.Code, cursor)
			assert.Equal(t, messageBadCursor, errorMessage(t, rec))
			assert.Empty(t, f.listCalls)
		}
	})

	t.Run("per_page is clamped", func(t *testing.T) {
		for perPage, want := range map[int]int{0: 100, -5: 100, 1: 1, 50: 50, 200: 200, 5000: 200} {
			f := newFake()

			rec := f.call(t, opQuery, f.body(map[string]any{"per_page": perPage}))

			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, want, f.listCalls[0].opts.PerPage, perPage)
		}
	})

	t.Run("never returns more than per_page records", func(t *testing.T) {
		f := newFake()
		for i := 0; i < 3; i++ {
			f.addRun(f.newRun(int64(i + 1)))
		}
		over := &overfillingRuns{fake: f}
		h := NewHandler(NewProvider(Deps{
			Playbooks: f, Runs: over, Permissions: f, Properties: f, Users: f, Auditor: f,
			AttributesAllowed: func() bool { return true }, SiteURL: func() string { return "" },
		}))

		rec := callHandler(t, h, opQuery, f.body(map[string]any{"per_page": 2}), nil)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Len(t, decodeBody[recordsResp](t, rec).Records, 2)
	})

	t.Run("empty result has empty arrays", func(t *testing.T) {
		f := newFake()

		rec := f.call(t, opQuery, f.body(nil))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"records":[],"has_more":false}`, rec.Body.String())
	})
}

type overfillingRuns struct {
	*fake
}

func (o *overfillingRuns) GetPlaybookRuns(info app.RequesterInfo, opts app.PlaybookRunFilterOptions) (*app.GetPlaybookRunsResults, error) {
	opts.PerPage = 10
	return o.fake.GetPlaybookRuns(info, opts)
}

func TestQueryRecords(t *testing.T) {
	f := newFake()
	created := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC).UnixMilli()
	updated := created + 5000
	valueUpdated := created + 90000
	other := model.NewId()

	run := f.newRun(created)
	run.Name = strings.Repeat("é", 300)
	run.UpdateAt = updated
	run.EndAt = 0
	run.LastStatusUpdateAt = created + 1000
	run.ParticipantIDs = []string{f.userID, other}
	run.PropertyValues = []app.PropertyValue{
		propValue("rf_status", `"r_done"`, created+10),
		propValue("rf_notes", `"call the vendor"`, valueUpdated),
		propValue("rf_hidden", `"top secret"`, created+20),
		propValue("rf_owner", `"`+other+`"`, created+30),
		propValue("rf_link", `""`, created+40),
		propValue("unrelated", `"x"`, created+50),
	}
	f.addRun(run)

	rec := f.call(t, opQuery, f.body(nil))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	resp := decodeBody[recordsResp](t, rec)
	require.Len(t, resp.Records, 1)
	got := resp.Records[0]

	assert.Equal(t, run.ID, got.ID)
	assert.Equal(t, strings.Repeat("é", 256), got.Title)
	assert.Equal(t, "A summary", got.Description)
	assert.Equal(t, "https://mm.example.com/playbooks/runs/"+run.ID, got.URL)
	assert.Equal(t, created, got.CreateAt)
	assert.Equal(t, valueUpdated, got.UpdateAt)
	assert.True(t, got.Editable)

	want := map[string]string{
		"run_status":             `"InProgress"`,
		"run_owner":              fmt.Sprintf("%q", f.userID),
		"run_participants":       fmt.Sprintf(`[%q,%q]`, f.userID, other),
		"run_started":            `"2024-03-01T10:00:00Z"`,
		"run_last_status_update": `"2024-03-01T10:00:01Z"`,
		"f_status":               `"pb_done"`,
		"f_notes":                `"call the vendor"`,
		"f_owner":                fmt.Sprintf("%q", other),
	}
	assert.Len(t, got.Values, len(want))
	for fieldID, expected := range want {
		value, ok := valueOf(t, got, fieldID)
		require.True(t, ok, fieldID)
		assert.JSONEq(t, expected, string(value), fieldID)
	}
	for _, absent := range []string{"run_ended", "f_hidden", "f_link", "rf_status", "unrelated"} {
		_, ok := valueOf(t, got, absent)
		assert.False(t, ok, absent)
	}
}

func TestQueryRecordEditable(t *testing.T) {
	f := newFake()
	stranger := model.NewId()
	f.users[stranger] = &model.User{Id: stranger}

	active := f.addRun(f.newRun(300))
	finishedRun := f.newRun(200)
	finishedRun.CurrentStatus = app.StatusFinished
	finishedRun.EndAt = 250
	finished := f.addRun(finishedRun)

	editable := func(t *testing.T, userID string) map[string]bool {
		t.Helper()
		rec := f.call(t, opQuery, f.body(map[string]any{"acting_user_id": userID}))
		require.Equal(t, http.StatusOK, rec.Code)
		out := map[string]bool{}
		for _, r := range decodeBody[recordsResp](t, rec).Records {
			out[r.ID] = r.Editable
		}
		return out
	}

	t.Run("participant", func(t *testing.T) {
		assert.Equal(t, map[string]bool{active.ID: true, finished.ID: false}, editable(t, f.userID))
	})

	t.Run("stranger", func(t *testing.T) {
		assert.Equal(t, map[string]bool{active.ID: false, finished.ID: false}, editable(t, stranger))
	})

	t.Run("no attributes license", func(t *testing.T) {
		f.attributesAllowed = false
		defer func() { f.attributesAllowed = true }()

		assert.Equal(t, map[string]bool{active.ID: false, finished.ID: false}, editable(t, f.userID))
	})
}

func TestQueryWithoutAttributesLicense(t *testing.T) {
	f := newFake()
	run := f.newRun(100)
	run.PropertyValues = []app.PropertyValue{propValue("rf_notes", `"hello"`, 500)}
	f.addRun(run)
	f.attributesAllowed = false

	rec := f.call(t, opQuery, f.body(nil))

	require.Equal(t, http.StatusOK, rec.Code)
	got := decodeBody[recordsResp](t, rec).Records[0]
	for _, v := range got.Values {
		assert.True(t, strings.HasPrefix(v.FieldID, "run_"), v.FieldID)
	}
}

func TestQueryMapsOptionsToThePlaybook(t *testing.T) {
	f := newFake()
	run := f.newRun(100)
	// the run's own option ids differ from the playbook's
	run.PropertyValues = []app.PropertyValue{propValue("rf_status", `"r_todo"`, 150)}
	f.addRun(run)

	rec := f.call(t, opQuery, f.body(nil))

	got := decodeBody[recordsResp](t, rec).Records[0]
	value, ok := valueOf(t, got, "f_status")
	require.True(t, ok)
	assert.JSONEq(t, `"pb_todo"`, string(value))
}

func TestChanges(t *testing.T) {
	const since = 1000

	t.Run("requires a positive since", func(t *testing.T) {
		for _, s := range []any{0, -1, nil} {
			f := newFake()

			rec := f.call(t, opChanges, f.body(map[string]any{"since": s}))

			assert.Equal(t, http.StatusBadRequest, rec.Code, s)
			assert.Empty(t, f.listCalls)
		}
	})

	t.Run("runs updated after since", func(t *testing.T) {
		f := newFake()
		old := f.newRun(100)
		changed := f.newRun(200)
		changed.UpdateAt = since + 5
		f.addRun(old)
		f.addRun(changed)

		rec := f.call(t, opChanges, f.body(map[string]any{"since": since}))

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		resp := decodeBody[recordsResp](t, rec)
		require.Len(t, resp.Records, 1)
		assert.Equal(t, changed.ID, resp.Records[0].ID)
		assert.False(t, resp.HasMore)
		assert.Contains(t, rec.Body.String(), `"deleted_ids":[]`)
		assert.Equal(t, int64(since), f.listCalls[0].opts.ActivitySince)
		assert.Equal(t, f.teamID, f.listCalls[0].info.TeamID)
		assert.Equal(t, f.playbookID, f.listCalls[0].opts.PlaybookID)
	})

	t.Run("runs whose only change is a value", func(t *testing.T) {
		f := newFake()
		valueOnly := f.newRun(100)
		valueOnly.PropertyValues = []app.PropertyValue{propValue("rf_notes", `"edited"`, since+50)}
		f.addRun(valueOnly)
		f.valueRunIDs = []string{valueOnly.ID}

		rec := f.call(t, opChanges, f.body(map[string]any{"since": since}))

		require.Equal(t, http.StatusOK, rec.Code)
		resp := decodeBody[recordsResp](t, rec)
		require.Len(t, resp.Records, 1)
		assert.Equal(t, valueOnly.ID, resp.Records[0].ID)
		assert.Equal(t, int64(since+50), resp.Records[0].UpdateAt)
	})

	t.Run("excludes other playbooks, teams, unviewable runs and missing runs", func(t *testing.T) {
		f := newFake()

		otherPlaybook := f.newRun(100)
		otherPlaybook.PlaybookID = model.NewId()
		otherTeam := f.newRun(101)
		otherTeam.TeamID = f.otherTeamID
		hidden := f.newRun(102)
		kept := f.newRun(103)
		for _, r := range []*app.PlaybookRun{&otherPlaybook, &otherTeam, &hidden, &kept} {
			f.runs[r.ID] = r
		}
		f.runViewDenied[hidden.ID] = true
		f.valueRunIDs = []string{otherPlaybook.ID, otherTeam.ID, hidden.ID, model.NewId(), kept.ID}

		rec := f.call(t, opChanges, f.body(map[string]any{"since": since}))

		require.Equal(t, http.StatusOK, rec.Code)
		resp := decodeBody[recordsResp](t, rec)
		require.Len(t, resp.Records, 1)
		assert.Equal(t, kept.ID, resp.Records[0].ID)
	})

	t.Run("does not repeat a run already matched by its update time", func(t *testing.T) {
		f := newFake()
		both := f.newRun(100)
		both.UpdateAt = since + 10
		both.PropertyValues = []app.PropertyValue{propValue("rf_notes", `"edited"`, since+10)}
		f.addRun(both)
		f.valueRunIDs = []string{both.ID}

		resp := decodeBody[recordsResp](t, f.call(t, opChanges, f.body(map[string]any{"since": since})))

		require.Len(t, resp.Records, 1)
		assert.False(t, resp.HasMore)
	})

	t.Run("pages across both groups without exceeding per_page", func(t *testing.T) {
		f := newFake()
		var want []string
		for i := 0; i < 3; i++ {
			r := f.newRun(int64(500 - i))
			r.UpdateAt = since + 1
			want = append(want, f.addRun(r).ID)
		}
		var valueOnly []string
		for i := 0; i < 4; i++ {
			r := f.newRun(int64(400 - i))
			r.PropertyValues = []app.PropertyValue{propValue("rf_notes", `"x"`, since+2)}
			valueOnly = append(valueOnly, f.addRun(r).ID)
		}
		f.valueRunIDs = []string{valueOnly[3], valueOnly[1], valueOnly[0], valueOnly[2]}
		want = append(want, valueOnly...)

		var got []string
		cursor := ""
		pages := 0
		for {
			body := map[string]any{"since": since, "per_page": 2}
			if cursor != "" {
				body["before"] = cursor
			}
			resp := decodeBody[recordsResp](t, f.call(t, opChanges, f.body(body)))
			require.LessOrEqual(t, len(resp.Records), 2)
			for _, r := range resp.Records {
				got = append(got, r.ID)
			}
			pages++
			require.LessOrEqual(t, pages, 10)
			if !resp.HasMore {
				assert.Empty(t, resp.Next)
				break
			}
			require.NotEmpty(t, resp.Next)
			cursor = resp.Next
		}

		assert.Equal(t, want, got)
		assert.Equal(t, 4, pages)
	})

	t.Run("skips the value lookup while the run page is full", func(t *testing.T) {
		f := newFake()
		for i := 0; i < 3; i++ {
			r := f.newRun(int64(500 - i))
			r.UpdateAt = since + 1
			f.addRun(r)
		}
		f.valueRunIDs = []string{model.NewId()}

		resp := decodeBody[recordsResp](t, f.call(t, opChanges, f.body(map[string]any{"since": since, "per_page": 2})))

		assert.Len(t, resp.Records, 2)
		assert.True(t, resp.HasMore)
	})

	t.Run("value-only changes are not reported without the attributes license", func(t *testing.T) {
		f := newFake()
		r := f.newRun(100)
		f.addRun(r)
		f.valueRunIDs = []string{r.ID}
		f.attributesAllowed = false

		resp := decodeBody[recordsResp](t, f.call(t, opChanges, f.body(map[string]any{"since": since})))

		assert.Empty(t, resp.Records)
	})
}

func updateBody(f *fake, runID, fieldID string, value any) map[string]any {
	return f.body(map[string]any{"record_id": runID, "field_id": fieldID, "value": value})
}

func TestUpdate(t *testing.T) {
	t.Run("writes through the run service with the run's ids", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_status", "pb_done"))

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Len(t, f.setCalls, 1)
		assert.Equal(t, f.userID, f.setCalls[0].userID)
		assert.Equal(t, run.ID, f.setCalls[0].runID)
		assert.Equal(t, "rf_status", f.setCalls[0].fieldID)
		assert.JSONEq(t, `"r_done"`, string(f.setCalls[0].value))

		resp := decodeBody[struct {
			Record record `json:"record"`
		}](t, rec)
		assert.Equal(t, run.ID, resp.Record.ID)
		assert.True(t, resp.Record.Editable)
		value, ok := valueOf(t, resp.Record, "f_status")
		require.True(t, ok)
		assert.JSONEq(t, `"pb_done"`, string(value))
		assert.Greater(t, resp.Record.UpdateAt, int64(100))
	})

	t.Run("text and user values are sanitized by the service", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))
		lead := model.NewId()

		require.Equal(t, http.StatusOK, f.call(t, opUpdate, updateBody(f, run.ID, "f_notes", "  hello ")).Code)
		require.Equal(t, http.StatusOK, f.call(t, opUpdate, updateBody(f, run.ID, "f_owner", lead)).Code)

		require.Len(t, f.setCalls, 2)
		assert.JSONEq(t, `"  hello "`, string(f.setCalls[0].value))
		assert.Equal(t, "rf_owner", f.setCalls[1].fieldID)
		assert.JSONEq(t, fmt.Sprintf("%q", lead), string(f.setCalls[1].value))
	})

	t.Run("clearing writes null", func(t *testing.T) {
		for name, value := range map[string]any{"null": nil, "empty string": "", "empty list": []string{}} {
			t.Run(name, func(t *testing.T) {
				f := newFake()
				r := f.newRun(100)
				r.PropertyValues = []app.PropertyValue{propValue("rf_status", `"r_done"`, 110)}
				run := f.addRun(r)

				rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_status", value))

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Len(t, f.setCalls, 1)
				assert.Equal(t, "rf_status", f.setCalls[0].fieldID)
				assert.Equal(t, "null", string(f.setCalls[0].value))

				got := decodeBody[struct {
					Record record `json:"record"`
				}](t, rec).Record
				_, ok := valueOf(t, got, "f_status")
				assert.False(t, ok)
			})
		}
	})

	t.Run("a missing value clears too", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))

		rec := f.call(t, opUpdate, f.body(map[string]any{"record_id": run.ID, "field_id": "f_notes"}))

		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, f.setCalls, 1)
		assert.Equal(t, "null", string(f.setCalls[0].value))
	})

	t.Run("whitespace-only text clears", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))
		trimming := &trimmingProperties{fake: f}
		h := NewHandler(NewProvider(Deps{
			Playbooks: f, Runs: f, Permissions: f, Properties: trimming, Users: f, Auditor: f,
			AttributesAllowed: func() bool { return true }, SiteURL: func() string { return "" },
		}))

		rec := callHandler(t, h, opUpdate, updateBody(f, run.ID, "f_notes", "   "), nil)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, "null", string(f.setCalls[0].value))
	})

	t.Run("select options are mapped from the playbook to the run", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))
		// the playbook gained a renamed first option after the run started
		f.fields[1] = field("f_status", "Stage", model.PropertyFieldTypeSelect, "", opts("pb_new", "TODO", "pb_done", "Done"))

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_status", "pb_new"))

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `"r_todo"`, string(f.setCalls[0].value))
	})

	t.Run("bad option", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_status", "r_done"))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, messageOptionMissing, errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("invalid value for the type", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_notes", 42))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, messageBadValue, errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("no manage permission", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))
		stranger := model.NewId()
		f.users[stranger] = &model.User{Id: stranger}

		body := updateBody(f, run.ID, "f_notes", "x")
		body["acting_user_id"] = stranger
		rec := f.call(t, opUpdate, body)

		require.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, messageCantEditRun, errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("a run the user cannot view looks missing", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))
		f.runViewDenied[run.ID] = true

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_notes", "x"))

		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Equal(t, messageNotFound, errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("finished run", func(t *testing.T) {
		f := newFake()
		r := f.newRun(100)
		r.CurrentStatus = app.StatusFinished
		run := f.addRun(r)

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_notes", "x"))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, messageFinishedRun, errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("built-in, hidden and unknown fields", func(t *testing.T) {
		for _, fieldID := range []string{"run_status", "run_owner", "run_anything", "f_hidden", "rf_notes", "nope", ""} {
			f := newFake()
			run := f.addRun(f.newRun(100))

			rec := f.call(t, opUpdate, updateBody(f, run.ID, fieldID, "x"))

			require.Equal(t, http.StatusBadRequest, rec.Code, fieldID)
			assert.Equal(t, messageNotEditable, errorMessage(t, rec), fieldID)
			assert.Empty(t, f.setCalls)
		}
	})

	t.Run("run without the attribute", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_due", "2024-03-01"))

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, "This run doesn't have the attribute Due.", errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("run of another playbook or missing run", func(t *testing.T) {
		f := newFake()
		foreign := f.newRun(100)
		foreign.PlaybookID = model.NewId()
		f.addRun(foreign)

		for _, id := range []string{foreign.ID, model.NewId(), "bad"} {
			rec := f.call(t, opUpdate, updateBody(f, id, "f_notes", "x"))

			require.Equal(t, http.StatusNotFound, rec.Code, id)
			assert.Equal(t, messageNotFound, errorMessage(t, rec))
		}
		assert.Empty(t, f.setCalls)
	})

	t.Run("no attributes license", func(t *testing.T) {
		f := newFake()
		run := f.addRun(f.newRun(100))
		f.attributesAllowed = false

		rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_notes", "x"))

		require.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, messageNoAttributes, errorMessage(t, rec))
		assert.Empty(t, f.setCalls)
	})

	t.Run("service errors", func(t *testing.T) {
		for name, tc := range map[string]struct {
			err     error
			status  int
			message string
		}{
			"user not on the team":   {errors.Wrap(app.ErrNoPermissions, "user"), http.StatusBadRequest, messageUserNotOnRun},
			"field not on the run":   {errors.Wrap(app.ErrPropertyFieldNotOnRun, "field"), http.StatusBadRequest, "This run doesn't have the attribute Notes."},
			"something else broke":   {errors.New("db down"), http.StatusInternalServerError, messageInternal},
			"not found is not a 4xx": {errors.Wrap(app.ErrNotFound, "run"), http.StatusInternalServerError, messageInternal},
		} {
			t.Run(name, func(t *testing.T) {
				f := newFake()
				run := f.addRun(f.newRun(100))
				f.setErr = tc.err

				rec := f.call(t, opUpdate, updateBody(f, run.ID, "f_notes", "x"))

				require.Equal(t, tc.status, rec.Code)
				assert.Equal(t, tc.message, errorMessage(t, rec))
				assert.NotContains(t, rec.Body.String(), "db down")
			})
		}
	})
}

type trimmingProperties struct {
	*fake
}

func (p *trimmingProperties) SanitizePropertyValue(_ model.PropertyFieldType, raw json.RawMessage) (json.RawMessage, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return json.Marshal(strings.TrimSpace(s))
}
