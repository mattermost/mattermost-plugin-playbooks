// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	stripmd "github.com/writeas/go-strip-markdown"
)

// The timeline is the record of a run's phases. A phase's start and end are read from its phase
// events, which are written once, at the time the change really happened, by recordPhaseEvents.
// Phase status, counts and the current phase are still computed from the tasks.

// CurrentPhaseChangedDetails is the JSON payload of a current_phase_changed timeline event: a
// person moving the run's current phase.
type CurrentPhaseChangedDetails struct {
	FromChecklistID string `json:"from_checklist_id"`
	FromTitle       string `json:"from_title"`
	ToChecklistID   string `json:"to_checklist_id"`
	ToTitle         string `json:"to_title"`
}

// isPhaseEvent reports whether an event type is one of the phase events of the run's timeline.
func isPhaseEvent(eventType timelineEventType) bool {
	switch eventType {
	case PhaseStarted, PhaseDone, PhaseReopened, CurrentPhaseChanged:
		return true
	default:
		return false
	}
}

type phaseLedgerEntry struct {
	startedAt int64

	// doneAt is when the phase was done, 0 while it is going. A later start or reopening clears it.
	doneAt int64
}

// phaseLedger is what the timeline says about each phase.
type phaseLedger struct {
	entries map[string]phaseLedgerEntry
}

// phaseEventRank orders events that happened at the same moment: a phase starts, then is done,
// then is reopened.
func phaseEventRank(eventType timelineEventType) int {
	switch eventType {
	case PhaseStarted:
		return 0
	case PhaseDone:
		return 1
	default:
		return 2
	}
}

// ledgerFromEvents reads the phases' history from the run's timeline events. Events a person
// deleted do not count, although phase events cannot be deleted.
func ledgerFromEvents(events []TimelineEvent) phaseLedger {
	var phaseEvents []TimelineEvent
	for _, event := range events {
		if event.DeleteAt == 0 && (event.EventType == PhaseStarted || event.EventType == PhaseDone || event.EventType == PhaseReopened) {
			phaseEvents = append(phaseEvents, event)
		}
	}
	sort.SliceStable(phaseEvents, func(i, j int) bool {
		if phaseEvents[i].EventAt != phaseEvents[j].EventAt {
			return phaseEvents[i].EventAt < phaseEvents[j].EventAt
		}
		return phaseEventRank(phaseEvents[i].EventType) < phaseEventRank(phaseEvents[j].EventType)
	})

	ledger := phaseLedger{entries: make(map[string]phaseLedgerEntry)}
	for _, event := range phaseEvents {
		var details PhaseEventDetails
		if err := json.Unmarshal([]byte(event.Details), &details); err != nil || details.ChecklistID == "" {
			continue
		}

		entry, known := ledger.entries[details.ChecklistID]
		if !known {
			entry.startedAt = event.EventAt
		}
		switch event.EventType {
		case PhaseDone:
			entry.doneAt = event.EventAt
		default:
			entry.doneAt = 0
		}
		ledger.entries[details.ChecklistID] = entry
	}
	return ledger
}

// phaseMove is a phase starting for a reason other than its tasks.
type phaseMove struct {
	checklistID string
	at          int64
}

// firstChecklistWithTasks is the first list a run can be in: an empty list has nothing to do, so the
// run starts in the first one with a visible task.
func firstChecklistWithTasks(checklists []Checklist) string {
	for _, checklist := range checklists {
		for _, item := range checklist.Items {
			if item.ConditionAction != ConditionActionHidden {
				return checklist.ID
			}
		}
	}
	return ""
}

