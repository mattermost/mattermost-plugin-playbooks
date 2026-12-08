// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestPropertyService_duplicatePropertyFieldForRun(t *testing.T) {
	s := &propertyService{}
	runID := model.NewId()
	playbookID := model.NewId()

	t.Run("text field with name and type only", func(t *testing.T) {
		playbookProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "Test Field",
			Type:       model.PropertyFieldTypeText,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   playbookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility: PropertyFieldVisibilityDefault,
			},
		}

		runProperty, err := s.copyPropertyFieldForRun(playbookProperty, runID)
		require.NoError(t, err)

		require.NotEqual(t, playbookProperty.ID, runProperty.ID)
		require.Equal(t, playbookProperty.Name, runProperty.Name)
		require.Equal(t, playbookProperty.Type, runProperty.Type)
		require.Equal(t, PropertyTargetTypeRun, runProperty.TargetType)
		require.Equal(t, runID, runProperty.TargetID)
		require.Equal(t, playbookProperty.ID, runProperty.Attrs[PropertyAttrsParentID])
	})

	t.Run("text field with name, type and sort order", func(t *testing.T) {
		sortOrder := 42.5
		playbookProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "Test Field with Sort",
			Type:       model.PropertyFieldTypeText,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   playbookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility: PropertyFieldVisibilityDefault,
				PropertyAttrsSortOrder:  sortOrder,
			},
		}

		runProperty, err := s.copyPropertyFieldForRun(playbookProperty, runID)
		require.NoError(t, err)

		require.NotEqual(t, playbookProperty.ID, runProperty.ID)
		require.Equal(t, playbookProperty.Name, runProperty.Name)
		require.Equal(t, playbookProperty.Type, runProperty.Type)
		require.Equal(t, PropertyTargetTypeRun, runProperty.TargetType)
		require.Equal(t, runID, runProperty.TargetID)
		require.Equal(t, playbookProperty.ID, runProperty.Attrs[PropertyAttrsParentID])
		require.Equal(t, sortOrder, runProperty.Attrs[PropertyAttrsSortOrder])
	})

	t.Run("select field with options and sort order", func(t *testing.T) {
		sortOrder := 10.0
		originalOptions := model.PropertyOptions[*model.PluginPropertyOption]{
			model.NewPluginPropertyOption(model.NewId(), "Option One"),
			model.NewPluginPropertyOption(model.NewId(), "Option Two"),
		}

		playbookProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "Test Select Field",
			Type:       model.PropertyFieldTypeSelect,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   playbookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility:             PropertyFieldVisibilityDefault,
				PropertyAttrsSortOrder:              sortOrder,
				model.PropertyFieldAttributeOptions: originalOptions,
			},
		}

		runProperty, err := s.copyPropertyFieldForRun(playbookProperty, runID)
		require.NoError(t, err)

		require.NotEqual(t, playbookProperty.ID, runProperty.ID)
		require.Equal(t, playbookProperty.Name, runProperty.Name)
		require.Equal(t, playbookProperty.Type, runProperty.Type)
		require.Equal(t, PropertyTargetTypeRun, runProperty.TargetType)
		require.Equal(t, runID, runProperty.TargetID)
		require.Equal(t, playbookProperty.ID, runProperty.Attrs[PropertyAttrsParentID])
		require.Equal(t, sortOrder, runProperty.Attrs[PropertyAttrsSortOrder])

		runOptions, ok := runProperty.Attrs[model.PropertyFieldAttributeOptions].(model.PropertyOptions[*model.PluginPropertyOption])
		require.True(t, ok)
		require.Len(t, runOptions, 2)

		require.Equal(t, originalOptions[0].GetName(), runOptions[0].GetName())
		require.Equal(t, originalOptions[1].GetName(), runOptions[1].GetName())

		require.NotEqual(t, originalOptions[0].GetID(), runOptions[0].GetID())
		require.NotEqual(t, originalOptions[1].GetID(), runOptions[1].GetID())
		require.NotEqual(t, runOptions[0].GetID(), runOptions[1].GetID())
		require.NotEmpty(t, runOptions[0].GetID())
		require.NotEmpty(t, runOptions[1].GetID())
	})
}

