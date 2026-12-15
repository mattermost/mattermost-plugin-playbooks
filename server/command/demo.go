// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package command

import (
	"fmt"
	"time"

	"github.com/pkg/errors"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

// Item IDs are placeholders that EnsureChecklistItemIDs replaces; the metrics below refer to them.
func demoPlaybook(teamID, userID string) app.Playbook {
	item := func(id, title string) app.ChecklistItem {
		return app.ChecklistItem{ID: id, Title: title}
	}
	taskDone := func(itemID string) app.TimingPoint {
		return app.TimingPoint{Type: app.TimingPointTaskFinished, ItemID: itemID}
	}
	runStarted := app.TimingPoint{Type: app.TimingPointRunStarted}

	return app.Playbook{
		Title:                       "Demo: suspicious logins",
		Description:                 "Demo playbook for task statuses, added timeline events, the integrity check and the timing report.",
		TeamID:                      teamID,
		Public:                      true,
		CreatePublicPlaybookRun:     true,
		StatusUpdateEnabled:         true,
		ReminderTimerDefaultSeconds: 15 * 60,
		Members:                     []app.PlaybookMember{{UserID: userID, Roles: []string{app.PlaybookRoleMember, app.PlaybookRoleAdmin}}},
		Checklists: []app.Checklist{
			{Title: "Triage", Items: []app.ChecklistItem{
				item("ack", "Acknowledge the alert"),
				item("assess", "Assess severity"),
				item("page", "Page the on-call lead"),
			}},
			{Title: "Mitigate", Items: []app.ChecklistItem{
				item("rollback", "Roll back the last deploy"),
				item("block", "Block the attacker IP"),
				item("rotate", "Rotate exposed credentials"),
			}},
			{Title: "Wrap up", Items: []app.ChecklistItem{
				item("notify", "Notify customers"),
				item("retro", "Write the retrospective"),
			}},
		},
		TimingMetrics: []app.TimingMetric{
			{Name: "Time to acknowledge", IndustryName: "MTTA", TargetMillis: (15 * time.Minute).Milliseconds(), Start: runStarted, End: taskDone("ack")},
			{Name: "Time to contain", IndustryName: "MTTC", TargetMillis: time.Hour.Milliseconds(), Start: runStarted, End: taskDone("block")},
			{Name: "Time to resolve", IndustryName: "MTTR", TargetMillis: (4 * time.Hour).Milliseconds(), Start: runStarted, End: taskDone("retro")},
		},
	}
}

type demoTask struct{ checklist, item int }

var (
	demoAck      = demoTask{0, 0}
	demoAssess   = demoTask{0, 1}
	demoPage     = demoTask{0, 2}
	demoRollback = demoTask{1, 0}
	demoBlock    = demoTask{1, 1}
	demoRetro    = demoTask{2, 1}
)

type demoPastRun struct {
	name     string
	age      time.Duration
	done     []demoTask
	reopened bool
}

// Past runs give the timing report hits, misses, a reopened task and one run that never resolved.
var demoPastRuns = []demoPastRun{
	{name: "Phishing wave", age: 12 * time.Minute, done: []demoTask{demoAck, demoBlock, demoRetro}},
	{name: "Leaked API key", age: 40 * time.Minute, done: []demoTask{demoAck, demoBlock, demoRetro}},
	{name: "Credential stuffing", age: 2 * time.Hour, done: []demoTask{demoAck, demoBlock, demoRetro}, reopened: true},
	{name: "Rogue OAuth app", age: 5 * time.Hour, done: []demoTask{demoAck, demoBlock}},
	{name: "VPN brute force", age: 26 * time.Hour, done: []demoTask{demoAck, demoBlock, demoRetro}},
}

func (r *Runner) actionTestDemo() {
	userID := r.args.UserId

	playbook := demoPlaybook(r.args.TeamId, userID)
	app.RebindTimingMetrics(playbook.TimingMetrics, app.EnsureChecklistItemIDs(playbook.Checklists))
	if err := app.ValidateTimingMetrics(playbook.TimingMetrics, playbook.Checklists, app.TimingPhaseIDs(&playbook), nil); err != nil {
		r.warnUserAndLogErrorf("invalid demo playbook: %v", err)
		return
	}
	playbookID, err := r.playbookService.Create(playbook, userID)
	if err != nil {
		r.warnUserAndLogErrorf("unable to create demo playbook: %v", err)
		return
	}
	playbook, err = r.playbookService.Get(playbookID)
	if err != nil {
		r.warnUserAndLogErrorf("unable to load demo playbook: %v", err)
		return
	}

	for _, past := range demoPastRuns {
		if err = r.createDemoPastRun(&playbook, past); err != nil {
			r.warnUserAndLogErrorf("unable to create demo run %q: %v", past.name, err)
			return
		}
	}

	liveRun, err := r.createDemoLiveRun(&playbook)
	if err != nil {
		r.warnUserAndLogErrorf("unable to create the live demo run: %v", err)
		return
	}

	r.postCommandResponse(fmt.Sprintf("Demo data created.\n- Live run: [%s](/playbooks/runs/%s)\n- Playbook: [%s](/playbooks/playbooks/%s)\n- [Timing report](/playbooks/timing-report)\n- [Runs page](/playbooks/runs), with the live run under Needs attention",
		liveRun.Name, liveRun.ID, playbook.Title, playbook.ID))
}

func (r *Runner) startDemoRun(playbook *app.Playbook, name string, age time.Duration) (*app.PlaybookRun, error) {
	run := &app.PlaybookRun{
		Name:           name,
		OwnerUserID:    r.args.UserId,
		ReporterUserID: r.args.UserId,
		TeamID:         r.args.TeamId,
		PlaybookID:     playbook.ID,
		Checklists:     playbook.Checklists,
		Type:           app.RunTypePlaybook,
	}
	if err := r.playbookRunService.ResolveRunCreationParams(run, playbook, nil, app.RunSourceCommand); err != nil {
		return nil, err
	}
	created, err := r.playbookRunService.CreatePlaybookRun(run, playbook, r.args.UserId, true, app.RunSourceCommand, nil)
	if err != nil {
		return nil, err
	}
	if err = r.playbookRunService.ChangeCreationDate(created.ID, time.Now().Add(-age)); err != nil {
		return nil, err
	}
	return created, nil
}

func (r *Runner) setDemoTaskState(runID string, task demoTask, state string, opts ...app.ModifyCheckedStateOptions) error {
	return r.playbookRunService.ModifyCheckedState(runID, r.args.UserId, state, task.checklist, task.item, opts...)
}

func (r *Runner) createDemoPastRun(playbook *app.Playbook, past demoPastRun) error {
	run, err := r.startDemoRun(playbook, "Demo: "+past.name, past.age)
	if err != nil {
		return err
	}
	for _, task := range past.done {
		if err = r.setDemoTaskState(run.ID, task, app.ChecklistItemStateClosed); err != nil {
			return err
		}
	}
	if past.reopened {
		if err = r.setDemoTaskState(run.ID, demoAck, app.ChecklistItemStateOpen); err != nil {
			return err
		}
		if err = r.setDemoTaskState(run.ID, demoAck, app.ChecklistItemStateClosed); err != nil {
			return err
		}
	}
	return r.playbookRunService.FinishPlaybookRun(run.ID, r.args.UserId)
}

func (r *Runner) createDemoLiveRun(playbook *app.Playbook) (*app.PlaybookRun, error) {
	run, err := r.startDemoRun(playbook, "Demo: suspicious logins (live)", 3*time.Hour)
	if err != nil {
		return nil, err
	}

	steps := []struct {
		task  demoTask
		state string
		opts  []app.ModifyCheckedStateOptions
	}{
		{demoAck, app.ChecklistItemStateClosed, nil},
		{demoAssess, app.ChecklistItemStateClosed, nil},
		{demoRollback, app.ChecklistItemStateInProgress, nil},
		{demoBlock, app.ChecklistItemStateBlocked, []app.ModifyCheckedStateOptions{{BlockedReason: "Waiting on the network team"}}},
		{demoPage, app.ChecklistItemStateSkipped, nil},
	}
	for _, step := range steps {
		if err = r.setDemoTaskState(run.ID, step.task, step.state, step.opts...); err != nil {
			return nil, errors.Wrapf(err, "setting task %d/%d to %q", step.task.checklist, step.task.item, step.state)
		}
	}

	eventAt := time.Now().Add(-4 * time.Hour).UnixMilli()
	if _, err = r.playbookRunService.AddManualTimelineEvent(run.ID, r.args.UserId, eventAt, "Security vendor reported leaked staff credentials", "Reported by email before the run started."); err != nil {
		return nil, err
	}

	return run, nil
}
