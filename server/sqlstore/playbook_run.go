// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package sqlstore

import (
	"database/sql"
	"encoding/json"
	"math"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/jmoiron/sqlx"
	"github.com/pkg/errors"
	"gopkg.in/guregu/null.v4"

	"github.com/mattermost/mattermost/server/public/model"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
)

const (
	legacyEventTypeCommanderChanged = "commander_changed"
)

// Pre-defined ORDER BY clauses to avoid string concatenation in SQL queries.
// Keys are "column:direction" format.
var orderByClauses = map[string]string{
	// PlaybookRun columns
	"CreateAt:ASC":            "CreateAt ASC",
	"CreateAt:DESC":           "CreateAt DESC",
	"ID:ASC":                  "ID ASC",
	"ID:DESC":                 "ID DESC",
	"Name:ASC":                "Name ASC",
	"Name:DESC":               "Name DESC",
	"CommanderUserID:ASC":     "CommanderUserID ASC",
	"CommanderUserID:DESC":    "CommanderUserID DESC",
	"TeamID:ASC":              "TeamID ASC",
	"TeamID:DESC":             "TeamID DESC",
	"EndAt:ASC":               "EndAt ASC",
	"EndAt:DESC":              "EndAt DESC",
	"CurrentStatus:ASC":       "CurrentStatus ASC",
	"CurrentStatus:DESC":      "CurrentStatus DESC",
	"LastStatusUpdateAt:ASC":  "LastStatusUpdateAt ASC",
	"LastStatusUpdateAt:DESC": "LastStatusUpdateAt DESC",
	"Metric:ASC":              "Metric ASC",
	"Metric:DESC":             "Metric DESC",
	// Playbook columns
	"Title:ASC":       "Title ASC",
	"Title:DESC":      "Title DESC",
	"NumStages:ASC":   "NumStages ASC",
	"NumStages:DESC":  "NumStages DESC",
	"NumSteps:ASC":    "NumSteps ASC",
	"NumSteps:DESC":   "NumSteps DESC",
	"NumRuns:ASC":     "NumRuns ASC",
	"NumRuns:DESC":    "NumRuns DESC",
	"LastRunAt:ASC":   "LastRunAt ASC",
	"LastRunAt:DESC":  "LastRunAt DESC",
	"ActiveRuns:ASC":  "ActiveRuns ASC",
	"ActiveRuns:DESC": "ActiveRuns DESC",
}

// GetOrderByClause returns a pre-defined ORDER BY clause for the given column and direction.
// Returns empty string if the combination is not found.
func GetOrderByClause(column, direction string) string {
	key := column + ":" + direction
	return orderByClauses[key]
}

type sqlPlaybookRun struct {
	app.PlaybookRun
	ChecklistsJSON                        json.RawMessage
	TimingMetricsJSON                     json.RawMessage
	CustomPhasesJSON                      json.RawMessage
	ConcatenatedInvitedUserIDs            string
	ConcatenatedInvitedGroupIDs           string
	ConcatenatedDisabledTaskStates        string
	ConcatenatedParticipantIDs            string
	ConcatenatedBroadcastChannelIDs       string
	ConcatenatedWebhookOnCreationURLs     string
	ConcatenatedWebhookOnStatusUpdateURLs string
	Metric                                null.Int
}

type sqlRunMetricData struct {
	IncidentID     string
	MetricConfigID string
	Value          null.Int
}

// playbookRunStore holds the information needed to fulfill the methods in the store interface.
type playbookRunStore struct {
	pluginAPI                        PluginAPIClient
	store                            *SQLStore
	queryBuilder                     sq.StatementBuilderType
	playbookRunSelect                sq.SelectBuilder
	statusPostsSelect                sq.SelectBuilder
	timelineEventsSelect             sq.SelectBuilder
	metricsDataSelectSingleRun       sq.SelectBuilder
	sqlMetricsDataSelectMultipleRuns sq.SelectBuilder
}

// Ensure playbookRunStore implements the app.PlaybookRunStore interface.
var _ app.PlaybookRunStore = (*playbookRunStore)(nil)

type playbookRunStatusPosts []struct {
	PlaybookRunID string
	app.StatusPost
}

func applyPlaybookRunFilterOptionsSort(builder sq.SelectBuilder, options app.PlaybookRunFilterOptions) (sq.SelectBuilder, error) {
	var sort string
	switch options.Sort {
	case app.SortByCreateAt:
		sort = "CreateAt"
	case app.SortByID:
		sort = "ID"
	case app.SortByName:
		sort = "Name"
	case app.SortByOwnerUserID:
		sort = "CommanderUserID"
	case app.SortByTeamID:
		sort = "TeamID"
	case app.SortByEndAt:
		sort = "EndAt"
	case app.SortByStatus:
		sort = "CurrentStatus"
	case app.SortByLastStatusUpdateAt:
		sort = "LastStatusUpdateAt"
	case "":
		// Default to a stable sort if none explicitly provided.
		sort = "ID"
	case app.SortByMetric0, app.SortByMetric1, app.SortByMetric2, app.SortByMetric3:
		// Will handle below
	default:
		return sq.SelectBuilder{}, errors.Errorf("unsupported sort parameter '%s'", options.Sort)
	}

	var direction string
	switch options.Direction {
	case app.DirectionAsc:
		direction = "ASC"
	case app.DirectionDesc:
		direction = "DESC"
	case "":
		// Default to an ascending sort if none explicitly provided.
		direction = "ASC"
	default:
		return sq.SelectBuilder{}, errors.Errorf("unsupported direction parameter '%s'", options.Direction)
	}

	page := options.Page
	perPage := options.PerPage
	if page < 0 {
		page = 0
	}
	if perPage < 0 {
		perPage = 0
	}

	builder = builder.
		Offset(uint64(page * perPage)).
		Limit(uint64(perPage))

	switch options.Sort {
	case app.SortByMetric0, app.SortByMetric1, app.SortByMetric2, app.SortByMetric3:
		// For metric sorting, we need to support both playbook-based and standalone run metrics
		if options.PlaybookID == "" && options.RunID == "" {
			return sq.SelectBuilder{}, errors.New("sorting by metric requires either a playbook_id or run_id")
		}

		ordering := 0
		switch options.Sort {
		case app.SortByMetric1:
			ordering = 1
		case app.SortByMetric2:
			ordering = 2
		case app.SortByMetric3:
			ordering = 3
		}

		// Build metric query for playbook-based or standalone runs
		metricQuery := sq.Select("m.Value").
			From("IR_Metric AS m").
			InnerJoin("IR_MetricConfig AS mc ON (mc.ID = m.MetricConfigID)").
			Where("mc.DeleteAt = 0").
			Where("m.IncidentID = i.ID").
			Where(sq.Eq{"mc.Ordering": ordering})

		if options.PlaybookID != "" {
			// Playbook-based runs: use PlaybookID
			metricQuery = metricQuery.Where(sq.Eq{"mc.PlaybookID": options.PlaybookID})
		} else {
			// Standalone runs: use RunID
			metricQuery = metricQuery.Where(sq.Eq{"mc.RunID": options.RunID})
		}

		// Since we're sorting by metric, we need to create the correct metric column to sort by
		builder = builder.Column(sq.Alias(metricQuery, "Metric")).
			OrderByClause(GetOrderByClause("Metric", direction))
	default:
		builder = builder.OrderByClause(GetOrderByClause(sort, direction))
	}

	return builder, nil
}

// NewPlaybookRunStore creates a new store for playbook run ServiceImpl.
func NewPlaybookRunStore(pluginAPI PluginAPIClient, sqlStore *SQLStore) app.PlaybookRunStore {
	// construct the participants list so that the frontend doesn't have to query the server, bc if
	// the user is not a member of the channel they won't have permissions to get the user list
	participantsCol := `
        COALESCE(
			(SELECT string_agg(x.UserId, ',') FROM (
				SELECT rp.UserId
				FROM IR_Incident as i2
					JOIN IR_Run_Participants as rp on rp.IncidentID = i2.ID
					LEFT JOIN Bots b ON (b.UserId = rp.UserId)
				WHERE i2.Id = i.Id
				AND rp.IsParticipant = true
				ORDER BY (CASE WHEN b.UserId IS NULL THEN 0 ELSE 1 END), rp.UserId
			) x), ''
        ) AS ConcatenatedParticipantIDs`

	// When adding a PlaybookRun column #1: add to this select
	playbookRunSelect := sqlStore.builder.
		Select("i.ID", "i.Name AS Name", "i.Description AS Summary", "i.CommanderUserID AS OwnerUserID", "i.TeamID", "i.ChannelID",
			"i.CreateAt", "i.UpdateAt", "i.EndAt", "i.DeleteAt", "i.PostID", "i.PlaybookID", "i.ReporterUserID", "i.CurrentStatus", "i.LastStatusUpdateAt",
			"i.ChecklistsJSON", "COALESCE(i.ReminderPostID, '') ReminderPostID", "i.PreviousReminder",
			"COALESCE(ReminderMessageTemplate, '') ReminderMessageTemplate", "ReminderTimerDefaultSeconds", "StatusUpdateEnabled",
			"ConcatenatedInvitedUserIDs", "ConcatenatedInvitedGroupIDs", "DefaultCommanderID AS DefaultOwnerID",
			"ConcatenatedBroadcastChannelIDs", "ConcatenatedWebhookOnCreationURLs", "Retrospective", "RetrospectiveEnabled", "MessageOnJoin", "RetrospectivePublishedAt", "RetrospectiveReminderIntervalSeconds",
			"RetrospectiveWasCanceled", "ConcatenatedWebhookOnStatusUpdateURLs", "StatusUpdateBroadcastChannelsEnabled", "StatusUpdateBroadcastWebhooksEnabled",
			"CreateChannelMemberOnNewParticipant", "RemoveChannelMemberOnRemovedParticipant",
			"COALESCE(CategoryName, '') CategoryName", "SummaryModifiedAt", "i.RunType AS Type",
			"i.RunNumber", "i.SequentialID",
			"i.ChannelCreatedByRun", "i.AutoArchivedChannel", "i.AutoArchiveChannel", "i.UseChecklistsAsPhases", "i.CustomPhasesJSON",
			"i.PhaseOverrideChecklistID", "i.PhaseOverrideSetBy", "i.PhaseOverrideSetAt", "i.PhaseLedgerToken",
			"i.TimingMetricsJSON", "i.Exercise", "i.ConcatenatedDisabledTaskStates").
		Column(participantsCol).
		From("IR_Incident AS i")

	statusPostsSelect := sqlStore.builder.
		Select("sp.IncidentID AS PlaybookRunID", "p.ID", "p.CreateAt", "p.DeleteAt").
		From("IR_StatusPosts as sp").
		Join("Posts as p ON sp.PostID = p.Id")

	timelineEventsSelect := sqlStore.builder.
		Select(
			"te.ID",
			"te.IncidentID AS PlaybookRunID",
			"te.CreateAt",
			"te.DeleteAt",
			"te.EventAt",
		).
		// Map "commander_changed" to "owner_changed", preserving database compatibility
		// without complicating the code.
		Column(
			sq.Alias(
				sq.Case().
					When(sq.Eq{"te.EventType": legacyEventTypeCommanderChanged}, sq.Expr("?", app.OwnerChanged)).
					Else("te.EventType"),
				"EventType",
			),
		).
		Columns(
			"te.Summary",
			"te.Details",
			"te.PostID",
			"te.SubjectUserID",
			"te.CreatorUserID",
			"te.ChainSeq",
			"te.PrevHash",
			"te.Hash",
		).
		From("IR_TimelineEvent as te")

	metricsDataSelectSingleRun := sqlStore.builder.
		Select("MetricConfigID", "Value").
		From("IR_Metric AS m").
		Join("IR_MetricConfig AS mc ON (mc.ID = m.MetricConfigID)").
		Where("mc.DeleteAt = 0")

	sqlMetricsDataSelectMultipleRuns := sqlStore.builder.
		Select("IncidentID", "MetricConfigID", "Value").
		From("IR_Metric AS m").
		Join("IR_MetricConfig AS mc ON (mc.ID = m.MetricConfigID)").
		Where("mc.DeleteAt = 0").
		OrderBy("mc.Ordering ASC")

	return &playbookRunStore{
		pluginAPI:                        pluginAPI,
		store:                            sqlStore,
		queryBuilder:                     sqlStore.builder,
		playbookRunSelect:                playbookRunSelect,
		statusPostsSelect:                statusPostsSelect,
		timelineEventsSelect:             timelineEventsSelect,
		metricsDataSelectSingleRun:       metricsDataSelectSingleRun,
		sqlMetricsDataSelectMultipleRuns: sqlMetricsDataSelectMultipleRuns,
	}
}