// phaseMoves are the starts the tasks do not tell: the run starting in its first phase, and every
// phase the timeline says started. A phase the run reached stays started when work in the phase
// before it is reopened, so what the timeline recorded is not undone by the tasks.
func phaseMoves(run *PlaybookRun, ledger phaseLedger, now int64) []phaseMove {
	var moves []phaseMove
	if initial, ok := initialPhaseMove(run, ledger, now); ok {
		moves = append(moves, initial)
	}
	for checklistID, entry := range ledger.entries {
		moves = append(moves, phaseMove{checklistID: checklistID, at: entry.startedAt})
	}
	sort.SliceStable(moves, func(i, j int) bool {
		if moves[i].at != moves[j].at {
			return moves[i].at < moves[j].at
		}
		return moves[i].checklistID < moves[j].checklistID
	})
	return moves
}

// initialPhaseMove starts the run in its first list with tasks when it was created, unless the
// timeline already recorded where the run started. Once it did, the first list only starts, now,
// when every list the timeline recorded was deleted, so it does not inherit the deleted one's start.
func initialPhaseMove(run *PlaybookRun, ledger phaseLedger, now int64) (phaseMove, bool) {
	first := firstChecklistWithTasks(run.Checklists)
	if first == "" || run.CreateAt <= 0 {
		return phaseMove{}, false
	}
	startRecorded := false
	for _, entry := range ledger.entries {
		startRecorded = startRecorded || entry.startedAt <= run.CreateAt
	}
	if !startRecorded {
		return phaseMove{checklistID: first, at: run.CreateAt}, true
	}
	if slices.ContainsFunc(run.Checklists, func(checklist Checklist) bool { _, recorded := ledger.entries[checklist.ID]; return recorded }) {
		return phaseMove{}, false
	}
	return phaseMove{checklistID: first, at: now}, true
}

// applyPhaseMoves lets those starts set when a phase started: the earliest of its first task
// activity and its first move. A phase a person started is started even if nothing was done in
// it. Where the run goes next never stops a phase: only finishing it does.
func applyPhaseMoves(phases []RunPhase, moves []phaseMove) {
	for i := range phases {
		if phases[i].Status == PhaseStatusSkipped {
			continue
		}
		for _, move := range moves {
			if move.checklistID == phases[i].ChecklistID {
				phases[i].StartedAt = earliest(phases[i].StartedAt, move.at)
				if phases[i].Status == PhaseStatusNotStarted {
					phases[i].Status = PhaseStatusStarted
				}
			}
		}
	}
}

// applyLedger reads each phase's start and end from the timeline, where it has been recorded and
// still agrees with the tasks about whether the phase is done. Otherwise the computed times stand,
// and a skipped phase never has a time.
func applyLedger(phases []RunPhase, ledger phaseLedger) {
	for i := range phases {
		entry, ok := ledger.entries[phases[i].ChecklistID]
		if !ok || phases[i].Status == PhaseStatusSkipped || (phases[i].Status == PhaseStatusDone) != (entry.doneAt > 0) {
			continue
		}
		phases[i].StartedAt = entry.startedAt
		phases[i].EndedAt = entry.doneAt
	}
}

type plannedPhaseEvent struct {
	eventType   timelineEventType
	checklistID string
	title       string
	at          int64
}

// planPhaseEvents lists the phase events the timeline is missing, with the times the changes
// happened. Nothing is planned for a phase whose timeline already agrees with its tasks.
func planPhaseEvents(phases []RunPhase, ledger phaseLedger, now int64) []plannedPhaseEvent {
	var planned []plannedPhaseEvent
	add := func(eventType timelineEventType, phase RunPhase, at int64) {
		planned = append(planned, plannedPhaseEvent{eventType: eventType, checklistID: phase.ChecklistID, title: phase.Title, at: at})
	}

	for _, phase := range phases {
		done := phase.Status == PhaseStatusDone
		active := (phase.Status == PhaseStatusStarted || phase.Status == PhaseStatusBlocked) && phase.StartedAt > 0
		if !done && !active {
			continue
		}

		entry, known := ledger.entries[phase.ChecklistID]
		switch {
		case !known:
			started := phase.StartedAt
			if started == 0 {
				started = phase.EndedAt
			}
			add(PhaseStarted, phase, started)
			if done {
				add(PhaseDone, phase, phase.EndedAt)
			}
		case entry.doneAt == 0 && done:
			add(PhaseDone, phase, phase.EndedAt)
		case entry.doneAt > 0 && active:
			add(PhaseReopened, phase, max(phase.lastChangeAt, entry.doneAt, 1))
		}
	}

	sort.SliceStable(planned, func(i, j int) bool { return planned[i].at < planned[j].at })
	for i := range planned {
		if planned[i].at <= 0 {
			planned[i].at = now
		}
	}
	return planned
}

