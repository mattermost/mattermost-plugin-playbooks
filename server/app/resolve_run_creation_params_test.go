// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"errors"
	"testing"

	mm_model "github.com/mattermost/mattermost/server/public/model"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Stubs
// ---------------------------------------------------------------------------

// stubUpsertPropertyService implements PropertyService with only UpsertRunPropertyValueWithField wired.
type stubUpsertPropertyService struct {
	upsertErr    error
	upsertCalled int
}

func (s *stubUpsertPropertyService) UpsertRunPropertyValueWithField(_ string, f *PropertyField, _ json.RawMessage) (*PropertyValue, error) {
	s.upsertCalled++
	if s.upsertErr != nil {
		return nil, s.upsertErr
	}
	return &PropertyValue{FieldID: f.ID}, nil
}

// Panicking stubs for the rest of the PropertyService interface.
func (s *stubUpsertPropertyService) CreatePropertyField(_ string, _ PropertyField) (*PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) ImportPropertyField(_ string, _ PropertyField) (*PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetPropertyField(_ string) (*PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetPropertyFields(_ string) ([]PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetPropertyFieldsSince(_ string, _ int64) ([]PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetPropertyFieldsCount(_ string) (int, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunPropertyFields(_ string) ([]PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunPropertyFieldsSince(_ string, _ int64) ([]PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunPropertyValues(_ string) ([]PropertyValue, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunPropertyValuesSince(_ string, _ int64) ([]PropertyValue, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunPropertyValueByFieldID(_, _ string) (*PropertyValue, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) UpdatePropertyField(_ string, _ PropertyField) (*PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) DeletePropertyField(_, _ string) error { panic("not called") }
func (s *stubUpsertPropertyService) ReorderPropertyFields(_, _ string, _ int) ([]PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) CopyPlaybookPropertiesToRun(_, _ string) (*PropertyCopyResult, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) CopyPlaybookPropertiesToPlaybook(_, _ string) (*PropertyCopyResult, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) UpsertRunPropertyValue(_, _ string, _ json.RawMessage) (*PropertyValue, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) SanitizePropertyValue(_ mm_model.PropertyFieldType, _ json.RawMessage) (json.RawMessage, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunsPropertyFields(_ []string) (map[string][]PropertyField, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunsPropertyValues(_ []string) (map[string][]PropertyValue, error) {
	panic("not called")
}
func (s *stubUpsertPropertyService) GetRunIDsWithValuesUpdatedSince(_ int64, _ int) ([]string, error) {
	panic("not called")
}

// stubUpsertPropertyServiceCapture is like stubUpsertPropertyService but also records the last value passed to UpsertRunPropertyValueWithField.
type stubUpsertPropertyServiceCapture struct {
	stubUpsertPropertyService
	lastValue json.RawMessage
}

func (s *stubUpsertPropertyServiceCapture) UpsertRunPropertyValueWithField(_ string, f *PropertyField, v json.RawMessage) (*PropertyValue, error) {
	s.upsertCalled++
	s.lastValue = v
	if s.upsertErr != nil {
		return nil, s.upsertErr
	}
	return &PropertyValue{FieldID: f.ID}, nil
}

// ---------------------------------------------------------------------------
// Tests for applyInitialPropertyValues
// ---------------------------------------------------------------------------

func TestApplyInitialPropertyValues(t *testing.T) {
	playbookFieldID := mm_model.NewId()
	runFieldID := mm_model.NewId()

	makeRun := func() *PlaybookRun {
		return &PlaybookRun{ID: mm_model.NewId()}
	}

	makeCopyResult := func() *PropertyCopyResult {
		pf := PropertyField{}
		pf.ID = runFieldID
		pf.Name = "Priority"
		return &PropertyCopyResult{
			CopiedFields:  []PropertyField{pf},
			FieldMappings: map[string]string{playbookFieldID: runFieldID},
		}
	}

	logger := logrus.NewEntry(logrus.StandardLogger())

	t.Run("known field value is upserted and appended to run", func(t *testing.T) {
		stub := &stubUpsertPropertyService{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		result, err := svc.applyInitialPropertyValues(makeRun(), makeCopyResult(), map[string]json.RawMessage{
			playbookFieldID: json.RawMessage(`"high"`),
		}, logger)

		require.NoError(t, err)
		require.Equal(t, 1, stub.upsertCalled)
		require.Len(t, result.PropertyValues, 1)
		assert.Equal(t, runFieldID, result.PropertyValues[0].FieldID)
	})

	t.Run("unknown playbook field ID returns error", func(t *testing.T) {
		stub := &stubUpsertPropertyService{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		_, err := svc.applyInitialPropertyValues(makeRun(), makeCopyResult(), map[string]json.RawMessage{
			"unknown_field_id": json.RawMessage(`"high"`),
		}, logger)

		assert.Error(t, err)
		assert.Equal(t, 0, stub.upsertCalled)
	})

	t.Run("nil raw value is skipped", func(t *testing.T) {
		stub := &stubUpsertPropertyService{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		result, err := svc.applyInitialPropertyValues(makeRun(), makeCopyResult(), map[string]json.RawMessage{
			playbookFieldID: nil,
		}, logger)

		require.NoError(t, err)
		assert.Equal(t, 0, stub.upsertCalled)
		assert.Empty(t, result.PropertyValues)
	})

	t.Run("upsert failure aborts and returns error", func(t *testing.T) {
		stub := &stubUpsertPropertyService{upsertErr: errors.New("db error")}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		_, err := svc.applyInitialPropertyValues(makeRun(), makeCopyResult(), map[string]json.RawMessage{
			playbookFieldID: json.RawMessage(`"high"`),
		}, logger)

		assert.Equal(t, 1, stub.upsertCalled, "upsert was attempted")
		assert.Error(t, err)
	})

	t.Run("empty initialValues leaves run unchanged", func(t *testing.T) {
		stub := &stubUpsertPropertyService{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		result, err := svc.applyInitialPropertyValues(makeRun(), makeCopyResult(), map[string]json.RawMessage{}, logger)

		require.NoError(t, err)
		assert.Equal(t, 0, stub.upsertCalled)
		assert.Empty(t, result.PropertyValues)
	})

	t.Run("select field value is translated via OptionMappings before upsert", func(t *testing.T) {
		stub := &stubUpsertPropertyServiceCapture{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		copyResult := makeCopyResult()
		copyResult.OptionMappings = map[string]string{"pb-opt-1": "run-opt-1"}

		result, err := svc.applyInitialPropertyValues(makeRun(), copyResult, map[string]json.RawMessage{
			playbookFieldID: json.RawMessage(`"pb-opt-1"`),
		}, logger)

		require.NoError(t, err)
		require.Equal(t, 1, stub.upsertCalled)
		require.Len(t, result.PropertyValues, 1)
		assert.Equal(t, json.RawMessage(`"run-opt-1"`), stub.lastValue)
	})

	t.Run("run field not in CopiedFields returns error", func(t *testing.T) {
		stub := &stubUpsertPropertyService{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		// FieldMappings maps a playbook field to a run field ID that is NOT in CopiedFields.
		copyResult := &PropertyCopyResult{
			CopiedFields:  []PropertyField{},
			FieldMappings: map[string]string{playbookFieldID: runFieldID},
		}

		_, err := svc.applyInitialPropertyValues(makeRun(), copyResult, map[string]json.RawMessage{
			playbookFieldID: json.RawMessage(`"high"`),
		}, logger)

		assert.Error(t, err)
		assert.Equal(t, 0, stub.upsertCalled)
	})

	t.Run("multiselect value with one unknown option ID is dropped before upsert", func(t *testing.T) {
		stub := &stubUpsertPropertyServiceCapture{}
		svc := &PlaybookRunServiceImpl{propertyService: stub}

		copyResult := makeCopyResult()
		copyResult.OptionMappings = map[string]string{"pb-opt-1": "run-opt-1"}

		result, err := svc.applyInitialPropertyValues(makeRun(), copyResult, map[string]json.RawMessage{
			playbookFieldID: json.RawMessage(`["pb-opt-1","unknown-opt"]`),
		}, logger)

		require.NoError(t, err)
		require.Equal(t, 1, stub.upsertCalled)
		require.Len(t, result.PropertyValues, 1)
		var translated []string
		require.NoError(t, json.Unmarshal(stub.lastValue, &translated))
		assert.Equal(t, []string{"run-opt-1"}, translated)
	})
}

// ---------------------------------------------------------------------------
// Tests for ResolveRunCreationParams
// ---------------------------------------------------------------------------

func TestResolveRunCreationParams_NilPlaybook(t *testing.T) {
	svc := &PlaybookRunServiceImpl{}
	run := &PlaybookRun{ID: mm_model.NewId()}

	err := svc.ResolveRunCreationParams(run, nil, nil, RunSourcePost)

	require.NoError(t, err)
}

func TestResolveRunCreationParams_PlaybookIDMismatch(t *testing.T) {
	svc := &PlaybookRunServiceImpl{licenseChecker: &stubLicenseCheckerNoAttributes{}}

	run := &PlaybookRun{PlaybookID: "pb_a"}
	pb := &Playbook{ID: "pb_b"}

	err := svc.ResolveRunCreationParams(run, pb, nil, RunSourcePost)

	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrMalformedPlaybookRun))
}

func TestResolveRunCreationParams_SetsPlaybookIDFromPlaybook(t *testing.T) {
	pbID := mm_model.NewId()

	svc := &PlaybookRunServiceImpl{
		licenseChecker: &stubLicenseCheckerNoAttributes{},
	}

	run := &PlaybookRun{PlaybookID: ""}
	pb := &Playbook{ID: pbID, ChannelNameTemplate: "", RunNumberPrefix: ""}

	err := svc.ResolveRunCreationParams(run, pb, nil, RunSourcePost)

	require.NoError(t, err)
	assert.Equal(t, pbID, run.PlaybookID)
}

func TestResolveRunCreationParams_DoesNotAllocateRunNumber(t *testing.T) {
	pbID := mm_model.NewId()

	svc := &PlaybookRunServiceImpl{
		licenseChecker: &stubLicenseCheckerNoAttributes{},
	}

	run := &PlaybookRun{PlaybookID: pbID}
	pb := &Playbook{ID: pbID, ChannelNameTemplate: "", RunNumberPrefix: "INC"}

	err := svc.ResolveRunCreationParams(run, pb, nil, RunSourcePost)

	require.NoError(t, err)
	// Allocation now happens exclusively in CreatePlaybookRun via resolveAndAllocate.
	assert.Equal(t, int64(0), run.RunNumber)
	assert.Equal(t, "", run.SequentialID)
}

func TestResolveRunCreationParams_OverrideAllowedTemplateSkipsDryRunValidation(t *testing.T) {
	zoneField := PropertyField{
		PropertyField: mm_model.PropertyField{
			ID:   "fld_zone",
			Name: "Zone",
			Type: mm_model.PropertyFieldTypeText,
		},
	}
	pb := &Playbook{
		ID:                        mm_model.NewId(),
		ChannelNameTemplate:       "{Zone}",
		ChannelNameTemplateLocked: false,
	}
	svc := &PlaybookRunServiceImpl{
		propertyService: &allocPropertyServiceStub{fields: []PropertyField{zoneField}},
		licenseChecker:  &allocLicenseCheckerWithAttributes{},
	}

	run := &PlaybookRun{PlaybookID: pb.ID}
	err := svc.ResolveRunCreationParams(run, pb, nil, RunSourcePost)

	require.NoError(t, err, "an override-allowed template is only a prefill, so a missing field value must not block preflight")
}

func TestResolveRunCreationParams_OverrideNotAllowedTemplateStillValidates(t *testing.T) {
	zoneField := PropertyField{
		PropertyField: mm_model.PropertyField{
			ID:   "fld_zone",
			Name: "Zone",
			Type: mm_model.PropertyFieldTypeText,
		},
	}
	pb := &Playbook{
		ID:                        mm_model.NewId(),
		ChannelNameTemplate:       "{Zone}",
		ChannelNameTemplateLocked: true,
	}
	svc := &PlaybookRunServiceImpl{
		propertyService: &allocPropertyServiceStub{fields: []PropertyField{zoneField}},
		licenseChecker:  &allocLicenseCheckerWithAttributes{},
	}

	run := &PlaybookRun{PlaybookID: pb.ID}
	err := svc.ResolveRunCreationParams(run, pb, nil, RunSourcePost)

	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrMalformedPlaybookRun))
}

func TestResolveRunCreationParams_UnlockedPropertyTemplateAllowsDialogAndCommandSources(t *testing.T) {
	zoneField := PropertyField{
		PropertyField: mm_model.PropertyField{
			ID:   "fld_zone",
			Name: "Zone",
			Type: mm_model.PropertyFieldTypeText,
		},
	}
	pb := &Playbook{
		ID:                        mm_model.NewId(),
		ChannelNameTemplate:       "{Zone}",
		ChannelNameTemplateLocked: false,
	}
	svc := &PlaybookRunServiceImpl{
		propertyService: &allocPropertyServiceStub{fields: []PropertyField{zoneField}},
		licenseChecker:  &allocLicenseCheckerWithAttributes{},
	}

	for _, source := range []string{RunSourceDialog, RunSourceCommand} {
		t.Run(source, func(t *testing.T) {
			run := &PlaybookRun{PlaybookID: pb.ID}
			err := svc.ResolveRunCreationParams(run, pb, nil, source)

			require.NoError(t, err, "an unlocked property-based template is only a prefill and is never resolved via %s, so it must not block run creation from that source", source)
		})
	}
}

func TestResolveRunCreationParams_LockedPropertyTemplateBlocksDialogAndCommandSources(t *testing.T) {
	zoneField := PropertyField{
		PropertyField: mm_model.PropertyField{
			ID:   "fld_zone",
			Name: "Zone",
			Type: mm_model.PropertyFieldTypeText,
		},
	}
	pb := &Playbook{
		ID:                        mm_model.NewId(),
		ChannelNameTemplate:       "{Zone}",
		ChannelNameTemplateLocked: true,
	}
	svc := &PlaybookRunServiceImpl{
		propertyService: &allocPropertyServiceStub{fields: []PropertyField{zoneField}},
		licenseChecker:  &allocLicenseCheckerWithAttributes{},
	}

	for _, source := range []string{RunSourceDialog, RunSourceCommand} {
		t.Run(source, func(t *testing.T) {
			run := &PlaybookRun{PlaybookID: pb.ID}
			err := svc.ResolveRunCreationParams(run, pb, nil, source)

			require.Error(t, err, "a locked property-based template will be authoritative, and %s cannot supply the property values it needs", source)
			assert.True(t, errors.Is(err, ErrMalformedPlaybookRun))
		})
	}
}
