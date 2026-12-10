// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

// importingPlaybookService records the playbook it is asked to import.
type importingPlaybookService struct {
	app.PlaybookService
	imported *app.PlaybookImportData
}

func (s *importingPlaybookService) Import(data app.PlaybookImportData, _ string) (string, error) {
	s.imported = &data
	return model.NewId(), nil
}

func TestImportPlaybookPhases(t *testing.T) {
	const userID, teamID = "importer", "team1"

	importPlaybook := func(t *testing.T, customPhases string) (*importingPlaybookService, int) {
		t.Helper()

		mockAPI := &plugintest.API{}
		mockAPI.On("HasPermissionToTeam", userID, teamID, model.PermissionPublicPlaybookCreate).Return(true)
		mockAPI.On("GetConfig").Return(&model.Config{ServiceSettings: model.ServiceSettings{SiteURL: model.NewPointer("http://localhost:8065")}}).Maybe()
		client := pluginapi.NewClient(mockAPI, nil)

		playbooks := &importingPlaybookService{}
		handler := &PlaybookHandler{
			ErrorHandler:    &ErrorHandler{},
			playbookService: playbooks,
			pluginAPI:       client,
			permissions:     app.NewPermissionsService(playbooks, nil, client, nil, allowAllLicense{}),
			licenseChecker:  allowAllLicense{},
		}

		body := `{"version": 1, "title": "Imported", "team_id": "` + teamID + `", "custom_phases": ` + customPhases + `}`
		rec := callHandler(t, handler.importPlaybook, http.MethodPost, "/playbooks/import?team_id="+teamID, userID, body, nil)
		return playbooks, rec.Code
	}

	t.Run("normalizes the custom phases of an imported playbook", func(t *testing.T) {
		playbooks, code := importPlaybook(t, `[{"id": "not-an-id", "title": "  Draft "}, {"title": "Review"}]`)

		require.Equal(t, http.StatusCreated, code)
		require.NotNil(t, playbooks.imported)
		phases := playbooks.imported.Playbook.CustomPhases
		require.Len(t, phases, 2)
		assert.Equal(t, "Draft", phases[0].Title)
		assert.Equal(t, "Review", phases[1].Title)
		for _, phase := range phases {
			assert.True(t, model.IsValidId(phase.ID), "phase %q got a valid id", phase.Title)
		}
		assert.NotEqual(t, phases[0].ID, phases[1].ID)
	})

	for name, phases := range map[string]string{
		"two phases with the same name": `[{"title": "Draft"}, {"title": "draft"}]`,
		"a phase without a name":        `[{"title": "  "}]`,
		"too many phases":               tooManyPhases(),
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			playbooks, code := importPlaybook(t, phases)

			assert.Equal(t, http.StatusBadRequest, code)
			assert.Nil(t, playbooks.imported, "nothing is imported")
		})
	}
}

func tooManyPhases() string {
	phases := make([]app.CustomPhase, app.MaxCustomPhases+1)
	for i := range phases {
		phases[i] = app.CustomPhase{Title: model.NewId()}
	}
	encoded, _ := json.Marshal(phases)
	return string(encoded)
}
