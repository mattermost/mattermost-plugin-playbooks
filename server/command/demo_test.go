// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package command

import (
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

func TestDemoPlaybookTimingMetricsAreValid(t *testing.T) {
	playbook := demoPlaybook(model.NewId(), model.NewId())
	app.RebindTimingMetrics(playbook.TimingMetrics, app.EnsureChecklistItemIDs(playbook.Checklists))

	require.NoError(t, app.ValidateTimingMetrics(playbook.TimingMetrics, playbook.Checklists, app.TimingPhaseIDs(&playbook), nil))

	itemIDs := map[string]bool{}
	for _, checklist := range playbook.Checklists {
		for _, item := range checklist.Items {
			itemIDs[item.ID] = true
		}
	}
	for _, metric := range playbook.TimingMetrics {
		if metric.End.ItemID != "" {
			require.True(t, itemIDs[metric.End.ItemID], metric.Name)
		}
	}

	for _, past := range demoPastRuns {
		for _, task := range past.done {
			require.Less(t, task.checklist, len(playbook.Checklists))
			require.Less(t, task.item, len(playbook.Checklists[task.checklist].Items))
		}
	}
}