// applyPlaybookRunFilters adds the permission, team limit and filter conditions shared by every
// query that lists runs from "IR_Incident AS i".
func (s *playbookRunStore) applyPlaybookRunFilters(query sq.SelectBuilder, requesterInfo app.RequesterInfo, options app.PlaybookRunFilterOptions) sq.SelectBuilder {
	// The ParticipantID filter below and the participant permission rule are both runParticipantExpr,
	// so filtering to the requester themself already satisfies the permission check.
	if options.ParticipantID == "" || strings.ToLower(options.ParticipantID) != requesterInfo.UserID {
		query = query.Where(s.buildPermissionsExpr(requesterInfo))
	}
	query = query.Where(buildTeamLimitExpr(requesterInfo, options.TeamID, tableAliasIncident))

	if len(options.Statuses) != 0 {
		query = query.Where(sq.Eq{"i.CurrentStatus": options.Statuses})
	}

	if len(options.Types) != 0 {
		query = query.Where(sq.Eq{"i.RunType": options.Types})
	}

	if options.OwnerID != "" {
		query = query.Where(sq.Eq{"i.CommanderUserID": options.OwnerID})
	}

	if options.ParticipantID != "" {
		query = query.Where(runParticipantExpr(strings.ToLower(options.ParticipantID)))
	}

	if options.ParticipantOrFollowerID != "" {
		userIDFilter := strings.ToLower(options.ParticipantOrFollowerID)
		followerFilterExpr := sq.Expr(`EXISTS(SELECT 1
			FROM IR_Run_Participants as rp
			WHERE rp.IncidentID = i.ID
			AND rp.UserID = ?
			AND rp.IsFollower = TRUE)`, userIDFilter)
		participantFilterExpr := sq.Expr(`EXISTS(SELECT 1
			FROM IR_Run_Participants as rp
			WHERE rp.IncidentID = i.ID
			AND rp.UserID = ?
			AND rp.IsParticipant = TRUE)`, userIDFilter)
		myRunsClause := sq.Or{followerFilterExpr, participantFilterExpr}

		if options.IncludeFavorites {
			favoriteFilterExpr := sq.Expr(`EXISTS(SELECT 1
				FROM IR_Category AS cat
				INNER JOIN IR_Category_Item it ON cat.ID = it.CategoryID
				WHERE cat.Name = 'Favorite'
				AND	it.Type = 'r'
				AND	it.ItemID = i.ID
				AND cat.UserID = ?)`, userIDFilter)
			myRunsClause = append(myRunsClause, favoriteFilterExpr)
		}

		query = query.Where(myRunsClause)
	}

	if options.PlaybookID != "" {
		query = query.Where(sq.Eq{"i.PlaybookID": options.PlaybookID})
	}

	if options.OmitEnded {
		query = query.Where(sq.Eq{"i.EndAt": 0})
	}

	if options.SearchTerm != "" {
		// PostgreSQL performs a case-sensitive search, so we need to lowercase
		// both the column contents and the search string.
		// Use sq.Expr with parameterized query to avoid Go-level string concatenation.
		// The LIKE pattern is built in SQL using || operator with the parameter.
		searchString := strings.ToLower(options.SearchTerm)
		query = query.Where(sq.Expr("LOWER(i.Name) LIKE '%' || ? || '%'", searchString))
	}

	if options.ChannelID != "" {
		query = query.Where(sq.Eq{"i.ChannelId": options.ChannelID})
	}

	query = queryActiveBetweenTimes(query, options.ActiveGTE, options.ActiveLT)
	query = queryStartedBetweenTimes(query, options.StartedGTE, options.StartedLT)

	// Filter by UpdateAt for the activity since parameter
	if options.ActivitySince > 0 {
		query = query.Where(sq.GtOrEq{"i.UpdateAt": options.ActivitySince})
	}

	return query
}

// GetPlaybookRunsSummaries returns the ID, name, channel and team of the runs matching the options,
// with the same filtering, permissions, sorting and paging as GetPlaybookRuns but without loading
// the rest of each run, the extras or the total count.
func (s *playbookRunStore) GetPlaybookRunsSummaries(requesterInfo app.RequesterInfo, options app.PlaybookRunFilterOptions) ([]app.PlaybookRunSummary, error) {
	query := s.applyPlaybookRunFilters(
		s.store.builder.
			Select("i.ID", "i.Name AS Name", "i.TeamID", "i.ChannelID").
			From("IR_Incident AS i"),
		requesterInfo, options)

	query, err := applyPlaybookRunFilterOptionsSort(query, options)
	if err != nil {
		return nil, errors.Wrap(err, "failed to apply sort options")
	}

	// Metric sorts add a Metric column to the result, so it needs somewhere to land.
	var rows []struct {
		app.PlaybookRunSummary
		Metric null.Int
	}
	if err := s.store.selectBuilder(s.store.db, &rows, query); err != nil {
		return nil, errors.Wrap(err, "failed to query for playbook run summaries")
	}

	summaries := make([]app.PlaybookRunSummary, 0, len(rows))
	for _, row := range rows {
		summaries = append(summaries, row.PlaybookRunSummary)
	}

	return summaries, nil
}

// GetPlaybookRuns returns filtered playbook runs and the total count before paging.
func (s *playbookRunStore) GetPlaybookRuns(requesterInfo app.RequesterInfo, options app.PlaybookRunFilterOptions) (*app.GetPlaybookRunsResults, error) {
	queryForResults := s.applyPlaybookRunFilters(s.playbookRunSelect, requesterInfo, options)

	queryForTotal := s.applyPlaybookRunFilters(
		s.store.builder.
			Select("COUNT(*)").
			From("IR_Incident AS i"),
		requesterInfo, options)

	queryForResults, err := applyPlaybookRunFilterOptionsSort(queryForResults, options)
	if err != nil {
		return nil, errors.Wrap(err, "failed to apply sort options")
	}

	var rawPlaybookRuns []sqlPlaybookRun
	if err := s.store.selectBuilder(s.store.db, &rawPlaybookRuns, queryForResults); err != nil {
		return nil, errors.Wrap(err, "failed to query for playbook runs")
	}

	var total int
	if err := s.store.getBuilder(s.store.db, &total, queryForTotal); err != nil {
		return nil, errors.Wrap(err, "failed to get total count")
	}
	pageCount := 0
	if options.PerPage > 0 {
		pageCount = int(math.Ceil(float64(total) / float64(options.PerPage)))
	}
	hasMore := options.Page+1 < pageCount

	playbookRuns := make([]app.PlaybookRun, 0, len(rawPlaybookRuns))
	playbookRunIDs := make([]string, 0, len(rawPlaybookRuns))
	for _, rawPlaybookRun := range rawPlaybookRuns {
		var playbookRun *app.PlaybookRun
		playbookRun, err := s.toPlaybookRun(rawPlaybookRun)
		if err != nil {
			return nil, err
		}
		playbookRuns = append(playbookRuns, *playbookRun)
		playbookRunIDs = append(playbookRunIDs, playbookRun.ID)
	}

	var statusPosts playbookRunStatusPosts
	var timelineEvents []app.TimelineEvent
	var metricsData []sqlRunMetricData

	if !options.SkipExtras {
		statusPosts, err = s.getStatusPostsForPlaybookRun(s.store.db, playbookRunIDs)
		if err != nil {
			return nil, err
		}

		timelineEvents, err = s.getTimelineEventsForPlaybookRun(s.store.db, playbookRunIDs)
		if err != nil {
			return nil, err
		}

		metricsData, err = s.getMetricsForPlaybookRun(s.store.db, playbookRunIDs)
		if err != nil {
			return nil, err
		}
	}

	if !options.SkipExtras {
		addStatusPostsToPlaybookRuns(statusPosts, playbookRuns)
		addTimelineEventsToPlaybookRuns(timelineEvents, playbookRuns)
		addMetricsToPlaybookRuns(metricsData, playbookRuns)
	}

	result := &app.GetPlaybookRunsResults{
		TotalCount: total,
		PageCount:  pageCount,
		PerPage:    options.PerPage,
		HasMore:    hasMore,
		Items:      playbookRuns,
	}

	return result, nil
}

// CreatePlaybookRun creates a new playbook run. If playbook run has an ID, that ID will be used.
func (s *playbookRunStore) CreatePlaybookRun(playbookRun *app.PlaybookRun) (*app.PlaybookRun, error) {
	if playbookRun == nil {
		return nil, errors.New("playbook run is nil")
	}

	playbookRun = playbookRun.Clone()

	if playbookRun.ID == "" {
		playbookRun.ID = model.NewId()
	}

	playbookRun.Checklists = populateChecklistIDs(playbookRun.Checklists)
	playbookRun.UpdateAt = playbookRun.CreateAt

	rawPlaybookRun, err := toSQLPlaybookRun(*playbookRun)
	if err != nil {
		return nil, err
	}

	if rawPlaybookRun.Type != app.RunTypeChannelChecklist && rawPlaybookRun.Type != app.RunTypePlaybook {
		rawPlaybookRun.Type = app.RunTypePlaybook
	}

	// When adding a PlaybookRun column #2: add to the SetMap
	_, err = s.store.execBuilder(s.store.db, sq.
		Insert("IR_Incident").
		SetMap(map[string]interface{}{
			"ID":                                      rawPlaybookRun.ID,
			"Name":                                    rawPlaybookRun.Name,
			"Description":                             rawPlaybookRun.Summary,
			"SummaryModifiedAt":                       rawPlaybookRun.SummaryModifiedAt,
			"CommanderUserID":                         rawPlaybookRun.OwnerUserID,
			"ReporterUserID":                          rawPlaybookRun.ReporterUserID,
			"TeamID":                                  rawPlaybookRun.TeamID,
			"ChannelID":                               rawPlaybookRun.ChannelID,
			"CreateAt":                                rawPlaybookRun.CreateAt,
			"UpdateAt":                                rawPlaybookRun.CreateAt,
			"EndAt":                                   rawPlaybookRun.EndAt,
			"PostID":                                  rawPlaybookRun.PostID,
			"PlaybookID":                              rawPlaybookRun.PlaybookID,
			"ChecklistsJSON":                          rawPlaybookRun.ChecklistsJSON,
			"ReminderPostID":                          rawPlaybookRun.ReminderPostID,
			"PreviousReminder":                        rawPlaybookRun.PreviousReminder,
			"ReminderMessageTemplate":                 rawPlaybookRun.ReminderMessageTemplate,
			"StatusUpdateEnabled":                     rawPlaybookRun.StatusUpdateEnabled,
			"ReminderTimerDefaultSeconds":             rawPlaybookRun.ReminderTimerDefaultSeconds,
			"CurrentStatus":                           rawPlaybookRun.CurrentStatus,
			"LastStatusUpdateAt":                      rawPlaybookRun.LastStatusUpdateAt,
			"ConcatenatedInvitedUserIDs":              rawPlaybookRun.ConcatenatedInvitedUserIDs,
			"ConcatenatedInvitedGroupIDs":             rawPlaybookRun.ConcatenatedInvitedGroupIDs,
			"DefaultCommanderID":                      rawPlaybookRun.DefaultOwnerID,
			"ConcatenatedBroadcastChannelIDs":         rawPlaybookRun.ConcatenatedBroadcastChannelIDs,
			"ConcatenatedWebhookOnCreationURLs":       rawPlaybookRun.ConcatenatedWebhookOnCreationURLs,
			"Retrospective":                           rawPlaybookRun.Retrospective,
			"RetrospectivePublishedAt":                rawPlaybookRun.RetrospectivePublishedAt,
			"RetrospectiveEnabled":                    rawPlaybookRun.RetrospectiveEnabled,
			"MessageOnJoin":                           rawPlaybookRun.MessageOnJoin,
			"RetrospectiveReminderIntervalSeconds":    rawPlaybookRun.RetrospectiveReminderIntervalSeconds,
			"RetrospectiveWasCanceled":                rawPlaybookRun.RetrospectiveWasCanceled,
			"ConcatenatedWebhookOnStatusUpdateURLs":   rawPlaybookRun.ConcatenatedWebhookOnStatusUpdateURLs,
			"CategoryName":                            rawPlaybookRun.CategoryName,
			"StatusUpdateBroadcastChannelsEnabled":    rawPlaybookRun.StatusUpdateBroadcastChannelsEnabled,
			"StatusUpdateBroadcastWebhooksEnabled":    rawPlaybookRun.StatusUpdateBroadcastWebhooksEnabled,
			"CreateChannelMemberOnNewParticipant":     rawPlaybookRun.CreateChannelMemberOnNewParticipant,
			"RemoveChannelMemberOnRemovedParticipant": rawPlaybookRun.RemoveChannelMemberOnRemovedParticipant,
			"RunType":                                 rawPlaybookRun.Type,
			"RunNumber":                               rawPlaybookRun.RunNumber,
			"SequentialID":                            rawPlaybookRun.SequentialID,
			"ChannelCreatedByRun":                     rawPlaybookRun.ChannelCreatedByRun,
			"AutoArchivedChannel":                     rawPlaybookRun.AutoArchivedChannel,
			"AutoArchiveChannel":                      rawPlaybookRun.AutoArchiveChannel,
			"UseChecklistsAsPhases":                   rawPlaybookRun.UseChecklistsAsPhases,
			"CustomPhasesJSON":                        rawPlaybookRun.CustomPhasesJSON,
			"TimingMetricsJSON":                       rawPlaybookRun.TimingMetricsJSON,
			"Exercise":                                rawPlaybookRun.Exercise,
			"ConcatenatedDisabledTaskStates":          rawPlaybookRun.ConcatenatedDisabledTaskStates,
			// Preserved for backwards compatibility with v1.2
			"ActiveStage":      0,
			"ActiveStageTitle": "",
			"IsActive":         true,
			"DeleteAt":         0,
		}))

	if err != nil {
		return nil, errors.Wrapf(err, "failed to store new playbook run")
	}

	return playbookRun, nil
}