func TestPropertyService_validateSelectValue(t *testing.T) {
	s := &propertyService{}

	// Create a test property field with options
	option1 := model.NewPluginPropertyOption("opt1", "Option 1")
	option2 := model.NewPluginPropertyOption("opt2", "Option 2")

	propertyField := &model.PropertyField{
		Type: model.PropertyFieldTypeSelect,
		Attrs: model.StringInterface{
			model.PropertyFieldAttributeOptions: []*model.PluginPropertyOption{option1, option2},
		},
	}

	tests := []struct {
		name        string
		value       string
		expectError bool
	}{
		{
			name:        "valid option ID",
			value:       "opt1",
			expectError: false,
		},
		{
			name:        "another valid option ID",
			value:       "opt2",
			expectError: false,
		},
		{
			name:        "invalid option ID",
			value:       "invalid-option",
			expectError: true,
		},
		{
			name:        "empty string is allowed",
			value:       "",
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.validateSelectValue(propertyField, tt.value)
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestPropertyService_validateMultiselectValue(t *testing.T) {
	s := &propertyService{}

	// Create a test property field with options
	option1 := model.NewPluginPropertyOption("opt1", "Option 1")
	option2 := model.NewPluginPropertyOption("opt2", "Option 2")
	option3 := model.NewPluginPropertyOption("opt3", "Option 3")

	propertyField := &model.PropertyField{
		Type: model.PropertyFieldTypeMultiselect,
		Attrs: model.StringInterface{
			model.PropertyFieldAttributeOptions: []*model.PluginPropertyOption{option1, option2, option3},
		},
	}

	tests := []struct {
		name        string
		value       []string
		expectError bool
	}{
		{
			name:        "single valid option",
			value:       []string{"opt1"},
			expectError: false,
		},
		{
			name:        "multiple valid options",
			value:       []string{"opt1", "opt3"},
			expectError: false,
		},
		{
			name:        "all valid options",
			value:       []string{"opt1", "opt2", "opt3"},
			expectError: false,
		},
		{
			name:        "empty array",
			value:       []string{},
			expectError: false,
		},
		{
			name:        "invalid option ID",
			value:       []string{"invalid-option"},
			expectError: true,
		},
		{
			name:        "mix of valid and invalid options",
			value:       []string{"opt1", "invalid-option"},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.validateMultiselectValue(propertyField, tt.value)
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestPropertyService_sanitizeTextValue(t *testing.T) {
	s := &propertyService{}

	tests := []struct {
		name           string
		input          string
		expectedOutput string
	}{
		{
			name:           "trim leading and trailing spaces",
			input:          "  hello world  ",
			expectedOutput: "hello world",
		},
		{
			name:           "trim only leading spaces",
			input:          "  hello world",
			expectedOutput: "hello world",
		},
		{
			name:           "trim only trailing spaces",
			input:          "hello world  ",
			expectedOutput: "hello world",
		},
		{
			name:           "no spaces to trim",
			input:          "hello world",
			expectedOutput: "hello world",
		},
		{
			name:           "empty string remains empty",
			input:          "",
			expectedOutput: "",
		},
		{
			name:           "string with only spaces becomes empty",
			input:          "   ",
			expectedOutput: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := s.sanitizeTextValue(tt.input)
			assert.NoError(t, err)
			assert.Equal(t, tt.expectedOutput, result)
		})
	}
}

func TestPropertyService_sanitizeAndValidatePropertyValue(t *testing.T) {
	s := &propertyService{}

	// Create test property fields with options
	option1 := model.NewPluginPropertyOption("opt1", "Option 1")
	option2 := model.NewPluginPropertyOption("opt2", "Option 2")

	selectPropertyField := &model.PropertyField{
		Type: model.PropertyFieldTypeSelect,
		Attrs: model.StringInterface{
			model.PropertyFieldAttributeOptions: []*model.PluginPropertyOption{option1, option2},
		},
	}

	multiselectPropertyField := &model.PropertyField{
		Type: model.PropertyFieldTypeMultiselect,
		Attrs: model.StringInterface{
			model.PropertyFieldAttributeOptions: []*model.PluginPropertyOption{option1, option2},
		},
	}

	textPropertyField := &model.PropertyField{
		Type: model.PropertyFieldTypeText,
	}

	tests := []struct {
		name           string
		propertyField  *model.PropertyField
		input          json.RawMessage
		expectedOutput json.RawMessage
		expectError    bool
	}{
		// Text field tests
		{
			name:           "text field trims spaces",
			propertyField:  textPropertyField,
			input:          json.RawMessage(`"  hello world  "`),
			expectedOutput: json.RawMessage(`"hello world"`),
			expectError:    false,
		},
		{
			name:           "text field allows empty string",
			propertyField:  textPropertyField,
			input:          json.RawMessage(`""`),
			expectedOutput: json.RawMessage(`""`),
			expectError:    false,
		},
		{
			name:          "text field rejects non-string",
			propertyField: textPropertyField,
			input:         json.RawMessage(`123`),
			expectError:   true,
		},
		{
			name:           "text field allows null",
			propertyField:  textPropertyField,
			input:          json.RawMessage(`null`),
			expectedOutput: json.RawMessage(`null`),
			expectError:    false,
		},
		// Select field tests
		{
			name:           "select field allows valid option",
			propertyField:  selectPropertyField,
			input:          json.RawMessage(`"opt1"`),
			expectedOutput: json.RawMessage(`"opt1"`),
			expectError:    false,
		},
		{
			name:           "select field allows empty string",
			propertyField:  selectPropertyField,
			input:          json.RawMessage(`""`),
			expectedOutput: json.RawMessage(`""`),
			expectError:    false,
		},
		{
			name:          "select field rejects invalid option",
			propertyField: selectPropertyField,
			input:         json.RawMessage(`"invalid-option"`),
			expectError:   true,
		},
		{
			name:          "select field rejects non-string",
			propertyField: selectPropertyField,
			input:         json.RawMessage(`123`),
			expectError:   true,
		},
		{
			name:           "select field allows null",
			propertyField:  selectPropertyField,
			input:          json.RawMessage(`null`),
			expectedOutput: json.RawMessage(`null`),
			expectError:    false,
		},
		// Multiselect field tests
		{
			name:           "multiselect field allows valid options",
			propertyField:  multiselectPropertyField,
			input:          json.RawMessage(`["opt1", "opt2"]`),
			expectedOutput: json.RawMessage(`["opt1", "opt2"]`),
			expectError:    false,
		},
		{
			name:           "multiselect field allows empty array",
			propertyField:  multiselectPropertyField,
			input:          json.RawMessage(`[]`),
			expectedOutput: json.RawMessage(`[]`),
			expectError:    false,
		},
		{
			name:          "multiselect field rejects invalid option",
			propertyField: multiselectPropertyField,
			input:         json.RawMessage(`["invalid-option"]`),
			expectError:   true,
		},
		{
			name:          "multiselect field rejects non-array",
			propertyField: multiselectPropertyField,
			input:         json.RawMessage(`"opt1"`),
			expectError:   true,
		},
		{
			name:           "multiselect field allows null",
			propertyField:  multiselectPropertyField,
			input:          json.RawMessage(`null`),
			expectedOutput: json.RawMessage(`null`),
			expectError:    false,
		},
		// Empty value tests
		{
			name:           "text field allows empty RawMessage",
			propertyField:  textPropertyField,
			input:          json.RawMessage(``),
			expectedOutput: json.RawMessage(``),
			expectError:    false,
		},
		{
			name:           "select field allows empty RawMessage",
			propertyField:  selectPropertyField,
			input:          json.RawMessage(``),
			expectedOutput: json.RawMessage(``),
			expectError:    false,
		},
		{
			name:           "multiselect field allows empty RawMessage",
			propertyField:  multiselectPropertyField,
			input:          json.RawMessage(``),
			expectedOutput: json.RawMessage(``),
			expectError:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := s.sanitizeAndValidatePropertyValue(tt.propertyField, tt.input, true)
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, string(tt.expectedOutput), string(result))
			}
		})
	}
}

// TestSanitizePropertyValue verifies that SanitizePropertyValue (validateOptions=false) skips
// option-membership checks for every field type that has options (select, multiselect).
// This test exists to catch the class of bug where validateOptions is wired up in one branch
// of the type-switch but silently omitted in a parallel branch.
func TestSanitizePropertyValue_SkipsOptionValidation(t *testing.T) {
	s := &propertyService{}

	// An option ID that does not exist on any field — validation must not run.
	unknownSelectID := json.RawMessage(`"does-not-exist"`)
	unknownMultiselectIDs := json.RawMessage(`["does-not-exist-1","does-not-exist-2"]`)

	t.Run("select with unknown option ID passes when validateOptions=false", func(t *testing.T) {
		_, err := s.SanitizePropertyValue(model.PropertyFieldTypeSelect, unknownSelectID)
		assert.NoError(t, err)
	})

	t.Run("multiselect with unknown option IDs passes when validateOptions=false", func(t *testing.T) {
		_, err := s.SanitizePropertyValue(model.PropertyFieldTypeMultiselect, unknownMultiselectIDs)
		assert.NoError(t, err)
	})
}

func TestPropertyService_TestPropertySortOrder(t *testing.T) {
	tests := []struct {
		name          string
		propertyField *model.PropertyField
		expectedOrder int
	}{
		{
			name: "property field with sort order",
			propertyField: &model.PropertyField{
				Attrs: model.StringInterface{
					PropertyAttrsSortOrder: 42.5,
				},
			},
			expectedOrder: 42,
		},
		{
			name: "property field with zero sort order",
			propertyField: &model.PropertyField{
				Attrs: model.StringInterface{
					PropertyAttrsSortOrder: 0.0,
				},
			},
			expectedOrder: 0,
		},
		{
			name: "property field with negative sort order",
			propertyField: &model.PropertyField{
				Attrs: model.StringInterface{
					PropertyAttrsSortOrder: -10.7,
				},
			},
			expectedOrder: -10,
		},
		{
			name: "property field without sort order",
			propertyField: &model.PropertyField{
				Attrs: model.StringInterface{},
			},
			expectedOrder: 0,
		},
		{
			name: "property field with invalid sort order type",
			propertyField: &model.PropertyField{
				Attrs: model.StringInterface{
					PropertyAttrsSortOrder: "invalid",
				},
			},
			expectedOrder: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := PropertySortOrder(tt.propertyField)
			assert.Equal(t, tt.expectedOrder, result)
		})
	}
}

func TestPropertyService_TestPropertyFieldsSortingOrder(t *testing.T) {
	// Create test property fields with different sort orders
	fields := []*model.PropertyField{
		{
			ID:   "field3",
			Name: "Field 3",
			Attrs: model.StringInterface{
				PropertyAttrsSortOrder: 30.0,
			},
		},
		{
			ID:   "field1",
			Name: "Field 1",
			Attrs: model.StringInterface{
				PropertyAttrsSortOrder: 10.0,
			},
		},
		{
			ID:    "field4",
			Name:  "Field 4",
			Attrs: model.StringInterface{}, // No sort order, should default to 0
		},
		{
			ID:   "field2",
			Name: "Field 2",
			Attrs: model.StringInterface{
				PropertyAttrsSortOrder: 20.0,
			},
		},
		{
			ID:   "field5",
			Name: "Field 5",
			Attrs: model.StringInterface{
				PropertyAttrsSortOrder: -5.0,
			},
		},
	}

	// Test the sorting logic used in getAllPropertyFields
	// We'll simulate what happens in the sorting part of getAllPropertyFields
	sortedFields := make([]*model.PropertyField, len(fields))
	copy(sortedFields, fields)

	// Apply the same sorting logic as in getAllPropertyFields
	sort.Slice(sortedFields, func(i, j int) bool {
		return PropertySortOrder(sortedFields[i]) < PropertySortOrder(sortedFields[j])
	})

	// Verify the order: field5 (-5) < field4 (0) < field1 (10) < field2 (20) < field3 (30)
	expectedOrder := []string{"field5", "field4", "field1", "field2", "field3"}

	require.Len(t, sortedFields, len(expectedOrder))
	for i, expectedID := range expectedOrder {
		assert.Equal(t, expectedID, sortedFields[i].ID, "Field at position %d should be %s", i, expectedID)
	}

	// Verify the sort orders are in ascending order
	for i := 1; i < len(sortedFields); i++ {
		prevOrder := PropertySortOrder(sortedFields[i-1])
		currOrder := PropertySortOrder(sortedFields[i])
		assert.LessOrEqual(t, prevOrder, currOrder, "Sort orders should be in ascending order")
	}
}

func TestPropertyService_validatePropertyLimit(t *testing.T) {
	tests := []struct {
		name          string
		currentCount  int
		countError    error
		expectedError string
		expectError   bool
	}{
		{
			name:         "success when under limit",
			currentCount: 10,
			countError:   nil,
			expectError:  false,
		},
		{
			name:         "success when at limit minus one",
			currentCount: MaxPropertiesPerPlaybook - 1, // 19
			countError:   nil,
			expectError:  false,
		},
		{
			name:          "failure when at limit",
			currentCount:  MaxPropertiesPerPlaybook, // 20
			countError:    nil,
			expectedError: "cannot create property field: playbook already has the maximum allowed number of properties (20)",
			expectError:   true,
		},
		{
			name:          "failure when over limit",
			currentCount:  MaxPropertiesPerPlaybook + 5, // 25
			countError:    nil,
			expectedError: "cannot create property field: playbook already has the maximum allowed number of properties (20)",
			expectError:   true,
		},
		{
			name:         "success when zero properties",
			currentCount: 0,
			countError:   nil,
			expectError:  false,
		},
		{
			name:          "error when GetPropertyFieldsCount fails",
			currentCount:  0,
			countError:    assert.AnError,
			expectedError: "failed to get current property count",
			expectError:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a mock property service that overrides GetPropertyFieldsCount
			s := &mockPropertyServiceForValidation{
				currentCount: tt.currentCount,
				countError:   tt.countError,
			}

			playbookID := model.NewId()
			err := s.validatePropertyLimit(playbookID)

			if tt.expectError {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedError)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// mockPropertyServiceForValidation is a test double that implements only the methods needed for testing validatePropertyLimit
type mockPropertyServiceForValidation struct {
	currentCount int
	countError   error
}

func (m *mockPropertyServiceForValidation) GetPropertyFieldsCount(playbookID string) (int, error) {
	return m.currentCount, m.countError
}

func (m *mockPropertyServiceForValidation) validatePropertyLimit(playbookID string) error {
	currentCount, err := m.GetPropertyFieldsCount(playbookID)
	if err != nil {
		return errors.Wrap(err, "failed to get current property count")
	}

	if currentCount >= MaxPropertiesPerPlaybook {
		return errors.Errorf("cannot create property field: playbook already has the maximum allowed number of properties (%d)", MaxPropertiesPerPlaybook)
	}

	return nil
}

func TestReorderPropertyFieldsLogic(t *testing.T) {
	playbookID := model.NewId()

	createField := func(id string, name string, sortOrder float64) PropertyField {
		return PropertyField{
			PropertyField: model.PropertyField{
				ID:         id,
				Name:       name,
				Type:       model.PropertyFieldTypeText,
				TargetType: PropertyTargetTypePlaybook,
				TargetID:   playbookID,
			},
			Attrs: Attrs{
				Visibility: PropertyFieldVisibilityWhenSet,
				SortOrder:  sortOrder,
			},
		}
	}

	t.Run("move field forward (from position 1 to position 4)", func(t *testing.T) {
		field1 := createField("field1", "Field 1", 0)
		field2 := createField("field2", "Field 2", 1)
		field3 := createField("field3", "Field 3", 2)
		field4 := createField("field4", "Field 4", 3)
		field5 := createField("field5", "Field 5", 4)
		fields := []PropertyField{field1, field2, field3, field4, field5}

		result, changedIndices, err := reorderPropertyFieldsLogic(fields, "field2", 4)
		require.NoError(t, err)
		require.Len(t, result, 5)

		assert.Equal(t, "field1", result[0].ID)
		assert.Equal(t, float64(0), result[0].Attrs.SortOrder)
		assert.Equal(t, "field3", result[1].ID)
		assert.Equal(t, float64(1), result[1].Attrs.SortOrder)
		assert.Equal(t, "field4", result[2].ID)
		assert.Equal(t, float64(2), result[2].Attrs.SortOrder)
		assert.Equal(t, "field5", result[3].ID)
		assert.Equal(t, float64(3), result[3].Attrs.SortOrder)
		assert.Equal(t, "field2", result[4].ID)
		assert.Equal(t, float64(4), result[4].Attrs.SortOrder)

		assert.Equal(t, []int{1, 2, 3, 4}, changedIndices)
	})

	t.Run("move field backward (from position 3 to position 0)", func(t *testing.T) {
		field1 := createField("field1", "Field 1", 0)
		field2 := createField("field2", "Field 2", 1)
		field3 := createField("field3", "Field 3", 2)
		field4 := createField("field4", "Field 4", 3)
		fields := []PropertyField{field1, field2, field3, field4}

		result, changedIndices, err := reorderPropertyFieldsLogic(fields, "field4", 0)
		require.NoError(t, err)
		require.Len(t, result, 4)

		assert.Equal(t, "field4", result[0].ID)
		assert.Equal(t, float64(0), result[0].Attrs.SortOrder)
		assert.Equal(t, "field1", result[1].ID)
		assert.Equal(t, float64(1), result[1].Attrs.SortOrder)
		assert.Equal(t, "field2", result[2].ID)
		assert.Equal(t, float64(2), result[2].Attrs.SortOrder)
		assert.Equal(t, "field3", result[3].ID)
		assert.Equal(t, float64(3), result[3].Attrs.SortOrder)

		assert.Equal(t, []int{0, 1, 2, 3}, changedIndices)
	})

	t.Run("same source and target position returns unchanged", func(t *testing.T) {
		field1 := createField("field1", "Field 1", 0)
		field2 := createField("field2", "Field 2", 1)
		fields := []PropertyField{field1, field2}

		result, changedIndices, err := reorderPropertyFieldsLogic(fields, "field1", 0)
		require.NoError(t, err)
		require.Len(t, result, 2)

		assert.Equal(t, "field1", result[0].ID)
		assert.Equal(t, "field2", result[1].ID)
		assert.Empty(t, changedIndices)
	})

	t.Run("error when field not found", func(t *testing.T) {
		field1 := createField("field1", "Field 1", 0)
		fields := []PropertyField{field1}

		_, _, err := reorderPropertyFieldsLogic(fields, "nonexistent", 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "field not found")
	})

	t.Run("error when target position out of bounds (negative)", func(t *testing.T) {
		field1 := createField("field1", "Field 1", 0)
		fields := []PropertyField{field1}

		_, _, err := reorderPropertyFieldsLogic(fields, "field1", -1)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "target position out of bounds")
	})

	t.Run("error when target position out of bounds (too large)", func(t *testing.T) {
		field1 := createField("field1", "Field 1", 0)
		fields := []PropertyField{field1}

		_, _, err := reorderPropertyFieldsLogic(fields, "field1", 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "target position out of bounds")
	})
}

func TestPropertyService_copyPropertyFieldForPlaybook(t *testing.T) {
	s := &propertyService{}
	sourcePlaybookID := model.NewId()
	targetPlaybookID := model.NewId()

	t.Run("text field copied to new playbook", func(t *testing.T) {
		sourceProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "Test Field",
			Type:       model.PropertyFieldTypeText,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   sourcePlaybookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility: PropertyFieldVisibilityDefault,
			},
		}

		targetProperty, err := s.copyPropertyFieldForPlaybook(sourceProperty, targetPlaybookID)
		require.NoError(t, err)

		require.Empty(t, targetProperty.ID)
		require.Equal(t, sourceProperty.Name, targetProperty.Name)
		require.Equal(t, sourceProperty.Type, targetProperty.Type)
		require.Equal(t, PropertyTargetTypePlaybook, targetProperty.TargetType)
		require.Equal(t, targetPlaybookID, targetProperty.TargetID)
		require.Empty(t, targetProperty.Attrs[PropertyAttrsParentID])
	})

	t.Run("select field with options copied to new playbook", func(t *testing.T) {
		option1 := model.NewPluginPropertyOption("opt1", "High")
		option2 := model.NewPluginPropertyOption("opt2", "Low")
		originalOptions := []*model.PluginPropertyOption{option1, option2}

		sourceProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "Priority",
			Type:       model.PropertyFieldTypeSelect,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   sourcePlaybookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility:             PropertyFieldVisibilityDefault,
				model.PropertyFieldAttributeOptions: originalOptions,
			},
		}

		targetProperty, err := s.copyPropertyFieldForPlaybook(sourceProperty, targetPlaybookID)
		require.NoError(t, err)

		require.Empty(t, targetProperty.ID)
		require.Equal(t, sourceProperty.Name, targetProperty.Name)
		require.Equal(t, PropertyTargetTypePlaybook, targetProperty.TargetType)
		require.Equal(t, targetPlaybookID, targetProperty.TargetID)

		targetOptions, ok := targetProperty.Attrs[model.PropertyFieldAttributeOptions].(model.PropertyOptions[*model.PluginPropertyOption])
		require.True(t, ok)
		require.Len(t, targetOptions, 2)

		require.NotEqual(t, option1.GetID(), targetOptions[0].GetID())
		require.NotEqual(t, option2.GetID(), targetOptions[1].GetID())
		require.NotEmpty(t, targetOptions[0].GetID())
		require.NotEmpty(t, targetOptions[1].GetID())
		require.Equal(t, "High", targetOptions[0].GetName())
		require.Equal(t, "Low", targetOptions[1].GetName())
	})

	t.Run("multiselect field with options copied to new playbook", func(t *testing.T) {
		option1 := model.NewPluginPropertyOption("opt1", "Bug")
		option2 := model.NewPluginPropertyOption("opt2", "Feature")
		option3 := model.NewPluginPropertyOption("opt3", "Improvement")
		originalOptions := []*model.PluginPropertyOption{option1, option2, option3}

		sourceProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "Tags",
			Type:       model.PropertyFieldTypeMultiselect,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   sourcePlaybookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility:             PropertyFieldVisibilityDefault,
				model.PropertyFieldAttributeOptions: originalOptions,
			},
		}

		targetProperty, err := s.copyPropertyFieldForPlaybook(sourceProperty, targetPlaybookID)
		require.NoError(t, err)

		require.Empty(t, targetProperty.ID)
		require.Equal(t, sourceProperty.Name, targetProperty.Name)
		require.Equal(t, PropertyTargetTypePlaybook, targetProperty.TargetType)
		require.Equal(t, targetPlaybookID, targetProperty.TargetID)

		targetOptions, ok := targetProperty.Attrs[model.PropertyFieldAttributeOptions].(model.PropertyOptions[*model.PluginPropertyOption])
		require.True(t, ok)
		require.Len(t, targetOptions, 3)

		require.NotEqual(t, option1.GetID(), targetOptions[0].GetID())
		require.NotEqual(t, option2.GetID(), targetOptions[1].GetID())
		require.NotEqual(t, option3.GetID(), targetOptions[2].GetID())
		require.NotEmpty(t, targetOptions[0].GetID())
		require.NotEmpty(t, targetOptions[1].GetID())
		require.NotEmpty(t, targetOptions[2].GetID())
		require.Equal(t, "Bug", targetOptions[0].GetName())
		require.Equal(t, "Feature", targetOptions[1].GetName())
		require.Equal(t, "Improvement", targetOptions[2].GetName())
	})

	t.Run("field created before its name was reserved is still copied", func(t *testing.T) {
		sourceProperty := &model.PropertyField{
			ID:         model.NewId(),
			Name:       "RUN_DATE",
			Type:       model.PropertyFieldTypeText,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   sourcePlaybookID,
			Attrs: model.StringInterface{
				PropertyAttrsVisibility: PropertyFieldVisibilityDefault,
			},
		}

		targetProperty, err := s.copyPropertyFieldForPlaybook(sourceProperty, targetPlaybookID)
		require.NoError(t, err)
		require.Equal(t, "RUN_DATE", targetProperty.Name)
		require.Equal(t, targetPlaybookID, targetProperty.TargetID)
	})
}

