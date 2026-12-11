// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const minute = int64(60 * 1000)

func runStarted() TimingPoint { return TimingPoint{Type: TimingPointRunStarted} }

func taskFinished(itemID string) TimingPoint {
	return TimingPoint{Type: TimingPointTaskFinished, ItemID: itemID}
}

func taskStarted(itemID string) TimingPoint {
	return TimingPoint{Type: TimingPointTaskStarted, ItemID: itemID}
}

func metricRun(metrics ...TimingMetric) *PlaybookRun {
	run := timingRun("ack", "contain")
	run.TimingMetrics = metrics
	return run
}

func TestValidateTimingMetrics(t *testing.T) {
	checklists := []Checklist{{Items: []ChecklistItem{{ID: "ack"}, {ID: "contain"}}}}
	valid := func() TimingMetric {
		return TimingMetric{Name: " Time to acknowledge ", IndustryName: "MTTA", TargetMillis: 15 * minute, Start: runStarted(), End: taskFinished("ack")}
	}

	t.Run("assigns IDs and trims names", func(t *testing.T) {
		metrics := []TimingMetric{valid(), valid()}
		metrics[1].Name = "Second"

		require.NoError(t, ValidateTimingMetrics(metrics, checklists, nil, nil))

		assert.True(t, model.IsValidId(metrics[0].ID))
		assert.NotEqual(t, metrics[0].ID, metrics[1].ID)
		assert.Equal(t, "Time to acknowledge", metrics[0].Name)
	})

	t.Run("keeps a metric whose task was removed after it was set up", func(t *testing.T) {
		metric := valid()
		metric.ID = model.NewId()
		metric.End = taskFinished("removed")

		assert.NoError(t, ValidateTimingMetrics([]TimingMetric{metric}, checklists, nil, []TimingMetric{metric}))

		renamed := metric
		renamed.Name = "Renamed"
		assert.NoError(t, ValidateTimingMetrics([]TimingMetric{renamed}, checklists, nil, []TimingMetric{metric}))
	})

	t.Run("rejects pointing a metric at a task that is not in the playbook", func(t *testing.T) {
		previous := valid()
		previous.ID = model.NewId()
		moved := previous
		moved.End = taskFinished("removed")
		other := moved
		other.ID = model.NewId()

		assert.Error(t, ValidateTimingMetrics([]TimingMetric{moved}, checklists, nil, []TimingMetric{previous}))
		assert.Error(t, ValidateTimingMetrics([]TimingMetric{other}, checklists, nil, []TimingMetric{{ID: previous.ID, End: taskFinished("removed")}}))
		assert.Error(t, ValidateTimingMetrics([]TimingMetric{moved}, checklists, nil, nil))
	})

	for name, mutate := range map[string]func(*TimingMetric){
		"without a name":                func(m *TimingMetric) { m.Name = "  " },
		"with an overlong name":         func(m *TimingMetric) { m.Name = strings.Repeat("a", MaxTimingMetricNameLength+1) },
		"with an unknown industry name": func(m *TimingMetric) { m.IndustryName = "MTTX" },
		"with a negative target":        func(m *TimingMetric) { m.TargetMillis = -1 },
		"with an unknown point":         func(m *TimingMetric) { m.End = TimingPoint{Type: "whenever"} },
		"with a task point but no task": func(m *TimingMetric) { m.End = TimingPoint{Type: TimingPointTaskFinished} },
		"starting and ending the same":  func(m *TimingMetric) { m.Start = taskFinished("ack") },
		"ending when the run starts":    func(m *TimingMetric) { m.Start = taskFinished("ack"); m.End = runStarted() },
	} {
		t.Run("rejects a metric "+name, func(t *testing.T) {
			metric := valid()
			mutate(&metric)
			assert.Error(t, ValidateTimingMetrics([]TimingMetric{metric}, checklists, nil, nil))
		})
	}

	t.Run("rejects too many metrics", func(t *testing.T) {
		metrics := make([]TimingMetric, MaxTimingMetricsPerPlaybook+1)
		for i := range metrics {
			metrics[i] = valid()
		}
		assert.Error(t, ValidateTimingMetrics(metrics, checklists, nil, nil))
	})
}