// UpdatePlaybookRun updates a playbook run.
func (s *playbookRunStore) UpdatePlaybookRun(playbookRun *app.PlaybookRun) (*app.PlaybookRun, error) {
	return s.updatePlaybookRun(playbookRun, nil, false, false)
}

// UpdatePlaybookRunIfUnchanged updates a playbook run, failing with app.ErrPlaybookRunChanged when
// the run was updated after playbookRun was loaded.
func (s *playbookRunStore) UpdatePlaybookRunIfUnchanged(playbookRun *app.PlaybookRun) (*app.PlaybookRun, error) {
	return s.updatePlaybookRun(playbookRun, nil, true, false)
}

// UpdatePlaybookRunWithStateChanges updates a playbook run and appends the checklist item state
// changes in the same transaction. It fails with app.ErrPlaybookRunChanged when the run was updated
// after playbookRun was loaded, so the caller can reload the run and apply its change again, and with
// app.ErrPlaybookRunNotActive when the run is finished.
func (s *playbookRunStore) UpdatePlaybookRunWithStateChanges(playbookRun *app.PlaybookRun, changes []app.ChecklistItemStateChange) (*app.PlaybookRun, error) {
	return s.updatePlaybookRun(playbookRun, changes, true, true)
}

func (s *playbookRunStore) updatePlaybookRun(playbookRun *app.PlaybookRun, changes []app.ChecklistItemStateChange, failIfChanged, failIfFinished bool) (*app.PlaybookRun, error) {
	if playbookRun == nil {
		return nil, errors.New("playbook run is nil")
	}
	if playbookRun.ID == "" {
		return nil, errors.New("ID should not be empty")
	}

	loadedUpdateAt := playbookRun.UpdateAt
	// UpdateAt must move forward on every write so a concurrent writer can tell the run changed.
	playbookRun.UpdateAt = max(model.GetMillis(), loadedUpdateAt+1)

	playbookRun = playbookRun.Clone()
	playbookRun.Checklists = populateChecklistIDs(playbookRun.Checklists)

	tx, err := s.store.db.Beginx()
	if err != nil {
		return nil, errors.Wrap(err, "could not begin transaction")
	}
	defer s.store.finalizeTransaction(tx)

	if !failIfChanged {
		// AI prompts are only set through a checked write, so an unchecked one keeps the stored prompts.
		stored, lockErr := lockStoredAIPrompts(tx, "IR_Incident", playbookRun.ID)
		if lockErr != nil {
			return nil, errors.Wrapf(lockErr, "failed to lock playbook run with id '%s'", playbookRun.ID)
		}
		app.RestoreAIPrompts(stored, playbookRun.Checklists)
	}

	rawPlaybookRun, err := toSQLPlaybookRun(*playbookRun)
	if err != nil {
		return nil, err
	}

	if failIfChanged {
		var stored struct {
			UpdateAt      int64
			CurrentStatus string
		}
		if err = tx.Get(&stored, "SELECT UpdateAt, CurrentStatus FROM IR_Incident WHERE ID = $1 FOR UPDATE", playbookRun.ID); err != nil {
			return nil, errors.Wrapf(err, "failed to lock playbook run with id '%s'", playbookRun.ID)
		}
		if failIfFinished && stored.CurrentStatus == app.StatusFinished {
			return nil, app.ErrPlaybookRunNotActive
		}
		if stored.UpdateAt != loadedUpdateAt {
			return nil, app.ErrPlaybookRunChanged
		}
	}

	// When adding a PlaybookRun column #3: add to this SetMap (if it is a column that can be updated)
	_, err = s.store.execBuilder(tx, sq.
		Update("IR_Incident").
		SetMap(map[string]interface{}{
			"Name":                                    rawPlaybookRun.Name,
			"Description":                             rawPlaybookRun.Summary,
			"SummaryModifiedAt":                       rawPlaybookRun.SummaryModifiedAt,
			"CommanderUserID":                         rawPlaybookRun.OwnerUserID,
			"LastStatusUpdateAt":                      rawPlaybookRun.LastStatusUpdateAt,
			"ChecklistsJSON":                          rawPlaybookRun.ChecklistsJSON,
			"ReminderPostID":                          rawPlaybookRun.ReminderPostID,
			"PreviousReminder":                        rawPlaybookRun.PreviousReminder,
			"ConcatenatedInvitedUserIDs":              rawPlaybookRun.ConcatenatedInvitedUserIDs,
			"ConcatenatedInvitedGroupIDs":             rawPlaybookRun.ConcatenatedInvitedGroupIDs,
			"DefaultCommanderID":                      rawPlaybookRun.DefaultOwnerID,
			"ConcatenatedBroadcastChannelIDs":         rawPlaybookRun.ConcatenatedBroadcastChannelIDs,
			"ConcatenatedWebhookOnCreationURLs":       rawPlaybookRun.ConcatenatedWebhookOnCreationURLs,
			"Retrospective":                           rawPlaybookRun.Retrospective,
			"RetrospectivePublishedAt":                rawPlaybookRun.RetrospectivePublishedAt,
			"RetrospectiveEnabled":                    rawPlaybookRun.RetrospectiveEnabled,
			"MessageOnJoin":                           rawPlaybookRun.MessageOnJoin,
			"RetrospectiveReminderIntervalSeconds":    rawPlaybookRun.RetrospectiveReminderIntervalSeconds,
			"RetrospectiveWasCanceled":                rawPlaybookRun.RetrospectiveWasCanceled,
			"ConcatenatedWebhookOnStatusUpdateURLs":   rawPlaybookRun.ConcatenatedWebhookOnStatusUpdateURLs,
			"StatusUpdateBroadcastChannelsEnabled":    rawPlaybookRun.StatusUpdateBroadcastChannelsEnabled,
			"StatusUpdateBroadcastWebhooksEnabled":    rawPlaybookRun.StatusUpdateBroadcastWebhooksEnabled,
			"StatusUpdateEnabled":                     rawPlaybookRun.StatusUpdateEnabled,
			"CreateChannelMemberOnNewParticipant":     rawPlaybookRun.CreateChannelMemberOnNewParticipant,
			"RemoveChannelMemberOnRemovedParticipant": rawPlaybookRun.RemoveChannelMemberOnRemovedParticipant,
			"RunType":             rawPlaybookRun.Type,
			"AutoArchivedChannel": rawPlaybookRun.AutoArchivedChannel,
			// ChannelCreatedByRun and AutoArchiveChannel are intentionally omitted — set once at creation and immutable.
			"UpdateAt": rawPlaybookRun.UpdateAt,
		}).
		Where(sq.Eq{"ID": rawPlaybookRun.ID}))

	if err != nil {
		return nil, errors.Wrapf(err, "failed to update playbook run with id '%s'", rawPlaybookRun.ID)
	}

	if err = s.updateRunMetrics(tx, rawPlaybookRun.PlaybookRun); err != nil {
		return nil, errors.Wrapf(err, "failed to update playbook run metrics for run with id '%s'", rawPlaybookRun.PlaybookRun.ID)
	}

	if err = s.insertChecklistItemStateChanges(tx, playbookRun.ID, changes); err != nil {
		return nil, err
	}

	if err = tx.Commit(); err != nil {
		return nil, errors.Wrap(err, "could not commit transaction")
	}

	return playbookRun, nil
}

func (s *playbookRunStore) insertChecklistItemStateChanges(tx *sqlx.Tx, playbookRunID string, changes []app.ChecklistItemStateChange) error {
	if len(changes) == 0 {
		return nil
	}

	insert := sq.
		Insert("IR_ChecklistItemStateChange").
		Columns("ID", "RunID", "ChecklistID", "ItemID", "FromState", "ToState", "UserID", "ChangedAt", "BlockedReason", "BlockedByUserIDs")
	for _, change := range changes {
		if change.RunID != playbookRunID {
			return errors.Errorf("checklist item state change belongs to run '%s', not '%s'", change.RunID, playbookRunID)
		}
		if change.ItemID == "" {
			return errors.New("checklist item state change needs an item ID")
		}
		insert = insert.Values(model.NewId(), change.RunID, change.ChecklistID, change.ItemID, change.FromState, change.ToState, change.UserID, change.ChangedAt, change.BlockedReason, strings.Join(change.BlockedByUserIDs, ","))
	}

	if _, err := s.store.execBuilder(tx, insert); err != nil {
		return errors.Wrapf(err, "failed to insert checklist item state changes for run with id '%s'", playbookRunID)
	}

	return nil
}

type sqlChecklistItemStateChange struct {
	app.ChecklistItemStateChange
	ConcatenatedBlockedByUserIDs string
}