// PhaseChange is what a phase change writes at once: the run's new phase ledger token, the phase
// a person pinned the run to if any, and the phase events.
type PhaseChange struct {
	PlaybookRunID string

	// ExpectedToken is the token the run had when the change was planned. The change is only
	// written if it still has it, and the token becomes NextToken.
	ExpectedToken string
	NextToken     string

	Override *PhaseOverride
	Events   []TimelineEvent
}

// recordPhaseEvents writes the phase events the run's timeline is missing, and returns the run's
// phases as they stand once it did. It is the one place phase events are produced, so the timeline
// cannot disagree with the tasks: every change of a phase is written once, stamped when it happened,
// however late it is noticed. Runs that began before phase events existed are filled in the first
// time they are read. The events are also added to run.TimelineEvents.
//
// The task state changes are read once. When they cannot be, the phases are still returned, without
// exact times, with the error, and nothing is recorded. Nothing is recorded for a finished run either.
func (s *PlaybookRunServiceImpl) recordPhaseEvents(run *PlaybookRun) ([]RunPhase, error) {
	if run == nil || !run.UsesPhases() {
		return nil, nil
	}

	now := model.GetMillis()
	changes, readErr := s.readStateChanges(run)
	phases, ledger := runPhasesFrom(run, changes, now)
	if readErr != nil || run.EndAt > 0 {
		return phases, readErr
	}

	planned := planPhaseEvents(phases, ledger, now)
	if len(planned) == 0 {
		return phases, nil
	}

	events := make([]TimelineEvent, 0, len(planned))
	for _, plan := range planned {
		verb := map[timelineEventType]string{PhaseStarted: "started", PhaseDone: "done", PhaseReopened: "reopened"}[plan.eventType]
		details := PhaseEventDetails{ChecklistID: plan.checklistID, Title: plan.title, Source: phaseSourceAutomatic}
		events = append(events, phaseTimelineEvent(run.ID, plan.eventType, plan.at, now, "", fmt.Sprintf("Phase **%s** %s", stripmd.Strip(plan.title), verb), details))
	}

	// Of several writers that saw the same gap, only one writes it.
	if err := s.commitPhaseChange(run, nil, events); err != nil {
		if !errors.Is(err, ErrPlaybookRunChanged) && !errors.Is(err, ErrPlaybookRunNotActive) {
			logrus.WithError(err).WithField("playbook_run_id", run.ID).Warn("failed to record the run's phases")
		}
		return phases, nil
	}

	// The times are now read from the events just written.
	phases, _ = runPhasesFrom(run, changes, now)
	return phases, nil
}

// commitPhaseChange claims the run's phase ledger and writes the change with it, all or nothing, so
// whoever reads the run sees either the old token or the new one along with the events. It fails
// with ErrPlaybookRunChanged when someone else changed the phases since run was loaded. On success
// run carries the change.
func (s *PlaybookRunServiceImpl) commitPhaseChange(run *PlaybookRun, override *PhaseOverride, events []TimelineEvent) error {
	token := model.NewId()
	created, err := s.store.CommitPhaseChange(PhaseChange{
		PlaybookRunID: run.ID,
		ExpectedToken: run.PhaseLedgerToken,
		NextToken:     token,
		Override:      override,
		Events:        events,
	})
	if err != nil {
		return err
	}

	run.PhaseLedgerToken = token
	run.TimelineEvents = append(run.TimelineEvents, created...)
	if override != nil {
		run.PhaseOverrideChecklistID = override.ChecklistID
		run.PhaseOverrideSetBy = override.SetBy
		run.PhaseOverrideSetAt = override.SetAt
	}
	return nil
}