func TestEnsureChecklistItemIDs(t *testing.T) {
	kept := model.NewId()
	checklists := []Checklist{
		{Items: []ChecklistItem{{ID: kept}, {ID: ""}, {ID: "temp_item_1"}}},
		{Items: []ChecklistItem{{ID: kept}}},
	}

	replaced := EnsureChecklistItemIDs(checklists)

	assert.Equal(t, kept, checklists[0].Items[0].ID, "valid IDs are kept so metrics stay bound")
	assert.Equal(t, map[string]string{"temp_item_1": checklists[0].Items[2].ID}, replaced, "only replaced IDs a metric could refer to are reported")
	seen := map[string]bool{}
	for _, checklist := range checklists {
		for _, item := range checklist.Items {
			assert.True(t, model.IsValidId(item.ID))
			assert.False(t, seen[item.ID], "IDs must be unique")
			seen[item.ID] = true
		}
	}
}

func TestRebindTimingMetrics(t *testing.T) {
	metrics := []TimingMetric{
		{Start: taskStarted("temp_1"), End: taskFinished("temp_1")},
		{Start: runStarted(), End: taskFinished("kept")},
	}

	RebindTimingMetrics(metrics, map[string]string{"temp_1": "new1"})

	assert.Equal(t, taskStarted("new1"), metrics[0].Start)
	assert.Equal(t, taskFinished("new1"), metrics[0].End)
	assert.Equal(t, taskFinished("kept"), metrics[1].End)
}

func TestComputeTimingMetrics(t *testing.T) {
	const (
		open    = ChecklistItemStateOpen
		started = ChecklistItemStateInProgress
		closed  = ChecklistItemStateClosed
	)
	mtta := TimingMetric{ID: "m1", Name: "Acknowledge", IndustryName: "MTTA", TargetMillis: 15 * minute, Start: runStarted(), End: taskFinished("ack")}

	metric := func(t *testing.T, timing RunTiming) TimingMetricResult {
		t.Helper()
		require.Len(t, timing.Metrics, 1)
		return timing.Metrics[0]
	}

	t.Run("met when the end is reached within target", func(t *testing.T) {
		timing := ComputeRunTiming(metricRun(mtta), []ChecklistItemStateChange{
			change("ack", open, closed, 1000+10*minute),
		}, 1000+20*minute)

		result := metric(t, timing)
		assert.Equal(t, TimingMetricStatusMet, result.Status)
		assert.Equal(t, 10*minute, result.ValueMillis)
	})

	t.Run("missed when the end is reached after target", func(t *testing.T) {
		timing := ComputeRunTiming(metricRun(mtta), []ChecklistItemStateChange{
			change("ack", open, closed, 1000+30*minute),
		}, 1000+40*minute)

		assert.Equal(t, TimingMetricStatusMissed, metric(t, timing).Status)
	})

	t.Run("running until the end is reached", func(t *testing.T) {
		timing := ComputeRunTiming(metricRun(mtta), nil, 1000+5*minute)

		result := metric(t, timing)
		assert.Equal(t, TimingMetricStatusRunning, result.Status)
		assert.Equal(t, 5*minute, result.ValueMillis)
	})

	t.Run("pending until the start is reached", func(t *testing.T) {
		m := TimingMetric{ID: "m2", Name: "Contain", Start: taskStarted("contain"), End: taskFinished("contain")}
		timing := ComputeRunTiming(metricRun(m), nil, 5000)

		assert.Equal(t, TimingMetricStatusPending, metric(t, timing).Status)
	})

	t.Run("done without a target", func(t *testing.T) {
		m := TimingMetric{ID: "m2", Name: "Contain", Start: taskStarted("contain"), End: taskFinished("contain")}
		timing := ComputeRunTiming(metricRun(m), []ChecklistItemStateChange{
			change("contain", open, started, 2000),
			change("contain", started, closed, 9000),
		}, 10000)

		result := metric(t, timing)
		assert.Equal(t, TimingMetricStatusDone, result.Status)
		assert.Equal(t, int64(7000), result.ValueMillis)
	})

	t.Run("a task closed without being started starts when it finished", func(t *testing.T) {
		m := TimingMetric{ID: "m2", Name: "Contain", Start: taskStarted("contain"), End: taskFinished("contain")}
		timing := ComputeRunTiming(metricRun(m), []ChecklistItemStateChange{
			change("contain", open, closed, 9000),
		}, 10000)

		assert.Zero(t, metric(t, timing).ValueMillis)
	})

	t.Run("not reached when the run ends first", func(t *testing.T) {
		run := metricRun(mtta)
		run.EndAt = 5000
		timing := ComputeRunTiming(run, nil, 10000)

		assert.Equal(t, TimingMetricStatusNotReached, metric(t, timing).Status)
	})

	t.Run("ignores tasks finished after the run ended", func(t *testing.T) {
		run := metricRun(mtta)
		run.EndAt = 1000 + 5*minute
		timing := ComputeRunTiming(run, []ChecklistItemStateChange{
			change("ack", open, closed, 1000+10*minute),
		}, 1000+20*minute)

		result := metric(t, timing)
		assert.Equal(t, TimingMetricStatusNotReached, result.Status)
		assert.Zero(t, result.EndedAt)
	})

	t.Run("unmeasurable when the end was reached before the start", func(t *testing.T) {
		m := TimingMetric{ID: "m2", Name: "Contain after ack", TargetMillis: 15 * minute, Start: taskStarted("contain"), End: taskFinished("ack")}
		timing := ComputeRunTiming(metricRun(m), []ChecklistItemStateChange{
			change("ack", open, closed, 3000),
			change("contain", open, started, 9000),
		}, 10000)

		result := metric(t, timing)
		assert.Equal(t, TimingMetricStatusUnmeasurable, result.Status)
		assert.Zero(t, result.ValueMillis)
	})

	t.Run("unmeasurable when the task was removed", func(t *testing.T) {
		m := mtta
		m.End = taskFinished("removed")
		timing := ComputeRunTiming(metricRun(m), nil, 10000)

		assert.Equal(t, TimingMetricStatusUnmeasurable, metric(t, timing).Status)
	})

	t.Run("unmeasurable when the task was skipped", func(t *testing.T) {
		run := metricRun(mtta)
		run.Checklists[0].Items[0].State = ChecklistItemStateSkipped
		timing := ComputeRunTiming(run, nil, 10000)

		assert.Equal(t, TimingMetricStatusUnmeasurable, metric(t, timing).Status)
	})
}