func (s *playbookRunStore) selectChecklistItemStateChanges(where sq.Sqlizer) ([]app.ChecklistItemStateChange, error) {
	var rows []sqlChecklistItemStateChange
	err := s.store.selectBuilder(s.store.db, &rows, sq.
		Select("ID", "RunID", "ChecklistID", "ItemID", "FromState", "ToState", "UserID", "ChangedAt", "BlockedReason", "BlockedByUserIDs AS ConcatenatedBlockedByUserIDs").
		From("IR_ChecklistItemStateChange").
		Where(where).
		OrderBy("ChangedAt ASC", "ID ASC"))
	if err != nil {
		return nil, err
	}

	changes := make([]app.ChecklistItemStateChange, 0, len(rows))
	for _, row := range rows {
		change := row.ChecklistItemStateChange
		if row.ConcatenatedBlockedByUserIDs != "" {
			change.BlockedByUserIDs = strings.Split(row.ConcatenatedBlockedByUserIDs, ",")
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// GetChecklistItemStateChanges returns every recorded checklist item state change for the run,
// oldest first.
func (s *playbookRunStore) GetChecklistItemStateChanges(playbookRunID string) ([]app.ChecklistItemStateChange, error) {
	changes, err := s.selectChecklistItemStateChanges(sq.Eq{"RunID": playbookRunID})
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get checklist item state changes for run with id '%s'", playbookRunID)
	}
	return changes, nil
}

// CommitPhaseChange claims the run's phase ledger token and writes the phase change in one
// transaction, so a reader sees either the old token without the events or the new token with them.
func (s *playbookRunStore) CommitPhaseChange(change app.PhaseChange) ([]app.TimelineEvent, error) {
	tx, err := s.store.db.Beginx()
	if err != nil {
		return nil, errors.Wrap(err, "could not begin transaction")
	}
	defer s.store.finalizeTransaction(tx)

	var stored struct {
		PhaseLedgerToken string
		CurrentStatus    string
	}
	err = tx.Get(&stored, "SELECT PhaseLedgerToken, CurrentStatus FROM IR_Incident WHERE ID = $1 FOR UPDATE", change.PlaybookRunID)
	if err == sql.ErrNoRows {
		return nil, errors.Wrapf(app.ErrNotFound, "playbook run with id '%s' does not exist", change.PlaybookRunID)
	} else if err != nil {
		return nil, errors.Wrapf(err, "failed to lock playbook run with id '%s'", change.PlaybookRunID)
	}
	if stored.PhaseLedgerToken != change.ExpectedToken {
		return nil, app.ErrPlaybookRunChanged
	}
	// Finishing a run does not change the token.
	if stored.CurrentStatus == app.StatusFinished {
		return nil, app.ErrPlaybookRunNotActive
	}

	set := map[string]interface{}{"PhaseLedgerToken": change.NextToken}
	if change.Override != nil {
		set["PhaseOverrideChecklistID"] = change.Override.ChecklistID
		set["PhaseOverrideSetBy"] = change.Override.SetBy
		set["PhaseOverrideSetAt"] = change.Override.SetAt
	}
	// UpdateAt is left alone: concurrent task changes are unaffected by a phase change and must not
	// be told the run changed.
	if _, err = s.store.execBuilder(tx, sq.Update("IR_Incident").SetMap(set).Where(sq.Eq{"ID": change.PlaybookRunID})); err != nil {
		return nil, errors.Wrapf(err, "failed to record the phases of run with id '%s'", change.PlaybookRunID)
	}

	created := make([]app.TimelineEvent, 0, len(change.Events))
	if len(change.Events) > 0 {
		headSeq, headHash, lockErr := s.lockTimelineHead(tx, change.PlaybookRunID)
		if lockErr != nil {
			return nil, lockErr
		}
		insert := sq.Insert("IR_TimelineEvent").
			Columns("ID", "IncidentID", "CreateAt", "DeleteAt", "EventAt", "EventType", "Summary", "Details", "PostID", "SubjectUserID", "CreatorUserID", "ChainSeq", "PrevHash", "Hash")
		for _, event := range change.Events {
			if event.EventType == "" {
				return nil, errors.New("needs event type")
			}
			event.ID = model.NewId()
			event.PlaybookRunID = change.PlaybookRunID
			if event.CreateAt == 0 {
				event.CreateAt = model.GetMillis()
			}
			app.ChainTimelineEvent(&event, headSeq, headHash)
			headSeq, headHash = event.ChainSeq, event.Hash
			insert = insert.Values(event.ID, event.PlaybookRunID, event.CreateAt, event.DeleteAt, event.EventAt, string(event.EventType), event.Summary, event.Details, event.PostID, event.SubjectUserID, event.CreatorUserID, event.ChainSeq, event.PrevHash, event.Hash)
			created = append(created, event)
		}
		if _, err = s.store.execBuilder(tx, insert); err != nil {
			return nil, errors.Wrapf(err, "failed to insert the phase events of run with id '%s'", change.PlaybookRunID)
		}
		if err = s.setTimelineHead(tx, change.PlaybookRunID, headSeq, headHash); err != nil {
			return nil, err
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, errors.Wrap(err, "could not commit transaction")
	}
	return created, nil
}

// GetChecklistItemStateChangesForRuns returns the state changes of each of the given runs, oldest
// first, keyed by run ID.
func (s *playbookRunStore) GetChecklistItemStateChangesForRuns(playbookRunIDs []string) (map[string][]app.ChecklistItemStateChange, error) {
	byRun := make(map[string][]app.ChecklistItemStateChange, len(playbookRunIDs))
	if len(playbookRunIDs) == 0 {
		return byRun, nil
	}

	changes, err := s.selectChecklistItemStateChanges(sq.Eq{"RunID": playbookRunIDs})
	if err != nil {
		return nil, errors.Wrap(err, "failed to get checklist item state changes for runs")
	}
	for _, change := range changes {
		byRun[change.RunID] = append(byRun[change.RunID], change)
	}
	return byRun, nil
}

func (s *playbookRunStore) UpdateStatus(statusPost *app.SQLStatusPost) error {
	if statusPost == nil {
		return errors.New("status post is nil")
	}
	if statusPost.PlaybookRunID == "" {
		return errors.New("needs playbook run ID")
	}
	if statusPost.PostID == "" {
		return errors.New("needs post ID")
	}

	if _, err := s.store.execBuilder(s.store.db, sq.
		Insert("IR_StatusPosts").
		SetMap(map[string]interface{}{
			"IncidentID": statusPost.PlaybookRunID,
			"PostID":     statusPost.PostID,
		})); err != nil {
		return errors.Wrap(err, "failed to add new status post")
	}

	return nil
}

func (s *playbookRunStore) FinishPlaybookRun(playbookRunID string, endAt int64) error {
	if _, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_Incident").
		SetMap(map[string]interface{}{
			"CurrentStatus": app.StatusFinished,
			"EndAt":         endAt,
			"UpdateAt":      endAt,
		}).
		Where(sq.Eq{"ID": playbookRunID}),
	); err != nil {
		return errors.Wrapf(err, "failed to finish run for id '%s'", playbookRunID)
	}

	return nil
}

func (s *playbookRunStore) RestorePlaybookRun(playbookRunID string, restoredAt int64) error {
	if _, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_Incident").
		SetMap(map[string]interface{}{
			"CurrentStatus":      app.StatusInProgress,
			"EndAt":              0,
			"LastStatusUpdateAt": restoredAt,
			"UpdateAt":           restoredAt,
		}).
		Where(sq.Eq{"ID": playbookRunID})); err != nil {
		return errors.Wrapf(err, "failed to restore run for id '%s'", playbookRunID)
	}

	return nil
}

// BumpRunUpdatedAt updates the UpdateAt timestamp for a playbook run
func (s *playbookRunStore) BumpRunUpdatedAt(playbookRunID string) error {
	if _, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_Incident").
		Set("UpdateAt", nextUpdateAt()).
		Where(sq.Eq{"ID": playbookRunID})); err != nil {
		return errors.Wrapf(err, "failed to bump UpdateAt for playbook run '%s'", playbookRunID)
	}

	return nil
}

// CreateTimelineEvent creates the timeline event
func (s *playbookRunStore) CreateTimelineEvent(event *app.TimelineEvent) (*app.TimelineEvent, error) {
	if event.PlaybookRunID == "" {
		return nil, errors.New("needs playbook run ID")
	}
	if event.EventType == "" {
		return nil, errors.New("needs event type")
	}
	if event.CreateAt == 0 {
		event.CreateAt = model.GetMillis()
	}
	event.ID = model.NewId()

	eventType := string(event.EventType)
	if event.EventType == app.OwnerChanged {
		eventType = legacyEventTypeCommanderChanged
	}

	tx, err := s.store.db.Beginx()
	if err != nil {
		return nil, errors.Wrap(err, "could not begin transaction")
	}
	defer s.store.finalizeTransaction(tx)

	headSeq, headHash, err := s.lockTimelineHead(tx, event.PlaybookRunID)
	if err != nil {
		return nil, err
	}
	app.ChainTimelineEvent(event, headSeq, headHash)

	_, err = s.store.execBuilder(tx, sq.
		Insert("IR_TimelineEvent").
		SetMap(map[string]interface{}{
			"ID":            event.ID,
			"IncidentID":    event.PlaybookRunID,
			"CreateAt":      event.CreateAt,
			"DeleteAt":      event.DeleteAt,
			"EventAt":       event.EventAt,
			"EventType":     eventType,
			"Summary":       event.Summary,
			"Details":       event.Details,
			"PostID":        event.PostID,
			"SubjectUserID": event.SubjectUserID,
			"CreatorUserID": event.CreatorUserID,
			"ChainSeq":      event.ChainSeq,
			"PrevHash":      event.PrevHash,
			"Hash":          event.Hash,
		}))
	if err != nil {
		return nil, errors.Wrap(err, "failed to insert timeline event")
	}
	if err = s.setTimelineHead(tx, event.PlaybookRunID, event.ChainSeq, event.Hash); err != nil {
		return nil, err
	}

	if err = tx.Commit(); err != nil {
		return nil, errors.Wrap(err, "could not commit timeline event")
	}

	return event, nil
}

// lockTimelineHead serializes chain writes for the run until tx ends and returns the chain head
// recorded on the run. The head is read from the run rather than the events, so removed events
// leave a gap instead of being written over.
func (s *playbookRunStore) lockTimelineHead(tx *sqlx.Tx, playbookRunID string) (int64, string, error) {
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext($1))", "IR_TimelineEvent:"+playbookRunID); err != nil {
		return 0, "", errors.Wrap(err, "failed to lock the timeline chain")
	}

	var head struct {
		TimelineHeadSeq  int64
		TimelineHeadHash string
	}
	err := s.store.getBuilder(tx, &head, s.store.builder.
		Select("TimelineHeadSeq", "TimelineHeadHash").
		From("IR_Incident").
		Where(sq.Eq{"ID": playbookRunID}))
	if err == sql.ErrNoRows {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", errors.Wrap(err, "failed to read the timeline chain head")
	}
	return head.TimelineHeadSeq, head.TimelineHeadHash, nil
}

// setTimelineHead records the chain's new head on the run, inside the tx that chained it.
func (s *playbookRunStore) setTimelineHead(tx *sqlx.Tx, playbookRunID string, seq int64, hash string) error {
	_, err := s.store.execBuilder(tx, sq.Update("IR_Incident").
		Set("TimelineHeadSeq", seq).
		Set("TimelineHeadHash", hash).
		Where(sq.Eq{"ID": playbookRunID}))
	return errors.Wrap(err, "failed to record the timeline chain head")
}

// GetTimelineChain returns all of the run's timeline events, deleted ones included.
func (s *playbookRunStore) GetTimelineChain(playbookRunID string) ([]app.TimelineEvent, error) {
	var events []app.TimelineEvent
	err := s.store.selectBuilder(s.store.db, &events, s.timelineEventsSelect.
		Where(sq.Eq{"te.IncidentID": playbookRunID}).
		OrderBy("te.ChainSeq ASC", "te.CreateAt ASC"))
	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrap(err, "failed to get timeline chain")
	}
	return events, nil
}

// GetTimelineChainState returns how many of the run's events predate the hash chain, and the
// chain's recorded head.
func (s *playbookRunStore) GetTimelineChainState(playbookRunID string) (app.TimelineChainState, error) {
	var state app.TimelineChainState
	err := s.store.getBuilder(s.store.db, &state, sq.
		Select("UnchainedTimelineEvents AS UnchainedEvents", "TimelineHeadSeq AS HeadSeq", "TimelineHeadHash AS HeadHash").
		From("IR_Incident").
		Where(sq.Eq{"ID": playbookRunID}))
	if err == sql.ErrNoRows {
		return state, errors.Wrapf(app.ErrNotFound, "playbook run %s not found", playbookRunID)
	}
	if err != nil {
		return state, errors.Wrap(err, "failed to get timeline chain state")
	}
	return state, nil
}

