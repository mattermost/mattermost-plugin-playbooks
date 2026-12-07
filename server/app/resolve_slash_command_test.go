// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveSlashCommandForRun(t *testing.T) {
	zone := selectField("zone-id", "Zone", model.NewPluginPropertyOption("opt-east", "us-east"))
	ticket := textField("ticket-id", "Ticket")

	newRun := func() *PlaybookRun {
		return &PlaybookRun{
			SequentialID:   "INC-00042",
			PropertyFields: []PropertyField{zone, ticket},
			PropertyValues: []PropertyValue{
				{FieldID: "zone-id", Value: mustJSON("opt-east")},
				{FieldID: "ticket-id", Value: mustJSON("T-1$x")},
			},
		}
	}

	t.Run("resolves system tokens and property fields case-insensitively", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/deploy {SEQ} --zone={ zone } --ticket={Ticket}", newRun())
		require.Empty(t, undefinedVar)
		assert.Equal(t, "/deploy INC-00042 --zone=us-east --ticket=T-1$x", cmd)
	})

	t.Run("resolves OWNER and CREATOR to display names", func(t *testing.T) {
		user := &model.User{Id: "u1", Username: "jsmith", FirstName: "John", LastName: "Smith"}
		svc := newResolveUserTestService(t, user, model.NewPointer(true))
		run := newRun()
		run.OwnerUserID = "u1"
		run.ReporterUserID = "u1"
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/page {OWNER} {CREATOR}", run)
		require.Empty(t, undefinedVar)
		assert.Equal(t, "/page John Smith John Smith", cmd)
	})

	t.Run("leaves unknown tokens and literal braces untouched", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		cmd, undefinedVar := svc.resolveSlashCommandForRun(`/webhook {Unknown} {"a": 1}`, newRun())
		require.Empty(t, undefinedVar)
		assert.Equal(t, `/webhook {Unknown} {"a": 1}`, cmd)
	})

	t.Run("leaves tokens for fields without a value untouched", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := newRun()
		run.PropertyValues = nil
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/deploy {Zone}", run)
		require.Empty(t, undefinedVar)
		assert.Equal(t, "/deploy {Zone}", cmd)
	})

	t.Run("still substitutes summary $VARIABLES alongside tokens", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := newRun()
		run.Summary = "$env=prod"
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/deploy $env {Zone}", run)
		require.Empty(t, undefinedVar)
		assert.Equal(t, "/deploy prod us-east", cmd)
	})

	t.Run("does not treat $ inside property values as summary variables", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/ticket {Ticket}", newRun())
		require.Empty(t, undefinedVar)
		assert.Equal(t, "/ticket T-1$x", cmd)
	})

	t.Run("reports undefined $VARIABLES", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/deploy $missing {SEQ}", newRun())
		assert.Equal(t, "$missing", undefinedVar)
		assert.Empty(t, cmd)
	})

	t.Run("strips SEQ for runs without a sequential ID", func(t *testing.T) {
		svc := &PlaybookRunServiceImpl{}
		run := newRun()
		run.SequentialID = ""
		cmd, undefinedVar := svc.resolveSlashCommandForRun("/echo {SEQ}", run)
		require.Empty(t, undefinedVar)
		assert.Equal(t, "/echo", cmd)
	})
}