func TestAggregateTimingMetrics(t *testing.T) {
	result := func(status string, value int64) TimingMetricResult {
		return TimingMetricResult{MetricID: "m1", Name: "Acknowledge", IndustryName: "MTTA", TargetMillis: 15 * minute, Status: status, ValueMillis: value}
	}
	run := PlaybookRun{TimingMetrics: []TimingMetric{{ID: "m1", Name: "Acknowledge", IndustryName: "MTTA"}}}
	statuses := []TimingMetricResult{
		result(TimingMetricStatusMet, 5*minute),
		result(TimingMetricStatusMet, 10*minute),
		result(TimingMetricStatusMet, 12*minute),
		result(TimingMetricStatusMissed, 40*minute),
		result(TimingMetricStatusRunning, 3*minute),
		result(TimingMetricStatusUnmeasurable, 0),
	}
	runs := make([]PlaybookRun, len(statuses))
	timings := make([]RunTiming, len(statuses))
	for i, r := range statuses {
		runs[i] = run
		timings[i] = RunTiming{Metrics: []TimingMetricResult{r}}
	}

	metrics := aggregateTimingMetrics(runs, timings)

	require.Len(t, metrics, 1)
	m := metrics[0]
	assert.Equal(t, "MTTA", m.Key)
	assert.Equal(t, 4, m.MeasuredCount)
	assert.Equal(t, 1, m.InProgressCount)
	assert.Equal(t, 1, m.UnmeasurableCount)
	assert.Equal(t, 10*minute, m.MedianMillis)
	assert.Equal(t, 40*minute, m.P90Millis)
	assert.Equal(t, 15*minute, m.TargetMillis)
	assert.InDelta(t, 0.75, m.HitRate, 0.0001)
}

func TestPercentile(t *testing.T) {
	assert.Zero(t, percentile(nil, 0.5))
	assert.Equal(t, int64(3), percentile([]int64{5, 1, 3}, 0.5))
	assert.Equal(t, int64(9), percentile([]int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 0.9))
	assert.Equal(t, int64(7), percentile([]int64{7}, 0.9))
}