// CreateTimelineReceipt stores the run's current chain head.
func (s *playbookRunStore) CreateTimelineReceipt(receipt app.TimelineReceipt) (*app.TimelineReceipt, error) {
	tx, err := s.store.db.Beginx()
	if err != nil {
		return nil, errors.Wrap(err, "could not begin transaction")
	}
	defer s.store.finalizeTransaction(tx)

	receipt.ChainSeq, receipt.HeadHash, err = s.lockTimelineHead(tx, receipt.PlaybookRunID)
	if err != nil {
		return nil, err
	}
	receipt.ID = model.NewId()
	receipt.CreateAt = model.GetMillis()

	_, err = s.store.execBuilder(tx, sq.
		Insert("IR_TimelineReceipt").
		SetMap(map[string]interface{}{
			"ID":          receipt.ID,
			"RunID":       receipt.PlaybookRunID,
			"Kind":        receipt.Kind,
			"ChainSeq":    receipt.ChainSeq,
			"HeadHash":    receipt.HeadHash,
			"ActorUserID": receipt.ActorUserID,
			"CreateAt":    receipt.CreateAt,
		}))
	if err != nil {
		return nil, errors.Wrap(err, "failed to insert timeline receipt")
	}

	if err = tx.Commit(); err != nil {
		return nil, errors.Wrap(err, "could not commit timeline receipt")
	}
	return &receipt, nil
}

// GetTimelineReceipts returns the run's receipts, oldest first.
func (s *playbookRunStore) GetTimelineReceipts(playbookRunID string) ([]app.TimelineReceipt, error) {
	var receipts []app.TimelineReceipt
	err := s.store.selectBuilder(s.store.db, &receipts, s.store.builder.
		Select("ID", "RunID AS PlaybookRunID", "Kind", "ChainSeq", "HeadHash", "ActorUserID", "CreateAt").
		From("IR_TimelineReceipt").
		Where(sq.Eq{"RunID": playbookRunID}).
		OrderBy("CreateAt ASC"))
	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrap(err, "failed to get timeline receipts")
	}
	return receipts, nil
}

// UpdateTimelineEvent updates (or inserts) the timeline event
func (s *playbookRunStore) UpdateTimelineEvent(event *app.TimelineEvent) error {
	if event.ID == "" {
		return errors.New("needs event ID")
	}
	if event.PlaybookRunID == "" {
		return errors.New("needs playbook run ID")
	}
	if event.EventType == "" {
		return errors.New("needs event type")
	}

	eventType := string(event.EventType)
	if event.EventType == app.OwnerChanged {
		eventType = legacyEventTypeCommanderChanged
	}

	_, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_TimelineEvent").
		SetMap(map[string]interface{}{
			"IncidentID":    event.PlaybookRunID,
			"CreateAt":      event.CreateAt,
			"DeleteAt":      event.DeleteAt,
			"EventAt":       event.EventAt,
			"EventType":     eventType,
			"Summary":       event.Summary,
			"Details":       event.Details,
			"PostID":        event.PostID,
			"SubjectUserID": event.SubjectUserID,
			"CreatorUserID": event.CreatorUserID,
		}).
		Where(sq.Eq{"ID": event.ID}))

	if err != nil {
		return errors.Wrap(err, "failed to update timeline event")
	}

	return nil
}

// GetPlaybookRun gets a playbook run by ID.
func (s *playbookRunStore) GetPlaybookRun(playbookRunID string) (*app.PlaybookRun, error) {
	if playbookRunID == "" {
		return nil, errors.New("ID cannot be empty")
	}

	var rawPlaybookRun sqlPlaybookRun
	err := s.store.getBuilder(s.store.db, &rawPlaybookRun, s.playbookRunSelect.Where(sq.Eq{"i.ID": playbookRunID}))
	if err == sql.ErrNoRows {
		return nil, errors.Wrapf(app.ErrNotFound, "playbook run with id '%s' does not exist", playbookRunID)
	} else if err != nil {
		return nil, errors.Wrapf(err, "failed to get playbook run by id '%s'", playbookRunID)
	}

	playbookRun, err := s.toPlaybookRun(rawPlaybookRun)
	if err != nil {
		return nil, err
	}

	var statusPosts playbookRunStatusPosts

	postInfoSelect := s.statusPostsSelect.
		Where(sq.Eq{"sp.IncidentID": playbookRunID}).
		OrderBy("p.CreateAt")

	err = s.store.selectBuilder(s.store.db, &statusPosts, postInfoSelect)
	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrapf(err, "failed to get playbook run status posts for playbook run with id '%s'", playbookRunID)
	}

	timelineEvents, err := s.getTimelineEventsForPlaybookRun(s.store.db, []string{playbookRunID})
	if err != nil {
		return nil, err
	}

	var metricsData []app.RunMetricData

	err = s.store.selectBuilder(s.store.db, &metricsData, s.metricsDataSelectSingleRun.
		Where(sq.Eq{"IncidentID": playbookRunID}).
		OrderBy("MetricConfigID")) // Entirely for consistency for the tests)

	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrapf(err, "failed to get metrics data for run with id `%s`", playbookRunID)
	}

	for _, p := range statusPosts {
		playbookRun.StatusPosts = append(playbookRun.StatusPosts, p.StatusPost)
	}

	playbookRun.TimelineEvents = append(playbookRun.TimelineEvents, timelineEvents...)
	playbookRun.MetricsData = metricsData

	return playbookRun, nil
}

func (s *playbookRunStore) GetStatusPostsByIDs(playbookRunIDs []string) (map[string][]app.StatusPost, error) {
	statusPosts, err := s.getStatusPostsForPlaybookRun(s.store.db, playbookRunIDs)
	if err != nil {
		return nil, err
	}

	statusPostsByRunID := make(map[string][]app.StatusPost)
	for _, statusPost := range statusPosts {
		statusPostsByRunID[statusPost.PlaybookRunID] = append(statusPostsByRunID[statusPost.PlaybookRunID], statusPost.StatusPost)
	}

	return statusPostsByRunID, nil
}

func (s *playbookRunStore) GetTimelineEventsByIDs(playbookRunIDs []string) ([]app.TimelineEvent, error) {
	return s.getTimelineEventsForPlaybookRun(s.store.db, playbookRunIDs)
}

func (s *playbookRunStore) GetMetricsByIDs(playbookRunIDs []string) (map[string][]app.RunMetricData, error) {
	metrics, err := s.getMetricsForPlaybookRun(s.store.db, playbookRunIDs)
	if err != nil {
		return nil, err
	}

	metricsByIDs := make(map[string][]app.RunMetricData)
	for _, metric := range metrics {
		metricsByIDs[metric.IncidentID] = append(metricsByIDs[metric.IncidentID], app.RunMetricData{MetricConfigID: metric.MetricConfigID, Value: metric.Value})
	}

	return metricsByIDs, nil
}

func (s *playbookRunStore) getStatusPostsForPlaybookRun(q sqlx.Queryer, playbookRunIDs []string) (playbookRunStatusPosts, error) {
	var statusPosts playbookRunStatusPosts
	postInfoSelect := s.statusPostsSelect.
		OrderBy("p.CreateAt").
		Where(sq.Eq{"sp.IncidentID": playbookRunIDs})

	err := s.store.selectBuilder(q, &statusPosts, postInfoSelect)
	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrap(err, "failed to get playbook run status posts")
	}
	return statusPosts, nil
}

func (s *playbookRunStore) getTimelineEventsForPlaybookRun(q sqlx.Queryer, playbookRunIDs []string) ([]app.TimelineEvent, error) {
	var timelineEvents []app.TimelineEvent

	timelineEventsSelect := s.timelineEventsSelect.
		OrderBy("te.EventAt ASC").
		Where(sq.And{sq.Eq{"te.IncidentID": playbookRunIDs}, sq.Eq{"te.DeleteAt": 0}})

	err := s.store.selectBuilder(q, &timelineEvents, timelineEventsSelect)
	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrap(err, "failed to get timelineEvents")
	}

	return timelineEvents, nil
}

func (s *playbookRunStore) getMetricsForPlaybookRun(q sqlx.Queryer, playbookRunIDs []string) ([]sqlRunMetricData, error) {
	var metricsData []sqlRunMetricData

	sqlMetricsDataSelect := s.sqlMetricsDataSelectMultipleRuns.
		Where(sq.Eq{"IncidentID": playbookRunIDs})

	err := s.store.selectBuilder(q, &metricsData, sqlMetricsDataSelect)
	if err != nil && err != sql.ErrNoRows {
		return nil, errors.Wrap(err, "failed to get metricsData")
	}

	return metricsData, nil
}

// GetTimelineEvent returns the timeline event by id for the given playbook run.
func (s *playbookRunStore) GetTimelineEvent(playbookRunID, eventID string) (*app.TimelineEvent, error) {
	var event app.TimelineEvent

	timelineEventSelect := s.timelineEventsSelect.
		Where(sq.And{sq.Eq{"te.IncidentID": playbookRunID}, sq.Eq{"te.ID": eventID}})

	err := s.store.getBuilder(s.store.db, &event, timelineEventSelect)
	if err == sql.ErrNoRows {
		return nil, errors.Wrapf(app.ErrNotFound, "timeline event with id (%s) does not exist for playbook run with id (%s)", eventID, playbookRunID)
	} else if err != nil {
		return nil, errors.Wrapf(err, "failed to get timeline event with id (%s) for playbook run with id (%s)", eventID, playbookRunID)
	}

	return &event, nil
}

// GetPlaybookRunIDsForChannel gets the playbook run IDs list associated with the given channel ID.
func (s *playbookRunStore) GetPlaybookRunIDsForChannel(channelID string) ([]string, error) {
	query := s.queryBuilder.
		Select("i.ID").
		From("IR_Incident i").
		Where(sq.Eq{"i.ChannelID": channelID}).
		Where(sq.Eq{"i.CurrentStatus": app.StatusInProgress}).
		OrderBy("i.CreateAt DESC").
		OrderBy("i.ID")

	var ids []string
	err := s.store.selectBuilder(s.store.db, &ids, query)
	if err == sql.ErrNoRows || len(ids) == 0 {
		return nil, errors.Wrapf(app.ErrNotFound, "channel with id (%s) does not have a playbook run", channelID)
	} else if err != nil {
		return nil, errors.Wrapf(err, "failed to get playbook run by channelID '%s'", channelID)
	}

	return ids, nil
}

// GetHistoricalPlaybookRunParticipantsCount returns the count of all members of a playbook run's channel
// since the beginning of the playbook run.
func (s *playbookRunStore) GetHistoricalPlaybookRunParticipantsCount(channelID string) (int64, error) {
	query := s.queryBuilder.
		Select("COUNT(DISTINCT cmh.UserId)").
		From("ChannelMemberHistory AS cmh").
		Where(sq.Eq{"cmh.ChannelId": channelID})

	var numParticipants int64
	err := s.store.getBuilder(s.store.db, &numParticipants, query)
	if err != nil {
		return 0, errors.Wrap(err, "failed to query database")
	}

	return numParticipants, nil
}

// GetOwners returns the owners of the playbook runs selected by options
func (s *playbookRunStore) GetOwners(requesterInfo app.RequesterInfo, options app.PlaybookRunFilterOptions) ([]app.OwnerInfo, error) {
	permissionsExpr := s.buildPermissionsExpr(requesterInfo)
	teamLimitExpr := buildTeamLimitExpr(requesterInfo, options.TeamID, tableAliasIncident)

	// At the moment, the options only includes teamID
	query := s.queryBuilder.
		Select("DISTINCT u.Id AS UserID", "u.Username", "u.FirstName", "u.LastName", "u.Nickname").
		From("IR_Incident AS i").
		Join("Users AS u ON i.CommanderUserID = u.Id").
		Where(teamLimitExpr).
		Where(permissionsExpr)

	var owners []app.OwnerInfo
	err := s.store.selectBuilder(s.store.db, &owners, query)
	if err != nil {
		return nil, errors.Wrap(err, "failed to query database")
	}

	return owners, nil
}