func TestPropertyService_copyPropertyFieldForRun_GrandfatheredReservedName(t *testing.T) {
	s := &propertyService{groupID: "group-id"}
	playbookProperty := &model.PropertyField{
		ID:         model.NewId(),
		Name:       "Run_Date",
		Type:       model.PropertyFieldTypeText,
		TargetType: PropertyTargetTypePlaybook,
		TargetID:   model.NewId(),
		Attrs: model.StringInterface{
			PropertyAttrsVisibility: PropertyFieldVisibilityDefault,
		},
	}
	runID := model.NewId()

	runProperty, err := s.copyPropertyFieldForRun(playbookProperty, runID)
	require.NoError(t, err)
	require.Equal(t, "Run_Date", runProperty.Name)
	require.Equal(t, PropertyTargetTypeRun, runProperty.TargetType)
	require.Equal(t, runID, runProperty.TargetID)
	require.Equal(t, playbookProperty.ID, runProperty.Attrs[PropertyAttrsParentID])
}

func TestPropertyService_UpdatePropertyField_ReservedNames(t *testing.T) {
	const groupID = "group-id"
	playbookID := model.NewId()

	newService := func(t *testing.T, existing *model.PropertyField) (*propertyService, *plugintest.API) {
		t.Helper()
		mockAPI := &plugintest.API{}
		mockAPI.On("GetPropertyField", groupID, existing.ID).Return(existing, nil)
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		return &propertyService{api: pluginapi.NewClient(mockAPI, nil), groupID: groupID}, mockAPI
	}
	existingField := func(name string) *model.PropertyField {
		return &model.PropertyField{
			ID:         model.NewId(),
			GroupID:    groupID,
			Name:       name,
			Type:       model.PropertyFieldTypeText,
			TargetType: PropertyTargetTypePlaybook,
			TargetID:   playbookID,
			Attrs:      model.StringInterface{PropertyAttrsVisibility: PropertyFieldVisibilityDefault},
		}
	}
	update := func(id, name string) PropertyField {
		return PropertyField{
			PropertyField: model.PropertyField{ID: id, Name: name, Type: model.PropertyFieldTypeText},
			Attrs:         Attrs{Visibility: PropertyFieldVisibilityDefault},
		}
	}

	t.Run("renaming a field to a reserved name is rejected", func(t *testing.T) {
		existing := existingField("Zone")
		s, mockAPI := newService(t, existing)

		_, err := s.UpdatePropertyField(playbookID, update(existing.ID, "run_date"))
		require.ErrorIs(t, err, ErrReservedPropertyFieldName)
		mockAPI.AssertNotCalled(t, "UpdatePropertyField", mock.Anything, mock.Anything)
	})

	t.Run("a field that already has a reserved name can still be edited", func(t *testing.T) {
		existing := existingField("RUN_DATE")
		s, mockAPI := newService(t, existing)
		mockAPI.On("UpdatePropertyField", groupID, mock.AnythingOfType("*model.PropertyField")).
			Return(func(_ string, f *model.PropertyField) (*model.PropertyField, error) { return f, nil })

		updated, err := s.UpdatePropertyField(playbookID, update(existing.ID, "Run_Date"))
		require.NoError(t, err)
		require.Equal(t, "Run_Date", updated.Name)
	})
}