func TestAggregateTimingSteps(t *testing.T) {
	playbook := Playbook{Checklists: []Checklist{{Title: "Triage", Items: []ChecklistItem{{ID: "ack", Title: "Acknowledge"}, {ID: "contain", Title: "Contain"}}}}}
	timings := []RunTiming{
		{Items: []ChecklistItemTiming{{ItemID: "ack", FinishedAt: 5000}, {ItemID: "contain", StartedAt: 1000, FinishedAt: 4000, BlockCount: 2, BlockedMillis: 1500}}},
		{Items: []ChecklistItemTiming{{ItemID: "ack", StartedAt: 1000, FinishedAt: 3000}, {ItemID: "contain", StartedAt: 1000}}},
	}

	steps := aggregateTimingSteps(playbook, timings)

	require.Len(t, steps, 2)
	assert.Equal(t, TimingReportStep{ItemID: "ack", Title: "Acknowledge", ChecklistTitle: "Triage", FinishedRuns: 2, TimedRuns: 1, MedianMillis: 2000}, steps[0])
	assert.Equal(t, TimingReportStep{ItemID: "contain", Title: "Contain", ChecklistTitle: "Triage", FinishedRuns: 1, TimedRuns: 1, MedianMillis: 3000, BlockedRuns: 1, BlockCount: 2, MedianBlockedMillis: 1500}, steps[1])
}

type timingReportStore struct {
	PlaybookRunStore
	runs    []PlaybookRun
	hasMore bool
	options PlaybookRunFilterOptions
}

func (s *timingReportStore) GetPlaybookRuns(_ RequesterInfo, options PlaybookRunFilterOptions) (*GetPlaybookRunsResults, error) {
	s.options = options
	return &GetPlaybookRunsResults{Items: s.runs, HasMore: s.hasMore}, nil
}

func (s *timingReportStore) GetChecklistItemStateChangesForRuns(runIDs []string) (map[string][]ChecklistItemStateChange, error) {
	changes := make(map[string][]ChecklistItemStateChange, len(runIDs))
	for _, id := range runIDs {
		changes[id] = []ChecklistItemStateChange{{RunID: id, ChecklistID: "checklist1", ItemID: "ack", FromState: ChecklistItemStateOpen, ToState: ChecklistItemStateClosed, ChangedAt: 1000 + 10*minute}}
	}
	return changes, nil
}

func TestGetTimingReport(t *testing.T) {
	mtta := TimingMetric{ID: "m1", Name: "Acknowledge", IndustryName: "MTTA", TargetMillis: 15 * minute, Start: runStarted(), End: taskFinished("ack")}
	newRun := func(id string, exercise bool) PlaybookRun {
		run := *metricRun(mtta)
		run.ID = id
		run.Exercise = exercise
		return run
	}
	newService := func(store *timingReportStore) *PlaybookRunServiceImpl {
		return &PlaybookRunServiceImpl{store: store, licenseChecker: &stubLicenseCheckerNoAttributes{}}
	}

	t.Run("leaves out exercise runs unless asked", func(t *testing.T) {
		store := &timingReportStore{runs: []PlaybookRun{newRun("real", false), newRun("drill", true)}}
		svc := newService(store)

		report, err := svc.GetTimingReport(RequesterInfo{UserID: "user1"}, TimingReportOptions{TeamID: "team1"})
		require.NoError(t, err)
		assert.Equal(t, 1, report.RunCount)
		require.Len(t, report.Rows, 1)
		assert.Equal(t, "real", report.Rows[0].RunID)

		report, err = svc.GetTimingReport(RequesterInfo{UserID: "user1"}, TimingReportOptions{TeamID: "team1", IncludeExercises: true})
		require.NoError(t, err)
		assert.Equal(t, 2, report.RunCount)
		require.Len(t, report.Metrics, 1)
		assert.Equal(t, 2, report.Metrics[0].MetCount)
	})

	t.Run("reads a bounded page of playbook runs and flags truncation", func(t *testing.T) {
		store := &timingReportStore{runs: []PlaybookRun{newRun("real", false)}, hasMore: true}

		report, err := newService(store).GetTimingReport(RequesterInfo{UserID: "user1"}, TimingReportOptions{TeamID: "team1", StartedGTE: 500})
		require.NoError(t, err)

		assert.True(t, report.Truncated)
		assert.Equal(t, MaxTimingReportRuns, store.options.PerPage)
		assert.Equal(t, []string{RunTypePlaybook}, store.options.Types)
		assert.Equal(t, int64(500), store.options.StartedGTE)
		assert.Empty(t, report.Steps, "steps need a playbook filter")
	})
}