// NukeDB removes all playbook run related data.
func (s *playbookRunStore) NukeDB() (err error) {
	tx, err := s.store.db.Beginx()
	if err != nil {
		return errors.Wrap(err, "could not begin transaction")
	}
	defer s.store.finalizeTransaction(tx)

	if _, err := tx.Exec("DROP TABLE IF EXISTS IR_Condition, IR_Metric, IR_MetricConfig, IR_PlaybookMember, IR_Run_Participants, IR_PlaybookAutoFollow, IR_StatusPosts, IR_TimelineEvent, IR_Incident, IR_Playbook, IR_System"); err != nil {
		return errors.Wrap(err, "could not delete all IR tables")
	}

	if err := tx.Commit(); err != nil {
		return errors.Wrap(err, "could not commit")
	}

	return s.store.RunMigrations()
}

func (s *playbookRunStore) ChangeCreationDate(playbookRunID string, creationTimestamp time.Time) error {
	updateQuery := s.queryBuilder.Update("IR_Incident").
		Where(sq.Eq{"ID": playbookRunID}).
		Set("CreateAt", model.GetMillisForTime(creationTimestamp)).
		Set("UpdateAt", nextUpdateAt())

	sqlResult, err := s.store.execBuilder(s.store.db, updateQuery)
	if err != nil {
		return errors.Wrapf(err, "unable to execute the update query")
	}

	numRows, err := sqlResult.RowsAffected()
	if err != nil {
		return errors.Wrapf(err, "unable to check how many rows were updated")
	}

	if numRows == 0 {
		return app.ErrNotFound
	}

	return nil
}

func (s *playbookRunStore) GetBroadcastChannelIDsToRootIDs(playbookRunID string) (map[string]string, error) {
	var retAsJSON string
	query := s.store.builder.Select("COALESCE(ChannelIDToRootID, '')").
		From("IR_Incident").
		Where(sq.Eq{"ID": playbookRunID})

	err := s.store.getBuilder(s.store.db, &retAsJSON, query)
	if err == sql.ErrNoRows {
		return nil, errors.Wrapf(app.ErrNotFound, "could not find playbook with id '%s'", playbookRunID)
	} else if err != nil {
		return nil, errors.Wrapf(err, "failed to get channelID to rootID map for playbookRunID '%s'", playbookRunID)
	}

	ret := make(map[string]string)
	if retAsJSON == "" {
		return ret, nil
	}

	if err := json.Unmarshal([]byte(retAsJSON), &ret); err != nil {
		return nil, errors.Wrapf(err, "failed to unmarshal channelID to rootID map for playbookRunID: '%s'", playbookRunID)
	}

	return ret, nil
}

func (s *playbookRunStore) SetBroadcastChannelIDsToRootID(playbookRunID string, channelIDsToRootIDs map[string]string) error {
	data, err := json.Marshal(channelIDsToRootIDs)
	if err != nil {
		return errors.Wrap(err, "failed to marshal channelIDsToRootIDs map")
	}

	_, err = s.store.execBuilder(s.store.db,
		sq.Update("IR_Incident").
			SetMap(map[string]interface{}{
				"ChannelIDToRootID": data,
				"UpdateAt":          nextUpdateAt(),
			}).
			Where(sq.Eq{"ID": playbookRunID}))
	if err != nil {
		return errors.Wrapf(err, "failed to set ChannelIDsToRootID column for playbookRunID '%s'", playbookRunID)
	}

	return nil
}

// runParticipantExpr matches runs where userID is an active participant. It is both the
// ParticipantID filter and the participant permission rule; applyPlaybookRunFilters relies on
// them being identical to skip the permission check. It stays a per-run primary key probe:
// as an IN set it stops being hashed once a user participates in a very large number of runs.
func runParticipantExpr(userID string) sq.Sqlizer {
	return sq.Expr(`EXISTS (
			SELECT 1
				FROM IR_Run_Participants AS rp
				WHERE rp.IncidentID = i.ID
				  AND rp.UserId = ?
				  AND rp.IsParticipant = true
		)`, userID)
}

func (s *playbookRunStore) buildPermissionsExpr(info app.RequesterInfo) sq.Sqlizer {
	if info.IsAdmin {
		return nil
	}

	participantExpr := runParticipantExpr(info.UserID)

	// Guests must be participants
	if info.IsGuest {
		return participantExpr
	}

	// 1. Is the user a participant of the run?
	// 2. Is the playbook open to everyone on the team, or is the user a member of the playbook?
	//    If so, they have permission to view the run.
	// 3. For channelChecklists (runs without a playbook), is the user a member of the channel?
	return sq.Or{
		participantExpr,
		sq.Expr(`(
			(i.PlaybookID != '' AND i.PlaybookID IS NOT NULL) AND i.PlaybookID IN (
				SELECT ID FROM IR_Playbook WHERE Public
				UNION
				SELECT PlaybookID FROM IR_PlaybookMember WHERE MemberID = ?
			)
		)`, info.UserID),
		// Restricted to channels hosting a checklist so the set stays small (and hashed) even
		// for accounts that belong to a very large number of channels.
		sq.Expr(`(
			(i.RunType = ? AND (i.PlaybookID = '' OR i.PlaybookID IS NULL)) AND i.ChannelID IN (
				SELECT cm.ChannelId
					FROM ChannelMembers AS cm
					JOIN IR_Incident AS ci ON ci.ChannelID = cm.ChannelId
					WHERE cm.UserId = ?
					  AND ci.RunType = ?
					  AND (ci.PlaybookID = '' OR ci.PlaybookID IS NULL)
			)
		)`, app.RunTypeChannelChecklist, info.UserID, app.RunTypeChannelChecklist),
	}
}

// Table alias constants - these are the only allowed values for buildTeamLimitExpr
const (
	tableAliasIncident = "i"
	tableAliasPlaybook = "p"
)

func buildTeamLimitExpr(info app.RequesterInfo, teamID, tableAlias string) sq.Sqlizer {
	// Use completely static SQL strings to prevent any possibility of SQL injection.
	// Each case returns pre-defined SQL with no string concatenation.
	var filterToSelectedTeam sq.Sqlizer
	var onlyTeamsUserIsAMember sq.Sqlizer
	var isDMGMRun sq.Sqlizer
	var dmgmChannelMembership sq.Sqlizer

	switch tableAlias {
	case tableAliasIncident:
		filterToSelectedTeam = sq.Eq{"i.TeamID": teamID}
		onlyTeamsUserIsAMember = sq.Expr(`
			EXISTS(SELECT 1
						FROM TeamMembers as tm
						WHERE tm.TeamId = i.TeamID
						  AND tm.DeleteAt = 0
						  AND tm.UserId = ?)
			`, info.UserID)
		isDMGMRun = sq.Expr(`(i.TeamID IS NULL OR i.TeamID = '')`)
		dmgmChannelMembership = sq.Expr(`
			EXISTS(SELECT 1
						FROM ChannelMembers as cm
						WHERE cm.ChannelId = i.ChannelID
						  AND cm.UserId = ?)
			`, info.UserID)

	case tableAliasPlaybook:
		filterToSelectedTeam = sq.Eq{"p.TeamID": teamID}
		onlyTeamsUserIsAMember = sq.Expr(`
			EXISTS(SELECT 1
						FROM TeamMembers as tm
						WHERE tm.TeamId = p.TeamID
						  AND tm.DeleteAt = 0
						  AND tm.UserId = ?)
			`, info.UserID)
		// Playbooks don't support DM/GM, so these are not needed
		isDMGMRun = nil
		dmgmChannelMembership = nil

	default:
		panic("invalid table alias for buildTeamLimitExpr")
	}

	if info.IsAdmin {
		if teamID != "" {
			return filterToSelectedTeam
		}
		return nil
	}

	if teamID != "" {
		return sq.And{
			filterToSelectedTeam,
			onlyTeamsUserIsAMember,
		}
	}

	// When no specific team is requested, include runs where:
	// 1. User is a member of the run's team (for team-based runs), OR
	// 2. User is a member of the channel (for DM/GM runs with no team)
	if dmgmChannelMembership != nil {
		return sq.Or{
			onlyTeamsUserIsAMember,
			sq.And{isDMGMRun, dmgmChannelMembership},
		}
	}
	// For playbooks (no channel), just check team membership
	return onlyTeamsUserIsAMember
}

func (s *playbookRunStore) toPlaybookRun(rawPlaybookRun sqlPlaybookRun) (*app.PlaybookRun, error) {
	playbookRun := rawPlaybookRun.PlaybookRun
	if err := json.Unmarshal(rawPlaybookRun.ChecklistsJSON, &playbookRun.Checklists); err != nil {
		return nil, errors.Wrapf(err, "failed to unmarshal checklists json for playbook run id: %s", rawPlaybookRun.ID)
	}

	if len(rawPlaybookRun.CustomPhasesJSON) > 2 {
		if err := json.Unmarshal(rawPlaybookRun.CustomPhasesJSON, &playbookRun.CustomPhases); err != nil {
			return nil, errors.Wrapf(err, "failed to unmarshal custom phases json for playbook run id: %s", rawPlaybookRun.ID)
		}
	}

	if len(rawPlaybookRun.TimingMetricsJSON) > 2 {
		if err := json.Unmarshal(rawPlaybookRun.TimingMetricsJSON, &playbookRun.TimingMetrics); err != nil {
			return nil, errors.Wrapf(err, "failed to unmarshal timing metrics json for playbook run id: %s", rawPlaybookRun.ID)
		}
	}

	if rawPlaybookRun.ConcatenatedDisabledTaskStates != "" {
		playbookRun.DisabledTaskStates = strings.Split(rawPlaybookRun.ConcatenatedDisabledTaskStates, ",")
	}

	playbookRun.InvitedUserIDs = []string(nil)
	if rawPlaybookRun.ConcatenatedInvitedUserIDs != "" {
		playbookRun.InvitedUserIDs = strings.Split(rawPlaybookRun.ConcatenatedInvitedUserIDs, ",")
	}

	playbookRun.InvitedGroupIDs = []string(nil)
	if rawPlaybookRun.ConcatenatedInvitedGroupIDs != "" {
		playbookRun.InvitedGroupIDs = strings.Split(rawPlaybookRun.ConcatenatedInvitedGroupIDs, ",")
	}

	playbookRun.ParticipantIDs = []string(nil)
	if rawPlaybookRun.ConcatenatedParticipantIDs != "" {
		playbookRun.ParticipantIDs = strings.Split(rawPlaybookRun.ConcatenatedParticipantIDs, ",")
	}

	playbookRun.BroadcastChannelIDs = []string(nil)
	if rawPlaybookRun.ConcatenatedBroadcastChannelIDs != "" {
		playbookRun.BroadcastChannelIDs = strings.Split(rawPlaybookRun.ConcatenatedBroadcastChannelIDs, ",")
	}

	playbookRun.WebhookOnCreationURLs = []string(nil)
	if rawPlaybookRun.ConcatenatedWebhookOnCreationURLs != "" {
		playbookRun.WebhookOnCreationURLs = strings.Split(rawPlaybookRun.ConcatenatedWebhookOnCreationURLs, ",")
	}

	playbookRun.WebhookOnStatusUpdateURLs = []string(nil)
	if rawPlaybookRun.ConcatenatedWebhookOnStatusUpdateURLs != "" {
		playbookRun.WebhookOnStatusUpdateURLs = strings.Split(rawPlaybookRun.ConcatenatedWebhookOnStatusUpdateURLs, ",")
	}

	// force false broadcast-on-status-update flags if they have no destinations
	if len(playbookRun.WebhookOnStatusUpdateURLs) == 0 {
		playbookRun.StatusUpdateBroadcastWebhooksEnabled = false
	}
	if len(playbookRun.BroadcastChannelIDs) == 0 {
		playbookRun.StatusUpdateBroadcastChannelsEnabled = false
	}

	// Always compute ItemsOrder fresh from current array state to prevent data inconsistency
	playbookRun.ItemsOrder = playbookRun.GetItemsOrder()
	for i := range playbookRun.Checklists {
		playbookRun.Checklists[i].ItemsOrder = playbookRun.Checklists[i].GetItemsOrder()
	}

	return &playbookRun, nil
}

