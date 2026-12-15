// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"fmt"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
	stripmd "github.com/writeas/go-strip-markdown"
)

// The phases of a run that does not use its task lists as phases are moved by people only. These
// are the three things a person can do: move the run to the next phase (finishing the one it leaves,
// or keeping it open), mark a phase done, and reopen a done phase.

// customPhasesRun loads a run for a phase change and checks it can take one: it has custom phases and
// is still going. Its timeline is brought up to date first, so what a person does comes after.
func (s *PlaybookRunServiceImpl) customPhasesRun(playbookRunID string) (*PlaybookRun, []RunPhase, error) {
	run, err := s.GetPlaybookRun(playbookRunID)
	if err != nil {
		return nil, nil, err
	}
	if run.UseChecklistsAsPhases || len(run.CustomPhases) == 0 {
		return nil, nil, errors.Wrap(ErrPhasesNotEnabled, "the run does not have phases of its own")
	}
	if err := EnsureRunIsActive(run); err != nil {
		return nil, nil, err
	}

	phases, err := s.recordPhaseEvents(run)
	if err != nil {
		return nil, nil, err
	}
	return run, phases, nil
}

func manualPhaseEvent(runID, userID string, eventType timelineEventType, phase RunPhase, now int64) TimelineEvent {
	verb := map[timelineEventType]string{PhaseStarted: "started", PhaseDone: "done", PhaseReopened: "reopened"}[eventType]
	details := PhaseEventDetails{ChecklistID: phase.ChecklistID, Title: phase.Title, Source: phaseSourceManual}
	return phaseTimelineEvent(runID, eventType, now, now, userID, fmt.Sprintf("Phase **%s** %s", stripmd.Strip(phase.Title), verb), details)
}

// MoveRunPhase moves a run with phases of its own to the next one, which it starts. The phase it
// leaves is finished, unless closeCurrent is false and it is to stay open next to the new one. The
// events of the move are written together, and not at all when someone else changed the phases at
// the same time (ErrPlaybookRunChanged), so a double click cannot move the run twice. A move that
// names the phase it expects to leave is refused the same way once another phase is current, even
// when it loads the run only after the other move was written.
func (s *PlaybookRunServiceImpl) MoveRunPhase(playbookRunID, userID string, closeCurrent bool, expectedCurrentPhaseID string) error {
	run, phases, err := s.customPhasesRun(playbookRunID)
	if err != nil {
		return err
	}

	currentIndex := -1
	for i, phase := range phases {
		if phase.Current {
			currentIndex = i
		}
	}
	if expectedCurrentPhaseID != "" && (currentIndex < 0 || phases[currentIndex].ChecklistID != expectedCurrentPhaseID) {
		return errors.Wrapf(ErrPlaybookRunChanged, "phase %s is no longer the current one", expectedCurrentPhaseID)
	}
	if currentIndex < 0 || currentIndex+1 >= len(phases) {
		return errors.Wrap(ErrPhaseTransition, "there is no next phase to move to")
	}
	current, next := phases[currentIndex], phases[currentIndex+1]

	now := model.GetMillis()
	var events []TimelineEvent
	if closeCurrent && current.Status != PhaseStatusDone {
		events = append(events, manualPhaseEvent(run.ID, userID, PhaseDone, current, now))
	}
	details := CurrentPhaseChangedDetails{FromChecklistID: current.ChecklistID, FromTitle: current.Title, ToChecklistID: next.ChecklistID, ToTitle: next.Title}
	summary := fmt.Sprintf("Current phase moved from **%s** to **%s**", stripmd.Strip(current.Title), stripmd.Strip(next.Title))
	events = append(events,
		phaseTimelineEvent(run.ID, CurrentPhaseChanged, now, now, userID, summary, details),
		manualPhaseEvent(run.ID, userID, PhaseStarted, next, now),
	)
	if err := s.commitPhaseChange(run, nil, events); err != nil {
		return err
	}

	s.sendPhaseChangeWS(playbookRunID, userID)
	return nil
}

// SetRunPhaseDone marks a started phase of a run with phases of its own done, or reopens a done one.
func (s *PlaybookRunServiceImpl) SetRunPhaseDone(playbookRunID, userID, phaseID string, done bool) error {
	run, phases, err := s.customPhasesRun(playbookRunID)
	if err != nil {
		return err
	}

	var target *RunPhase
	for i := range phases {
		if phases[i].ChecklistID == phaseID {
			target = &phases[i]
		}
	}
	if target == nil {
		return errors.Wrapf(ErrPhaseNotFound, "run %s has no phase %s", playbookRunID, phaseID)
	}

	switch {
	case done && target.Status == PhaseStatusDone, !done && target.Status == PhaseStatusStarted:
		return nil
	case done && target.Status != PhaseStatusStarted:
		return errors.Wrap(ErrPhaseTransition, "a phase that has not started cannot be done")
	case !done && target.Status != PhaseStatusDone:
		return errors.Wrap(ErrPhaseTransition, "a phase that has not started cannot be reopened")
	}

	eventType := PhaseReopened
	if done {
		eventType = PhaseDone
	}
	if err := s.commitPhaseChange(run, nil, []TimelineEvent{manualPhaseEvent(run.ID, userID, eventType, *target, model.GetMillis())}); err != nil {
		return err
	}

	s.sendPhaseChangeWS(playbookRunID, userID)
	return nil
}