func TestPropertyService_CreateAndImportPropertyField_ReservedNames(t *testing.T) {
	const groupID = "group-id"
	playbookID := model.NewId()
	field := PropertyField{
		PropertyField: model.PropertyField{Name: "RUN_DATE", Type: model.PropertyFieldTypeText},
		Attrs:         Attrs{Visibility: PropertyFieldVisibilityDefault},
	}

	t.Run("creating a field with a reserved name is rejected", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		s := &propertyService{api: pluginapi.NewClient(mockAPI, nil), groupID: groupID}

		_, err := s.CreatePropertyField(playbookID, field)
		require.ErrorIs(t, err, ErrReservedPropertyFieldName)
		mockAPI.AssertNotCalled(t, "CreatePropertyField", mock.Anything)
	})

	t.Run("importing a field with a reserved name keeps it", func(t *testing.T) {
		mockAPI := &plugintest.API{}
		mockAPI.On("CountPropertyFieldsForTarget", groupID, PropertyTargetTypePlaybook, playbookID, false).Return(int64(0), nil)
		mockAPI.On("CreatePropertyField", mock.AnythingOfType("*model.PropertyField")).
			Return(func(f *model.PropertyField) (*model.PropertyField, error) { return f, nil })
		t.Cleanup(func() { mockAPI.AssertExpectations(t) })
		s := &propertyService{api: pluginapi.NewClient(mockAPI, nil), groupID: groupID}

		imported, err := s.ImportPropertyField(playbookID, field)
		require.NoError(t, err)
		require.Equal(t, "RUN_DATE", imported.Name)
	})
}

