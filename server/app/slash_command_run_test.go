// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slashPropertyStub records run-field reads and sanitizes with the real property service.
type slashPropertyStub struct {
	allocPropertyServiceStub
	runFields []PropertyField
	runReads  int
	real      propertyService
}

func (s *slashPropertyStub) GetRunPropertyFields(string) ([]PropertyField, error) {
	s.runReads++
	return s.runFields, nil
}

func (s *slashPropertyStub) SanitizePropertyValue(fieldType model.PropertyFieldType, raw json.RawMessage) (json.RawMessage, error) {
	return s.real.SanitizePropertyValue(fieldType, raw)
}

type slashUnlicensedChecker struct{ allowAllLicenseChecker }

func (slashUnlicensedChecker) PlaybookAttributesAllowed() bool { return false }

func TestResolveSlashCommandForRun(t *testing.T) {
	t.Run("sanitize then substitute text", func(t *testing.T) {
		api := &plugintest.API{}
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(api, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		fieldID := model.NewId()
		run := &PlaybookRun{
			ID: "run1",
			PropertyFields: []PropertyField{{
				PropertyField: model.PropertyField{ID: fieldID, Name: "Zone", Type: model.PropertyFieldTypeText},
			}},
			PropertyValues: []PropertyValue{
				PropertyValue(model.PropertyValue{FieldID: fieldID, Value: json.RawMessage(`"  us-east  "`)}),
			},
		}
		got, err := svc.resolveSlashCommandForRun("/echo {Zone}", run)
		require.NoError(t, err)
		assert.Equal(t, "/echo us-east", got)
	})

	t.Run("usernames for owner creator and user fields", func(t *testing.T) {
		api := &plugintest.API{}
		ownerID := model.NewId()
		creatorID := model.NewId()
		userID := model.NewId()
		otherID := model.NewId()
		api.On("GetUser", ownerID).Return(&model.User{Id: ownerID, Username: "owner"}, nil)
		api.On("GetUser", creatorID).Return(&model.User{Id: creatorID, Username: "creator"}, nil)
		api.On("GetUser", userID).Return(&model.User{Id: userID, Username: "alice"}, nil)
		api.On("GetUser", otherID).Return(&model.User{Id: otherID, Username: "bob"}, nil)

		fieldUser := model.NewId()
		fieldMulti := model.NewId()
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(api, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		run := &PlaybookRun{
			ID:             "run1",
			OwnerUserID:    ownerID,
			ReporterUserID: creatorID,
			SequentialID:   "INC-00001",
			PropertyFields: []PropertyField{
				{PropertyField: model.PropertyField{ID: fieldUser, Name: "Assignee", Type: model.PropertyFieldTypeUser}},
				{PropertyField: model.PropertyField{ID: fieldMulti, Name: "Watchers", Type: model.PropertyFieldTypeMultiuser}},
			},
			PropertyValues: []PropertyValue{
				PropertyValue(model.PropertyValue{FieldID: fieldUser, Value: json.RawMessage(`"` + userID + `"`)}),
				PropertyValue(model.PropertyValue{FieldID: fieldMulti, Value: json.RawMessage(`["` + userID + `","` + otherID + `"]`)}),
			},
		}
		got, err := svc.resolveSlashCommandForRun("/echo {SEQ} {OWNER} {CREATOR} {Assignee} {Watchers}", run)
		require.NoError(t, err)
		assert.Equal(t, "/echo INC-00001 @owner @creator @alice @alice,@bob", got)
		api.AssertExpectations(t)
	})

	t.Run("run date in the creator's timezone", func(t *testing.T) {
		api := &plugintest.API{}
		creatorID := model.NewId()
		api.On("GetUser", creatorID).Return(&model.User{Id: creatorID, Username: "creator", Timezone: model.StringMap{
			"useAutomaticTimezone": "false",
			"manualTimezone":       "Asia/Tokyo",
		}}, nil)
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(api, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		createAt := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC).UnixMilli()
		run := &PlaybookRun{ID: "run1", ReporterUserID: creatorID, CreateAt: createAt}
		got, err := svc.resolveSlashCommandForRun("/echo {RUN_DATE}", run)
		require.NoError(t, err)
		assert.Equal(t, "/echo 2026-01-02", got)
	})

	t.Run("field named RUN_DATE overrides the token", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(&plugintest.API{}, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		fieldID := model.NewId()
		run := &PlaybookRun{
			ID: "run1",
			PropertyFields: []PropertyField{{
				PropertyField: model.PropertyField{ID: fieldID, Name: "Run_Date", Type: model.PropertyFieldTypeText},
			}},
			PropertyValues: []PropertyValue{
				PropertyValue(model.PropertyValue{FieldID: fieldID, Value: json.RawMessage(`"Q3"`)}),
			},
		}
		got, err := svc.resolveSlashCommandForRun("/echo {RUN_DATE}", run)
		require.NoError(t, err)
		assert.Equal(t, "/echo Q3", got)
	})

	t.Run("failed user lookup", func(t *testing.T) {
		api := &plugintest.API{}
		ownerID := model.NewId()
		api.On("GetUser", ownerID).Return((*model.User)(nil), &model.AppError{Message: "missing"})
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(api, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		run := &PlaybookRun{ID: "run1", OwnerUserID: ownerID, SequentialID: "INC-00001"}
		_, err := svc.resolveSlashCommandForRun("/echo {OWNER}", run)
		require.ErrorIs(t, err, ErrSlashCommandVariable)
		assert.Contains(t, err.Error(), "could not be resolved")
	})

	t.Run("deleted user lookup", func(t *testing.T) {
		api := &plugintest.API{}
		ownerID := model.NewId()
		api.On("GetUser", ownerID).Return(&model.User{Id: ownerID, Username: "gone", DeleteAt: 1}, nil)
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(api, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		_, err := svc.resolveSlashCommandForRun("/echo {OWNER}", &PlaybookRun{ID: "run1", OwnerUserID: ownerID})
		require.ErrorIs(t, err, ErrSlashCommandVariable)
	})

	t.Run("multiselect joins option names", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(&plugintest.API{}, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		fieldID := model.NewId()
		run := &PlaybookRun{
			ID: "run1",
			PropertyFields: []PropertyField{{
				PropertyField: model.PropertyField{ID: fieldID, Name: "Zone", Type: model.PropertyFieldTypeMultiselect},
				Attrs: Attrs{Options: model.PropertyOptions[*model.PluginPropertyOption]{
					model.NewPluginPropertyOption("o1", "east"),
					model.NewPluginPropertyOption("o2", "west"),
				}},
			}},
			PropertyValues: []PropertyValue{
				PropertyValue(model.PropertyValue{FieldID: fieldID, Value: json.RawMessage(`["o1","o2"]`)}),
			},
		}
		got, err := svc.resolveSlashCommandForRun("/echo {Zone}", run)
		require.NoError(t, err)
		assert.Equal(t, "/echo east,west", got)
	})

	t.Run("select option that no longer exists", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(&plugintest.API{}, &plugintest.Driver{}),
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: &propertyService{},
		}
		fieldID := model.NewId()
		run := &PlaybookRun{
			ID: "run1",
			PropertyFields: []PropertyField{{
				PropertyField: model.PropertyField{ID: fieldID, Name: "Zone", Type: model.PropertyFieldTypeSelect},
				Attrs: Attrs{Options: model.PropertyOptions[*model.PluginPropertyOption]{
					model.NewPluginPropertyOption("o1", "east"),
				}},
			}},
			PropertyValues: []PropertyValue{
				PropertyValue(model.PropertyValue{FieldID: fieldID, Value: json.RawMessage(`"missing"`)}),
			},
		}
		_, err := svc.resolveSlashCommandForRun("/echo {Zone}", run)
		require.ErrorIs(t, err, ErrSlashCommandVariable)
		assert.Contains(t, err.Error(), "option that no longer exists")
	})

	t.Run("unlicensed field is not substituted", func(t *testing.T) {
		props := &slashPropertyStub{runFields: []PropertyField{{
			PropertyField: model.PropertyField{ID: "f1", Name: "Zone", Type: model.PropertyFieldTypeText},
		}}}
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(&plugintest.API{}, &plugintest.Driver{}),
			licenseChecker:  slashUnlicensedChecker{},
			propertyService: props,
		}
		run := &PlaybookRun{ID: "run1", SequentialID: "INC-00001", Summary: "$env=prod"}
		_, err := svc.resolveSlashCommandForRun("/echo {Zone}", run)
		require.ErrorIs(t, err, ErrSlashCommandVariable)
		assert.Contains(t, err.Error(), "Playbook attributes require a license")

		got, err := svc.resolveSlashCommandForRun("/echo {SEQ} $env", run)
		require.NoError(t, err)
		assert.Equal(t, "/echo INC-00001 prod", got)
		assert.Equal(t, 2, props.runReads)
	})

	t.Run("unlicensed save rejects a stored field in the trigger", func(t *testing.T) {
		props := &slashPropertyStub{runFields: []PropertyField{{
			PropertyField: model.PropertyField{ID: "f1", Name: "Zone", Type: model.PropertyFieldTypeText},
		}}}
		svc := &PlaybookRunServiceImpl{
			licenseChecker:  slashUnlicensedChecker{},
			propertyService: props,
		}
		run := &PlaybookRun{ID: "run1"}

		err := svc.validateRunCommand(run, "/{Zone} show")
		require.ErrorIs(t, err, ErrSlashCommandVariable)
		assert.Contains(t, err.Error(), "command name")
		assert.Equal(t, 1, props.runReads)

		require.NoError(t, svc.validateRunCommand(run, "/echo hi"))
		assert.Equal(t, 1, props.runReads)
	})

	t.Run("licensed save uses the fields already on the run", func(t *testing.T) {
		props := &slashPropertyStub{}
		svc := &PlaybookRunServiceImpl{
			licenseChecker:  allowAllLicenseChecker{},
			propertyService: props,
		}
		run := &PlaybookRun{PropertyFields: []PropertyField{{
			PropertyField: model.PropertyField{Name: "Zone", Type: model.PropertyFieldTypeText},
		}}}
		err := svc.validateRunCommand(run, "/{Zone} show")
		require.ErrorIs(t, err, ErrSlashCommandVariable)
		assert.Zero(t, props.runReads)
	})

	t.Run("unlicensed read is skipped when there is no brace", func(t *testing.T) {
		props := &slashPropertyStub{}
		svc := &PlaybookRunServiceImpl{
			pluginAPI:       pluginapi.NewClient(&plugintest.API{}, &plugintest.Driver{}),
			licenseChecker:  slashUnlicensedChecker{},
			propertyService: props,
		}
		got, err := svc.resolveSlashCommandForRun("/echo $env", &PlaybookRun{ID: "run1", Summary: "$env=prod"})
		require.NoError(t, err)
		assert.Equal(t, "/echo prod", got)
		assert.Zero(t, props.runReads)
	})
}

func TestCapAuditCommand(t *testing.T) {
	assert.Equal(t, "/echo hi", capAuditCommand("/echo hi"))
	long := strings.Repeat("é", maxAuditCommandRunes+8)
	got := capAuditCommand(long)
	assert.Equal(t, maxAuditCommandRunes, utf8.RuneCountInString(got))
	assert.Equal(t, strings.Repeat("é", maxAuditCommandRunes), got)
}