// GetRunsWithAssignedTasks returns the list of runs that have tasks assigned to userID
func (s *playbookRunStore) GetRunsWithAssignedTasks(userID string) ([]app.AssignedRun, error) {
	var raw []struct {
		app.AssignedRun
		ChecklistsJSON json.RawMessage
	}

	query := s.store.builder.Select("i.ID AS PlaybookRunID", "i.Name", "i.ChecklistsJSON AS ChecklistsJSON").
		From("IR_Incident AS i").
		Where(sq.Eq{"i.CurrentStatus": app.StatusInProgress}).
		OrderBy("i.Name")

	// Use sq.Expr with parameterized query to search for userID in JSON text.
	// Pattern matches "userId" (with quotes) within the JSON to avoid false matches.
	query = query.Where(sq.Expr(`i.ChecklistsJSON::text LIKE '%"' || ? || '"%'`, userID))

	if err := s.store.selectBuilder(s.store.db, &raw, query); err != nil {
		return nil, errors.Wrap(err, "failed to query for assigned tasks")
	}

	var ret []app.AssignedRun
	for _, rawItem := range raw {
		run := rawItem.AssignedRun

		var checklists []app.Checklist
		err := json.Unmarshal(rawItem.ChecklistsJSON, &checklists)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to unmarshal checklists json for playbook run id: %s", rawItem.PlaybookRunID)
		}

		// Check which item(s) have this user as an assignee and add them to the list
		for _, checklist := range checklists {
			for _, item := range checklist.Items {
				if item.AssigneeID == userID && item.State == "" {
					task := app.AssignedTask{
						ChecklistID:    checklist.ID,
						ChecklistTitle: checklist.Title,
						ChecklistItem:  item,
					}
					run.Tasks = append(run.Tasks, task)
				}
			}
		}

		if len(run.Tasks) > 0 {
			ret = append(ret, run)
		}
	}

	return ret, nil
}

// GetParticipatingRuns returns the list of active runs with userID as a participant
func (s *playbookRunStore) GetParticipatingRuns(userID string) ([]app.RunLink, error) {
	membershipClause := s.queryBuilder.
		Select("1").
		Prefix("EXISTS(").
		From("IR_Run_Participants AS rp").
		Where("rp.IncidentID = i.ID").
		Where(sq.Eq{"rp.UserId": userID}).
		Where(sq.Eq{"rp.IsParticipant": true}).
		Suffix(")")

	query := s.store.builder.
		Select("i.ID AS PlaybookRunID", "i.Name").
		From("IR_Incident AS i").
		Where(sq.Eq{"i.CurrentStatus": app.StatusInProgress}).
		Where(membershipClause).
		OrderBy("i.Name")

	var ret []app.RunLink
	if err := s.store.selectBuilder(s.store.db, &ret, query); err != nil {
		return nil, errors.Wrap(err, "failed to query for active runs")
	}

	return ret, nil
}

// GetOverdueUpdateRuns returns runs owned by userID and that have overdue status updates.
func (s *playbookRunStore) GetOverdueUpdateRuns(userID string) ([]app.RunLink, error) {
	// only notify if the user is still a participant
	// in other words: don't notify the commander of an overdue run if they have left the run
	membershipClause := s.queryBuilder.
		Select("1").
		Prefix("EXISTS(").
		From("IR_Run_Participants AS rp").
		Where("rp.IncidentID = i.ID").
		Where(sq.Eq{"rp.UserId": userID}).
		Where(sq.Eq{"rp.IsParticipant": true}).
		Suffix(")")

	query := s.store.builder.
		Select("i.ID AS PlaybookRunID", "i.Name").
		From("IR_Incident AS i").
		Where(sq.Eq{"i.CurrentStatus": app.StatusInProgress}).
		Where(sq.NotEq{"i.PreviousReminder": 0}).
		Where(sq.Eq{"i.CommanderUserId": userID}).
		Where(sq.Eq{"i.StatusUpdateEnabled": true}).
		Where(membershipClause).
		OrderBy("i.Name")

	query = query.Where(sq.Expr("(i.PreviousReminder / 1e6 + i.LastStatusUpdateAt) <= FLOOR(EXTRACT (EPOCH FROM now())::float*1000)"))

	var ret []app.RunLink
	if err := s.store.selectBuilder(s.store.db, &ret, query); err != nil {
		return nil, errors.Wrap(err, "failed to query for active runs")
	}

	return ret, nil
}

func (s *playbookRunStore) Follow(playbookRunID, userID string) error {
	return s.updateFollowing(playbookRunID, userID, true)
}

func (s *playbookRunStore) Unfollow(playbookRunID, userID string) error {
	return s.updateFollowing(playbookRunID, userID, false)
}

func (s *playbookRunStore) UnfollowAllRuns(userID string) error {
	_, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_Run_Participants").
		Set("IsFollower", false).
		Where(sq.Eq{"UserID": userID, "IsFollower": true}))
	if err != nil {
		return errors.Wrapf(err, "failed to remove follower '%s' from all runs", userID)
	}

	return nil
}

func (s *playbookRunStore) updateFollowing(playbookRunID, userID string, isFollowing bool) error {
	_, err := s.store.execBuilder(s.store.db, sq.
		Insert("IR_Run_Participants").
		Columns("IncidentID", "UserID", "IsFollower").
		Values(playbookRunID, userID, isFollowing).
		Suffix("ON CONFLICT (IncidentID,UserID) DO UPDATE SET IsFollower = ?", isFollowing))

	if err != nil {
		return errors.Wrapf(err, "failed to upsert follower '%s' for run '%s'", userID, playbookRunID)
	}

	return nil
}

func (s *playbookRunStore) GetFollowers(playbookRunID string) ([]string, error) {
	query := s.queryBuilder.
		Select("UserID").
		From("IR_Run_Participants").
		Where(sq.And{sq.Eq{"IsFollower": true}, sq.Eq{"IncidentID": playbookRunID}})

	var followers []string
	err := s.store.selectBuilder(s.store.db, &followers, query)
	if err == sql.ErrNoRows {
		return []string{}, nil
	} else if err != nil {
		return nil, errors.Wrapf(err, "failed to get followers for run '%s'", playbookRunID)
	}

	return followers, nil
}

func (s *playbookRunStore) GetFollowersForRuns(playbookRunIDs []string) (map[string][]string, error) {
	result := make(map[string][]string, len(playbookRunIDs))
	if len(playbookRunIDs) == 0 {
		return result, nil
	}

	query := s.queryBuilder.
		Select("IncidentID", "UserID").
		From("IR_Run_Participants").
		Where(sq.And{sq.Eq{"IsFollower": true}, sq.Eq{"IncidentID": playbookRunIDs}})

	var rows []struct {
		IncidentID string
		UserID     string
	}
	if err := s.store.selectBuilder(s.store.db, &rows, query); err != nil {
		return nil, errors.Wrap(err, "failed to get followers for runs")
	}

	for _, row := range rows {
		result[row.IncidentID] = append(result[row.IncidentID], row.UserID)
	}
	return result, nil
}

// Get number of active runs.
func (s *playbookRunStore) GetRunsActiveTotal() (int64, error) {
	var count int64

	query := s.store.builder.
		Select("COUNT(*)").
		From("IR_Incident").
		Where(sq.Eq{"CurrentStatus": app.StatusInProgress})

	if err := s.store.getBuilder(s.store.db, &count, query); err != nil {
		return 0, errors.Wrap(err, "failed to count active runs'")
	}

	return count, nil
}

// GetOverdueUpdateRunsTotal returns number of runs that have overdue status updates.
func (s *playbookRunStore) GetOverdueUpdateRunsTotal() (int64, error) {
	query := s.store.builder.
		Select("COUNT(*)").
		From("IR_Incident").
		Where(sq.Eq{"CurrentStatus": app.StatusInProgress}).
		Where(sq.Eq{"StatusUpdateEnabled": true}).
		Where(sq.NotEq{"PreviousReminder": 0})

	query = query.Where(sq.Expr("(PreviousReminder / 1e6 + LastStatusUpdateAt) <= FLOOR(EXTRACT (EPOCH FROM now())::float*1000)"))

	var count int64
	if err := s.store.getBuilder(s.store.db, &count, query); err != nil {
		return 0, errors.Wrap(err, "failed to count active runs that have overdue status updates")
	}

	return count, nil
}

// GetOverdueRetroRunsTotal returns the number of completed runs without retro and with reminder
func (s *playbookRunStore) GetOverdueRetroRunsTotal() (int64, error) {
	query := s.store.builder.
		Select("COUNT(*)").
		From("IR_Incident").
		Where(sq.Eq{"CurrentStatus": app.StatusFinished}).
		Where(sq.Eq{"RetrospectiveEnabled": true}).
		Where(sq.Eq{"RetrospectivePublishedAt": 0}).
		Where(sq.NotEq{"RetrospectiveReminderIntervalSeconds": 0})

	var count int64
	if err := s.store.getBuilder(s.store.db, &count, query); err != nil {
		return 0, errors.Wrap(err, "failed to count finished runs without retro")
	}

	return count, nil
}

// GetFollowersActiveTotal returns total number of active followers, including duplicates
// if a user is following more than one run, it will be counted multiple times
func (s *playbookRunStore) GetFollowersActiveTotal() (int64, error) {
	var count int64

	query := s.store.builder.
		Select("COUNT(*)").
		From("IR_Run_Participants as rp").
		Join("IR_Incident AS i ON (i.ID = rp.IncidentID)").
		Where(sq.Eq{"rp.IsFollower": true}).
		Where(sq.Eq{"i.CurrentStatus": app.StatusInProgress})

	if err := s.store.getBuilder(s.store.db, &count, query); err != nil {
		return 0, errors.Wrap(err, "failed to count active followers'")
	}

	return count, nil
}

// GetParticipantsActiveTotal returns number of active participants
// if a user is a participant in more than one run they will be counted multiple times
func (s *playbookRunStore) GetParticipantsActiveTotal() (int64, error) {
	var count int64

	query := s.store.builder.
		Select("COUNT(*)").
		From("IR_Run_Participants as rp").
		Join("IR_Incident AS i ON i.ID = rp.IncidentID").
		Where(sq.Eq{"i.CurrentStatus": app.StatusInProgress}).
		Where(sq.Eq{"rp.IsParticipant": true})

	if err := s.store.getBuilder(s.store.db, &count, query); err != nil {
		return 0, errors.Wrap(err, "failed to count active participants")
	}

	return count, nil
}

// GetSchemeRolesForChannel scheme role ids for the channel
func (s *playbookRunStore) GetSchemeRolesForChannel(channelID string) (string, string, string, error) {
	query := s.queryBuilder.
		Select("COALESCE(s.DefaultChannelGuestRole, 'channel_guest') DefaultChannelGuestRole",
			"COALESCE(s.DefaultChannelUserRole, 'channel_user') DefaultChannelUserRole",
			"COALESCE(s.DefaultChannelAdminRole, 'channel_admin') DefaultChannelAdminRole").
		From("Schemes as s").
		Join("Channels AS c ON (c.SchemeId = s.Id)").
		Where(sq.Eq{"c.Id": channelID})

	var scheme model.Scheme
	err := s.store.getBuilder(s.store.db, &scheme, query)

	return scheme.DefaultChannelGuestRole, scheme.DefaultChannelUserRole, scheme.DefaultChannelAdminRole, err
}