func TestPhaseTimingPoints(t *testing.T) {
	phaseStarted := func(id string) TimingPoint { return TimingPoint{Type: TimingPointPhaseStarted, PhaseID: id} }
	phaseDone := func(id string) TimingPoint { return TimingPoint{Type: TimingPointPhaseDone, PhaseID: id} }
	contain := TimingMetric{ID: "m1", Name: "Contain", TargetMillis: 30 * minute, Start: phaseStarted("contain"), End: phaseDone("contain")}

	phaseRun := func(events ...TimelineEvent) *PlaybookRun {
		run := metricRun(contain)
		run.CustomPhases = []CustomPhase{{ID: "triage", Title: "Triage"}, {ID: "contain", Title: "Contain"}}
		run.TimelineEvents = events
		return run
	}

	t.Run("validated against the playbook's custom phases", func(t *testing.T) {
		assert.NoError(t, ValidateTimingMetrics([]TimingMetric{contain}, nil, []string{"contain"}, nil))
		assert.Error(t, ValidateTimingMetrics([]TimingMetric{contain}, nil, []string{"triage"}, nil))
		assert.Error(t, ValidateTimingMetrics([]TimingMetric{contain}, nil, nil, nil))
	})

	t.Run("only custom phases can be timed", func(t *testing.T) {
		playbook := &Playbook{PhasesEnabled: true, CustomPhases: []CustomPhase{{ID: "contain"}}}
		assert.Equal(t, []string{"contain"}, TimingPhaseIDs(playbook))
		playbook.UseChecklistsAsPhases = true
		assert.Empty(t, TimingPhaseIDs(playbook))
	})

	t.Run("measured from the first start to the first done", func(t *testing.T) {
		run := phaseRun(
			phaseTimingEvent(PhaseStarted, "contain", 1000+5*minute),
			phaseTimingEvent(PhaseDone, "contain", 1000+20*minute),
			phaseTimingEvent(PhaseReopened, "contain", 1000+25*minute),
			phaseTimingEvent(PhaseDone, "contain", 1000+50*minute),
		)
		result := ComputeRunTiming(run, nil, 1000+60*minute).Metrics[0]

		assert.Equal(t, TimingMetricStatusMet, result.Status)
		assert.Equal(t, 15*minute, result.ValueMillis)
		assert.True(t, result.Reopened)
	})

	t.Run("the first phase starts with the run", func(t *testing.T) {
		run := phaseRun(phaseTimingEvent(PhaseDone, "triage", 1000+10*minute))
		run.TimingMetrics = []TimingMetric{{ID: "m2", Name: "Triage", Start: phaseStarted("triage"), End: phaseDone("triage")}}

		result := ComputeRunTiming(run, nil, 1000+60*minute).Metrics[0]
		assert.Equal(t, 10*minute, result.ValueMillis)
		assert.False(t, result.Reopened)
	})

	t.Run("deleted events are ignored", func(t *testing.T) {
		done := phaseTimingEvent(PhaseDone, "contain", 1000+20*minute)
		done.DeleteAt = 1
		run := phaseRun(phaseTimingEvent(PhaseStarted, "contain", 1000+5*minute), done)

		assert.Equal(t, TimingMetricStatusRunning, ComputeRunTiming(run, nil, 1000+60*minute).Metrics[0].Status)
	})

	t.Run("events after the run ended are ignored", func(t *testing.T) {
		run := phaseRun(
			phaseTimingEvent(PhaseStarted, "contain", 1000+5*minute),
			phaseTimingEvent(PhaseDone, "contain", 1000+20*minute+1),
		)
		run.EndAt = 1000 + 20*minute

		assert.NotEqual(t, TimingMetricStatusMet, ComputeRunTiming(run, nil, 1000+60*minute).Metrics[0].Status)

		run.TimelineEvents[1].EventAt = run.EndAt
		assert.Equal(t, TimingMetricStatusMet, ComputeRunTiming(run, nil, 1000+60*minute).Metrics[0].Status)
	})

	t.Run("a reopening at the same moment as the done counts", func(t *testing.T) {
		run := phaseRun(
			phaseTimingEvent(PhaseStarted, "contain", 1000+5*minute),
			phaseTimingEvent(PhaseReopened, "contain", 1000+20*minute),
			phaseTimingEvent(PhaseDone, "contain", 1000+20*minute),
		)

		assert.True(t, ComputeRunTiming(run, nil, 1000+60*minute).Metrics[0].Reopened)
	})
}

func phaseTimingEvent(eventType timelineEventType, phaseID string, at int64) TimelineEvent {
	return TimelineEvent{EventType: eventType, EventAt: at, Details: `{"checklist_id":"` + phaseID + `"}`}
}