func TestValidateReservedFieldName(t *testing.T) {
	t.Run("rejects OWNER (uppercase)", func(t *testing.T) {
		err := validateReservedFieldName("OWNER")
		assert.Error(t, err)
		assert.ErrorIs(t, err, ErrReservedPropertyFieldName)
	})

	t.Run("rejects owner (lowercase)", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("owner"))
	})

	t.Run("rejects Owner (mixed case)", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("Owner"))
	})

	t.Run("rejects CREATOR", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("CREATOR"))
	})

	t.Run("rejects creator (lowercase)", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("creator"))
	})

	t.Run("rejects SEQ", func(t *testing.T) {
		// SEQ is the sequential-run-number system token; reserving its name as a property
		// field prevents a user-defined "SEQ" property from shadowing the template's
		// system token in ChannelNameTemplate / ReminderMessageTemplate.
		assert.Error(t, validateReservedFieldName("SEQ"))
		assert.ErrorIs(t, validateReservedFieldName("SEQ"), ErrReservedPropertyFieldName)
	})

	t.Run("rejects seq (case-insensitive)", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("seq"))
		assert.Error(t, validateReservedFieldName("Seq"))
	})

	t.Run("rejects PROPERTY_USER", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("PROPERTY_USER"))
	})

	t.Run("rejects property_user (lowercase)", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("property_user"))
	})

	t.Run("rejects RUN_DATE (case-insensitive)", func(t *testing.T) {
		assert.ErrorIs(t, validateReservedFieldName("RUN_DATE"), ErrReservedPropertyFieldName)
		assert.ErrorIs(t, validateReservedFieldName("run_date"), ErrReservedPropertyFieldName)
	})

	t.Run("rejects name with surrounding whitespace", func(t *testing.T) {
		assert.Error(t, validateReservedFieldName("  owner  "))
	})

	t.Run("accepts name that contains but does not equal a reserved word", func(t *testing.T) {
		assert.NoError(t, validateReservedFieldName("owner_backup"))
		assert.NoError(t, validateReservedFieldName("my_creator"))
		assert.NoError(t, validateReservedFieldName("run_owner"))
	})

	t.Run("accepts empty string", func(t *testing.T) {
		assert.NoError(t, validateReservedFieldName(""))
	})

	t.Run("accepts arbitrary name", func(t *testing.T) {
		assert.NoError(t, validateReservedFieldName("Manager"))
	})
}