// phaseTimelineEvent builds a phase event of the run, to be written by commitPhaseChange.
func phaseTimelineEvent(runID string, eventType timelineEventType, eventAt, createAt int64, userID, summary string, details any) TimelineEvent {
	// The details are flat structs of strings, which always encode.
	encoded, _ := json.Marshal(details)
	return TimelineEvent{
		PlaybookRunID: runID,
		CreateAt:      createAt,
		EventAt:       eventAt,
		EventType:     eventType,
		Summary:       summary,
		SubjectUserID: userID,
		Details:       string(encoded),
	}
}

// SetRunPhase makes checklistID the run's current phase and keeps it there: once a person did this,
// phases no longer move on their own. Moving it again only changes where it sits. It fails with
// ErrPlaybookRunChanged when someone else changed the phases at the same time.
func (s *PlaybookRunServiceImpl) SetRunPhase(playbookRunID, userID, checklistID string) error {
	run, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return err
	}
	if !run.UseChecklistsAsPhases {
		return errors.Wrap(ErrPhasesNotEnabled, "the run does not use its task lists as phases")
	}
	if err := EnsureRunIsActive(run); err != nil {
		return err
	}
	if !slices.ContainsFunc(run.Checklists, func(c Checklist) bool { return c.ID == checklistID }) {
		return errors.Wrapf(ErrPhaseNotFound, "run %s has no task list %s", playbookRunID, checklistID)
	}
	if run.PhaseOverrideChecklistID == checklistID {
		return nil
	}

	// What the tasks did so far is recorded first, so it comes before this move in the timeline.
	phases, err := s.recordPhaseEvents(run)
	if err != nil {
		return errors.Wrap(err, "failed to read state changes")
	}
	ledger := ledgerFromEvents(run.TimelineEvents)
	from := currentPhaseOf(phases)
	var to RunPhase
	for _, phase := range phases {
		if phase.ChecklistID == checklistID {
			to = phase
		}
	}

	now := model.GetMillis()
	var events []TimelineEvent
	if from != nil && from.ChecklistID != checklistID {
		details := CurrentPhaseChangedDetails{FromChecklistID: from.ChecklistID, FromTitle: from.Title, ToChecklistID: to.ChecklistID, ToTitle: to.Title}
		summary := fmt.Sprintf("Current phase moved from **%s** to **%s**", stripmd.Strip(from.Title), stripmd.Strip(to.Title))
		events = append(events, phaseTimelineEvent(run.ID, CurrentPhaseChanged, now, now, userID, summary, details))
	}
	if _, known := ledger.entries[checklistID]; !known {
		events = append(events, manualPhaseEvent(run.ID, userID, PhaseStarted, to, now))
	}

	override := &PhaseOverride{ChecklistID: checklistID, SetBy: userID, SetAt: now}
	if err := s.commitPhaseChange(run, override, events); err != nil {
		return err
	}

	s.sendPhaseChangeWS(playbookRunID, userID)
	return nil
}

// reconcilePhases records any phase changes of run, so a websocket update carries them, and returns
// the run's phases. It returns nil for a finished run, whose phases no longer change on their own.
func (s *PlaybookRunServiceImpl) reconcilePhases(run *PlaybookRun) []RunPhase {
	if run == nil || run.EndAt > 0 {
		return nil
	}
	phases, err := s.recordPhaseEvents(run)
	if err != nil {
		logrus.WithError(err).WithField("playbook_run_id", run.ID).Warn("failed to read state changes to record phases")
	}
	return phases
}

// sendPhaseChangeWS also reaches the person who made the change, who may view the run without
// following it, such as a system admin.
func (s *PlaybookRunServiceImpl) sendPhaseChangeWS(playbookRunID, userID string) {
	s.sendPlaybookRunUpdatedWS(playbookRunID, withRunWSOptions(&RunWSOptions{AdditionalUserIDs: []string{userID}}))
}
