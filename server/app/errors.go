// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import "github.com/pkg/errors"

// ErrNotFound used when an entity is not found.
var ErrNotFound = errors.New("not found")

// ErrNoPermissions if the error is caused by the user not having permissions
var ErrNoPermissions = errors.New("does not have permissions")

// ErrOwnerGroupOnlyAction is returned when an action is blocked because the playbook's
// OwnerGroupOnlyActions flag is set and the requesting user is not the run owner or an admin.
// It wraps ErrNoPermissions so callers checking errors.Is(err, ErrNoPermissions) still match.
var ErrOwnerGroupOnlyAction = errors.Wrap(ErrNoPermissions, "action restricted to run owner or admin")

// ErrAssigneeOnlyComplete is returned when a checklist item is locked so only its assignee can complete it.
var ErrAssigneeOnlyComplete = errors.Wrap(ErrNoPermissions, "only the assignee can complete this task")

// ErrAssigneeOnlyChangeAssignee is returned when a locked checklist item's assignee (or lock)
// may only be changed by the assignee or the run owner.
var ErrAssigneeOnlyChangeAssignee = errors.Wrap(ErrNoPermissions, "only the assignee or run owner can change the assignee of this task")

// ErrAssigneeRequiredForLock is returned when enabling assignee-only completion without an assignee.
var ErrAssigneeRequiredForLock = errors.New("assign someone before locking this task")

// ErrLicensedFeature if the error is caused by the server not having the needed license for the feature
var ErrLicensedFeature = errors.New("not covered by current server license")

// ErrChannelDisplayNameInvalid is used when a channel name is too long.
var ErrChannelDisplayNameInvalid = errors.New("channel name is invalid or too long")

// ErrPlaybookRunNotActive occurs when trying to run a command on a playbook run that has ended.
var ErrPlaybookRunNotActive = errors.New("already ended")

// ErrPlaybookRunActive occurs when trying to run a command on a playbook run that is active.
var ErrPlaybookRunActive = errors.New("already active")

// ErrMalformedPlaybookRun occurs when a playbook run is not valid.
var ErrMalformedPlaybookRun = errors.New("malformed")

// ErrPlaybookRunChanged occurs when a playbook run was updated after it was loaded for a change.
var ErrPlaybookRunChanged = errors.New("playbook run changed since it was loaded")

// ErrMalformedCondition occurs when a condition is not valid.
var ErrMalformedCondition = errors.New("malformed condition")

// ErrDuplicateEntry occurs when failing to insert because the entry already existed.
var ErrDuplicateEntry = errors.New("duplicate entry")

// ErrPropertyFieldInUse occurs when trying to delete a property field that is referenced by conditions.
var ErrPropertyFieldInUse = errors.New("property field is in use")

// ErrPropertyOptionsInUse occurs when trying to remove property options that are referenced by conditions.
var ErrPropertyOptionsInUse = errors.New("property options are in use")

// ErrPropertyFieldTypeChangeNotAllowed occurs when trying to change the type of a property field that is referenced by conditions.
var ErrPropertyFieldTypeChangeNotAllowed = errors.New("property field type change not allowed")

// ErrReservedPropertyFieldName occurs when trying to create or update a property field with a reserved name.
var ErrReservedPropertyFieldName = errors.New("reserved property field name")

// ErrInternalPrecondition occurs when a caller skipped a mandatory setup step; maps to HTTP 500.
var ErrInternalPrecondition = errors.New("internal precondition violated")

// ErrPropertyFieldNotOnRun occurs when a property field does not belong to the specified run.
var ErrPropertyFieldNotOnRun = errors.New("property field does not belong to run")

// ErrPhasesNotEnabled occurs when a phase is set on a run that does not use its task lists as phases.
var ErrPhasesNotEnabled = errors.New("phases are not enabled for this run")

// ErrPhaseNotFound occurs when a phase is set to a task list the run does not have.
var ErrPhaseNotFound = errors.New("phase not found")

// ErrPhasesReorder occurs when reordering the task lists of a run that uses them as phases.
var ErrPhasesReorder = errors.New("the task lists of a run that uses phases cannot be reordered")

// ErrPhaseTransition occurs when a phase change does not make sense, such as moving past the last
// phase or finishing a phase that has not started.
var ErrPhaseTransition = errors.New("invalid phase change")

// ErrPhaseEventNotDeletable occurs when deleting a phase event, which the run's phases are read from.
var ErrPhaseEventNotDeletable = errors.New("phase events cannot be deleted")

// ErrPhasePinned occurs when removing the task list a person set the run's current phase to.
var ErrPhasePinned = errors.New("the run's current phase is set to this task list")

// ErrInvalidOwner occurs when the proposed new owner is not a member of the run's team or channel.
var ErrInvalidOwner = errors.New("invalid owner")

// ErrChannelArchived occurs when trying to modify a run whose linked channel has been archived.
var ErrChannelArchived = errors.New("channel is archived")

// ErrSlashCommandVariable occurs when a checklist slash command's variables cannot be substituted safely.
// The wrapped message is safe to show to the user; it names the variable and the rule, never the value.
var ErrSlashCommandVariable = errors.New("invalid slash command variable")

// ErrChecklistJSONTooLong occurs when checklist JSON exceeds the stored size limit.
var ErrChecklistJSONTooLong = errors.New("checklist json too long")