// GetSchemeRolesForTeam scheme role ids for the team
func (s *playbookRunStore) GetSchemeRolesForTeam(teamID string) (string, string, string, error) {
	query := s.queryBuilder.
		Select("COALESCE(s.DefaultChannelGuestRole, 'channel_guest') DefaultChannelGuestRole",
			"COALESCE(s.DefaultChannelUserRole, 'channel_user') DefaultChannelUserRole",
			"COALESCE(s.DefaultChannelAdminRole, 'channel_admin') DefaultChannelAdminRole").
		From("Schemes as s").
		Join("Teams AS t ON (t.SchemeId = s.Id)").
		Where(sq.Eq{"t.Id": teamID})

	var scheme model.Scheme
	err := s.store.getBuilder(s.store.db, &scheme, query)

	return scheme.DefaultChannelGuestRole, scheme.DefaultChannelUserRole, scheme.DefaultChannelAdminRole, err
}

// updateRunMetrics updates run metrics values.
func (s *playbookRunStore) updateRunMetrics(q queryExecer, playbookRun app.PlaybookRun) error {
	if len(playbookRun.MetricsData) == 0 {
		return nil
	}

	query := s.queryBuilder.
		Select("ID").
		From("IR_MetricConfig").
		Where(sq.Eq{"DeleteAt": 0})

	if playbookRun.PlaybookID == "" {
		query = query.Where(sq.Eq{"RunID": playbookRun.ID})
	} else {
		query = query.Where(sq.Eq{"PlaybookID": playbookRun.PlaybookID})
	}

	var metricsConfigsIDs []string
	err := s.store.selectBuilder(q, &metricsConfigsIDs, query)
	if err != nil {
		return errors.Wrapf(err, "failed to get metric configs ids for playbook '%s'", playbookRun.PlaybookID)
	}
	validIDs := make(map[string]bool)
	for _, id := range metricsConfigsIDs {
		validIDs[id] = true
	}

	retrospectivePublished := !playbookRun.RetrospectiveWasCanceled && playbookRun.RetrospectivePublishedAt > 0

	for _, m := range playbookRun.MetricsData {
		//do not store if id is not in run's configuration (playbook or standalone run)
		if !validIDs[m.MetricConfigID] {
			continue
		}
		_, err := s.store.execBuilder(q, sq.
			Insert("IR_Metric").
			Columns("IncidentID", "MetricConfigID", "Value", "Published").
			Values(playbookRun.ID, m.MetricConfigID, m.Value, retrospectivePublished).
			Suffix("ON CONFLICT (IncidentID,MetricConfigID) DO UPDATE SET Value = ?, Published = ?", m.Value, retrospectivePublished))
		if err != nil {
			return errors.Wrapf(err, "failed to upsert metric value '%s'", m.MetricConfigID)
		}
	}
	return nil
}

func (s *playbookRunStore) AddParticipants(playbookRunID string, userIDs []string) error {
	return s.updateParticipating(playbookRunID, userIDs, true)
}

func (s *playbookRunStore) RemoveParticipants(playbookRunID string, userIDs []string) error {
	return s.updateParticipating(playbookRunID, userIDs, false)
}

func (s *playbookRunStore) updateParticipating(playbookRunID string, userIDs []string, isParticipating bool) error {
	if len(userIDs) == 0 {
		return nil
	}

	query := sq.
		Insert("IR_Run_Participants").
		Columns("IncidentID", "UserID", "IsParticipant")

	for _, userID := range userIDs {
		query = query.Values(playbookRunID, userID, isParticipating)
	}

	_, err := s.store.execBuilder(
		s.store.db,
		query.Suffix("ON CONFLICT (IncidentID,UserID) DO UPDATE SET IsParticipant = ?", isParticipating),
	)

	if err != nil {
		return errors.Wrapf(err, "failed to upsert participants '%+v' for run '%s'", userIDs, playbookRunID)
	}

	if err = s.touchPlaybookRun(playbookRunID); err != nil {
		return errors.Wrapf(err, "failed to touch playbook run '%s'", playbookRunID)
	}

	return nil
}

func (s *playbookRunStore) touchPlaybookRun(playbookRunID string) error {
	_, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_Incident").
		Set("UpdateAt", nextUpdateAt()).
		Where(sq.Eq{"ID": playbookRunID}))

	return err
}

// GetPlaybookRunIDsForUser returns run ids where user is a participant or is following
func (s *playbookRunStore) GetPlaybookRunIDsForUser(userID string) ([]string, error) {
	requesterInfo := app.RequesterInfo{UserID: userID}
	permissionsExpr := s.buildPermissionsExpr(requesterInfo)
	teamLimitExpr := buildTeamLimitExpr(requesterInfo, "", tableAliasIncident)

	query := s.store.builder.
		Select("i.ID").
		From("IR_Incident AS i").
		Join("IR_Run_Participants AS p ON p.IncidentID = i.ID").
		Where(sq.Or{sq.Eq{"p.IsParticipant": true}, sq.Eq{"p.IsFollower": true}}).
		Where(sq.Eq{"p.UserID": strings.ToLower(userID)}).
		Where(teamLimitExpr).
		Where(permissionsExpr)

	var ids []string
	if err := s.store.selectBuilder(s.store.db, &ids, query); err != nil {
		return nil, errors.Wrap(err, "failed to query for playbook runs")
	}
	return ids, nil
}

func (s *playbookRunStore) GraphqlUpdate(id string, setmap map[string]interface{}) error {
	if id == "" {
		return errors.New("id should not be empty")
	}

	_, err := s.store.execBuilder(s.store.db, sq.
		Update("IR_Incident").
		SetMap(setmap).
		Where(sq.Eq{"ID": id}))

	if err != nil {
		return errors.Wrapf(err, "failed to update playbook run with id '%s'", id)
	}

	return nil
}

func toSQLPlaybookRun(playbookRun app.PlaybookRun) (*sqlPlaybookRun, error) {
	checklistsJSON, err := checklistsToJSON(playbookRun.Checklists)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal checklist json for playbook run id '%s'", playbookRun.ID)
	}

	if len(checklistsJSON) > maxJSONLength {
		return nil, errors.Errorf("checklist json for playbook run id '%s' is too long (max %d)", playbookRun.ID, maxJSONLength)
	}

	timingMetricsJSON, err := timingMetricsToJSON(playbookRun.TimingMetrics)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal timing metrics for playbook run id '%s'", playbookRun.ID)
	}

	customPhasesJSON, err := customPhasesToJSON(playbookRun.CustomPhases)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal custom phases for playbook run id '%s'", playbookRun.ID)
	}

	return &sqlPlaybookRun{
		PlaybookRun:                           playbookRun,
		ChecklistsJSON:                        checklistsJSON,
		TimingMetricsJSON:                     timingMetricsJSON,
		CustomPhasesJSON:                      customPhasesJSON,
		ConcatenatedInvitedUserIDs:            strings.Join(playbookRun.InvitedUserIDs, ","),
		ConcatenatedDisabledTaskStates:        strings.Join(playbookRun.DisabledTaskStates, ","),
		ConcatenatedInvitedGroupIDs:           strings.Join(playbookRun.InvitedGroupIDs, ","),
		ConcatenatedBroadcastChannelIDs:       strings.Join(playbookRun.BroadcastChannelIDs, ","),
		ConcatenatedWebhookOnCreationURLs:     strings.Join(playbookRun.WebhookOnCreationURLs, ","),
		ConcatenatedWebhookOnStatusUpdateURLs: strings.Join(playbookRun.WebhookOnStatusUpdateURLs, ","),
	}, nil
}

// populateChecklistIDs returns a cloned slice with ids entered for checklists and checklist items.
func populateChecklistIDs(checklists []app.Checklist) []app.Checklist {
	if len(checklists) == 0 {
		return nil
	}

	newChecklists := make([]app.Checklist, len(checklists))
	for i, c := range checklists {
		newChecklists[i] = c.Clone()
		if newChecklists[i].ID == "" {
			newChecklists[i].ID = model.NewId()
		}
		for j, item := range newChecklists[i].Items {
			if item.ID == "" {
				newChecklists[i].Items[j].ID = model.NewId()
			}
		}

		// Always compute ItemsOrder fresh from current items to prevent data inconsistency
		newChecklists[i].ItemsOrder = newChecklists[i].GetItemsOrder()
	}

	return newChecklists
}

// A playbook run needs to assign unique ids to its checklist items
func checklistsToJSON(checklists []app.Checklist) (json.RawMessage, error) {
	checklistsJSON, err := json.Marshal(checklists)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal checklist json")
	}

	return checklistsJSON, nil
}

func addStatusPostsToPlaybookRuns(statusIDs playbookRunStatusPosts, playbookRuns []app.PlaybookRun) {
	iToPosts := make(map[string][]app.StatusPost)
	for _, p := range statusIDs {
		iToPosts[p.PlaybookRunID] = append(iToPosts[p.PlaybookRunID], p.StatusPost)
	}
	for i, playbookRun := range playbookRuns {
		playbookRuns[i].StatusPosts = iToPosts[playbookRun.ID]
	}
}

func addTimelineEventsToPlaybookRuns(timelineEvents []app.TimelineEvent, playbookRuns []app.PlaybookRun) {
	iToTe := make(map[string][]app.TimelineEvent)
	for _, te := range timelineEvents {
		iToTe[te.PlaybookRunID] = append(iToTe[te.PlaybookRunID], te)
	}
	for i, playbookRun := range playbookRuns {
		playbookRuns[i].TimelineEvents = iToTe[playbookRun.ID]
	}
}

func addMetricsToPlaybookRuns(metrics []sqlRunMetricData, playbookRuns []app.PlaybookRun) {
	playbookRunToMetrics := make(map[string][]app.RunMetricData)
	for _, metric := range metrics {
		playbookRunToMetrics[metric.IncidentID] = append(playbookRunToMetrics[metric.IncidentID],
			app.RunMetricData{
				MetricConfigID: metric.MetricConfigID,
				Value:          metric.Value,
			})
	}

	for i, run := range playbookRuns {
		playbookRuns[i].MetricsData = playbookRunToMetrics[run.ID]
	}
}

// queryActiveBetweenTimes will modify the query only if one (or both) of start and end are non-zero.
// If both are non-zero, return the playbook runs active between those two times.
// If start is zero, return the playbook run active before the end (not active after the end).
// If end is zero, return the playbook run active after start.
func queryActiveBetweenTimes(query sq.SelectBuilder, start int64, end int64) sq.SelectBuilder {
	if start > 0 && end > 0 {
		return queryActive(query, start, end)
	} else if start > 0 {
		return queryActive(query, start, model.GetMillis())
	} else if end > 0 {
		return queryActive(query, 0, end)
	}

	// both were zero, don't apply a filter:
	return query
}

func queryActive(query sq.SelectBuilder, start int64, end int64) sq.SelectBuilder {
	return query.Where(
		sq.And{
			sq.Or{
				sq.GtOrEq{"i.EndAt": start},
				sq.Eq{"i.EndAt": 0},
			},
			sq.Lt{"i.CreateAt": end},
		})
}

// queryStartedBetweenTimes will modify the query only if one (or both) of start and end are non-zero.
// If both are non-zero, return the playbook runs started between those two times.
// If start is zero, return the playbook run started before the end
// If end is zero, return the playbook run started after start.
func queryStartedBetweenTimes(query sq.SelectBuilder, start int64, end int64) sq.SelectBuilder {
	if start > 0 && end > 0 {
		return queryStarted(query, start, end)
	} else if start > 0 {
		return queryStarted(query, start, model.GetMillis())
	} else if end > 0 {
		return queryStarted(query, 0, end)
	}

	// both were zero, don't apply a filter:
	return query
}

func queryStarted(query sq.SelectBuilder, start int64, end int64) sq.SelectBuilder {
	return query.Where(
		sq.And{
			sq.GtOrEq{"i.CreateAt": start},
			sq.Lt{"i.CreateAt": end},
		})
}

// nextUpdateAt moves a run's UpdateAt forward even within the same millisecond, so writers that
// compare it against a loaded run always see that the run changed.
func nextUpdateAt() sq.Sqlizer {
	return sq.Expr("GREATEST(UpdateAt + 1, ?)", model.GetMillis())
}