func TestPropertyService_GetRunIDsWithValuesUpdatedSince(t *testing.T) {
	const groupID = "group-1"

	newValue := func(runID string, updateAt int64) *model.PropertyValue {
		return &model.PropertyValue{
			ID:         model.NewId(),
			TargetType: PropertyTargetTypeRun,
			TargetID:   runID,
			CreateAt:   updateAt - 1000,
			UpdateAt:   updateAt,
		}
	}

	newService := func(api *plugintest.API) *propertyService {
		return &propertyService{
			api:     pluginapi.NewClient(api, &plugintest.Driver{}),
			groupID: groupID,
		}
	}

	t.Run("single short page returns distinct run IDs in first-seen order", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)

		values := []*model.PropertyValue{
			newValue("run-b", 1001), newValue("run-a", 1002), newValue("run-b", 1003),
		}
		api.On("SearchPropertyValues", groupID, model.PropertyValueSearchOpts{
			GroupID:       groupID,
			TargetType:    PropertyTargetTypeRun,
			SinceUpdateAt: 1000,
			PerPage:       200,
		}).Return(values, nil).Once()

		ids, err := newService(api).GetRunIDsWithValuesUpdatedSince(1000, 5000)
		require.NoError(t, err)
		require.Equal(t, []string{"run-b", "run-a"}, ids)
	})

	t.Run("no values returns an empty slice", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("SearchPropertyValues", groupID, mock.Anything).Return([]*model.PropertyValue{}, nil).Once()

		ids, err := newService(api).GetRunIDsWithValuesUpdatedSince(1000, 5000)
		require.NoError(t, err)
		require.NotNil(t, ids)
		require.Empty(t, ids)
	})

	t.Run("full page is followed using the update cursor", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)

		first := make([]*model.PropertyValue, 200)
		for i := range first {
			first[i] = newValue(fmt.Sprintf("run-%d", i%150), int64(2000+i))
		}
		last := first[len(first)-1]
		second := []*model.PropertyValue{newValue("run-extra", 3000), newValue("run-0", 3001)}

		api.On("SearchPropertyValues", groupID, model.PropertyValueSearchOpts{
			GroupID:       groupID,
			TargetType:    PropertyTargetTypeRun,
			SinceUpdateAt: 1000,
			PerPage:       200,
		}).Return(first, nil).Once()
		api.On("SearchPropertyValues", groupID, model.PropertyValueSearchOpts{
			GroupID:       groupID,
			TargetType:    PropertyTargetTypeRun,
			SinceUpdateAt: 1000,
			PerPage:       200,
			Cursor:        model.PropertyValueSearchCursor{PropertyValueID: last.ID, UpdateAt: last.UpdateAt},
		}).Return(second, nil).Once()

		ids, err := newService(api).GetRunIDsWithValuesUpdatedSince(1000, 5000)
		require.NoError(t, err)
		require.Len(t, ids, 151)
		require.Equal(t, "run-0", ids[0])
		require.Equal(t, "run-extra", ids[150])
	})

	t.Run("stops after maxValues values have been read", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)

		page := make([]*model.PropertyValue, 200)
		for i := range page {
			page[i] = newValue(model.NewId(), int64(2000+i))
		}
		api.On("SearchPropertyValues", groupID, mock.Anything).Return(page, nil).Twice()

		ids, err := newService(api).GetRunIDsWithValuesUpdatedSince(1000, 400)
		require.NoError(t, err)
		require.Len(t, ids, 200)
	})

	t.Run("search error is returned", func(t *testing.T) {
		api := &plugintest.API{}
		defer api.AssertExpectations(t)
		api.On("SearchPropertyValues", groupID, mock.Anything).Return(nil, errors.New("boom")).Once()

		ids, err := newService(api).GetRunIDsWithValuesUpdatedSince(1000, 5000)
		require.Error(t, err)
		require.Nil(t, ids)
	})
}
