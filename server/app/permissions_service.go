// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package app

import (
	"reflect"
	"slices"
	"sync"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	"github.com/mattermost/mattermost-plugin-playbooks/server/config"
)

type LicenseChecker interface {
	PlaybookAllowed(isPlaybookPublic bool) bool
	RetrospectiveAllowed() bool
	TimelineAllowed() bool
	StatsAllowed() bool
	ChecklistItemDueDateAllowed() bool
	PlaybookAttributesAllowed() bool
	ConditionalPlaybooksAllowed() bool
}

type PermissionsService struct {
	playbookService PlaybookService
	runService      PlaybookRunService
	pluginAPI       *pluginapi.Client
	configService   config.Service
	licenseChecker  LicenseChecker
}

func NewPermissionsService(
	playbookService PlaybookService,
	runService PlaybookRunService,
	pluginAPI *pluginapi.Client,
	configService config.Service,
	licenseChecker LicenseChecker,
) *PermissionsService {
	return &PermissionsService{
		playbookService,
		runService,
		pluginAPI,
		configService,
		licenseChecker,
	}
}

func (p *PermissionsService) PlaybookIsPublic(playbook Playbook) bool {
	return playbook.Public
}

// teamPermCache memoizes HasPermissionToTeam lookups for the duration of a single operation.
// A given (userID, teamID, permission) is otherwise re-evaluated several times while checking
// one user's run access, and FilterRunViewers repeats that work for every channel member. A nil
// cache disables memoization and reads through to the plugin API on every call.
type teamPermCache map[string]bool

func (p *PermissionsService) hasPermissionToTeam(cache teamPermCache, userID, teamID string, permission *model.Permission) bool {
	if cache == nil {
		return p.pluginAPI.User.HasPermissionToTeam(userID, teamID, permission)
	}

	key := userID + "\x1f" + teamID + "\x1f" + permission.Id
	if allowed, ok := cache[key]; ok {
		return allowed
	}

	allowed := p.pluginAPI.User.HasPermissionToTeam(userID, teamID, permission)
	cache[key] = allowed
	return allowed
}

func (p *PermissionsService) getPlaybookRole(userID string, playbook Playbook) []string {
	return p.getPlaybookRoleCached(nil, userID, playbook)
}

func (p *PermissionsService) getPlaybookRoleCached(cache teamPermCache, userID string, playbook Playbook) []string {
	if !p.canViewTeamCached(cache, userID, playbook.TeamID) {
		return []string{}
	}

	for _, member := range playbook.Members {
		if member.UserID == userID {
			return member.SchemeRoles
		}
	}

	// Public playbooks
	if playbook.Public {
		// Public playbooks are public to those who can list channels on a team. (Not guests)
		if p.hasPermissionToTeam(cache, userID, playbook.TeamID, model.PermissionListTeamChannels) {
			if playbook.DefaultPlaybookMemberRole == "" {
				return []string{playbook.DefaultPlaybookMemberRole}
			}
			return []string{PlaybookRoleMember}
		}
	}

	return []string{}
}

func (p *PermissionsService) hasPermissionsToPlaybook(userID string, playbook Playbook, permission *model.Permission) bool {
	return p.hasPermissionsToPlaybookCached(nil, userID, playbook, permission)
}

func (p *PermissionsService) hasPermissionsToPlaybookCached(cache teamPermCache, userID string, playbook Playbook, permission *model.Permission) bool {
	// Check at playbook level
	if p.pluginAPI.User.RolesGrantPermission(p.getPlaybookRoleCached(cache, userID, playbook), permission.Id) {
		return true
	}

	// Cascade normally to higher level permissions
	return p.hasPermissionToTeam(cache, userID, playbook.TeamID, permission)
}

func (p *PermissionsService) canViewTeam(userID string, teamID string) bool {
	return p.canViewTeamCached(nil, userID, teamID)
}

func (p *PermissionsService) canViewTeamCached(cache teamPermCache, userID string, teamID string) bool {
	if teamID == "" || userID == "" {
		return false
	}

	return p.hasPermissionToTeam(cache, userID, teamID, model.PermissionViewTeam)
}

func (p *PermissionsService) PlaybookCreate(userID string, playbook Playbook) error {
	if !p.licenseChecker.PlaybookAllowed(p.PlaybookIsPublic(playbook)) {
		return errors.Wrapf(ErrLicensedFeature, "the playbook is not valid with the current license")
	}

	// Check the user has permissions over all broadcast channels
	for _, channelID := range playbook.BroadcastChannelIDs {
		if !p.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionCreatePost) {
			return errors.Errorf("user `%s` does not have permission to create posts in channel `%s`", userID, channelID)
		}
	}

	// Check all invited users have permissions to the team.
	for _, userID := range playbook.InvitedUserIDs {
		if !p.pluginAPI.User.HasPermissionToTeam(userID, playbook.TeamID, model.PermissionViewTeam) {
			return errors.Errorf(
				"invited user `%s` does not have permission to playbook's team `%s`",
				userID,
				playbook.TeamID,
			)
		}
	}

	// Respect setting for not allowing mentions of a group.
	for _, groupID := range playbook.InvitedGroupIDs {
		group, err := p.pluginAPI.Group.Get(groupID)
		if err != nil {
			return errors.Wrap(err, "invalid group")
		}

		if !group.AllowReference {
			return errors.Errorf(
				"group `%s` does not allow references",
				groupID,
			)
		}
	}

	// Check general permissions
	permission := model.PermissionPrivatePlaybookCreate
	if p.PlaybookIsPublic(playbook) {
		permission = model.PermissionPublicPlaybookCreate
	}

	if p.pluginAPI.User.HasPermissionToTeam(userID, playbook.TeamID, permission) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to create playbook", userID)
}

// PlaybookCreateWithMembers authorizes a client-supplied members list on playbook creation with
// the same rules the update path applies: the list is diffed against the membership the server
// assigns by default (the creator as sole admin) and checked by noAddedMembersWithoutPermission.
//
// Members, SchemeRoles and the DefaultPlaybook*Role fields all come from the request body and are
// read by getPlaybookRole, so the permission scope is built from the team's scheme rather than
// from the submitted playbook.
func (p *PermissionsService) PlaybookCreateWithMembers(userID string, playbook Playbook) error {
	if len(playbook.Members) == 0 {
		return nil
	}

	// No more than the server's own default: equivalent to omitting the list.
	if isSelfOnlyDefaultMembership(userID, playbook.Members) {
		return nil
	}

	schemeRoles, err := p.playbookService.GetTeamPlaybookSchemeRoles(playbook.TeamID)
	if err != nil {
		return errors.Wrapf(err, "unable to resolve playbook scheme roles for team `%s`", playbook.TeamID)
	}

	defaultMembers := []PlaybookMember{{
		UserID:      userID,
		Roles:       []string{PlaybookRoleMember, PlaybookRoleAdmin},
		SchemeRoles: []string{schemeRoles.AdminRole, schemeRoles.MemberRole},
	}}

	permCheckPlaybook := playbook
	permCheckPlaybook.Members = defaultMembers
	permCheckPlaybook.DefaultPlaybookAdminRole = schemeRoles.AdminRole
	permCheckPlaybook.DefaultPlaybookMemberRole = schemeRoles.MemberRole

	return p.noAddedMembersWithoutPermission(userID, permCheckPlaybook, defaultMembers, playbook.Members)
}

// isSelfOnlyDefaultMembership reports whether members is just the requesting user with either the
// default self-admin roles or a plain playbook_member role.
func isSelfOnlyDefaultMembership(userID string, members []PlaybookMember) bool {
	if len(members) != 1 || members[0].UserID != userID {
		return false
	}

	roles := members[0].Roles
	if len(roles) == 1 && roles[0] == PlaybookRoleMember {
		return true
	}

	if len(roles) == 2 &&
		((roles[0] == PlaybookRoleMember && roles[1] == PlaybookRoleAdmin) ||
			(roles[0] == PlaybookRoleAdmin && roles[1] == PlaybookRoleMember)) {
		return true
	}

	return false
}

func (p *PermissionsService) PlaybookManageProperties(userID string, playbook Playbook) error {
	permission := model.PermissionPrivatePlaybookManageProperties
	if p.PlaybookIsPublic(playbook) {
		permission = model.PermissionPublicPlaybookManageProperties
	}

	if p.hasPermissionsToPlaybook(userID, playbook, permission) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have access to playbook `%s`", userID, playbook.ID)
}

// PlaybookEdit checks whether the user can edit a playbook's configuration.
func (p *PermissionsService) PlaybookEdit(userID string, playbook Playbook) error {
	if !playbook.AdminOnlyEdit {
		return p.PlaybookManageProperties(userID, playbook)
	}
	if IsSystemAdmin(userID, p.pluginAPI) {
		return nil
	}
	if !p.canViewTeam(userID, playbook.TeamID) {
		return errors.Wrapf(ErrNoPermissions, "user %s cannot edit playbook %s: no team access", userID, playbook.ID)
	}
	if p.IsPlaybookAdmin(userID, playbook) {
		return nil
	}
	return errors.Wrapf(ErrNoPermissions, "user %s cannot edit playbook %s (admin-only)", userID, playbook.ID)
}

// IsPlaybookAdmin reports whether the user holds the playbook's admin role.
// Uses DefaultPlaybookAdminRole when set, falling back to PlaybookRoleAdmin.
// Returns false if the user is not an active member of the playbook's team,
// even if their playbook membership record carries the admin role.
func (p *PermissionsService) IsPlaybookAdmin(userID string, playbook Playbook) bool {
	adminRole := playbook.DefaultPlaybookAdminRole
	if adminRole == "" {
		adminRole = PlaybookRoleAdmin
	}
	return slices.Contains(p.getPlaybookRole(userID, playbook), adminRole)
}

// PlaybookManageConditions returns an error if the user cannot manage conditions for the playbook
func (p *PermissionsService) PlaybookManageConditions(userID string, playbook Playbook) error {
	if !p.licenseChecker.ConditionalPlaybooksAllowed() {
		return errors.Wrapf(ErrLicensedFeature, "conditional playbooks feature is not covered by current server license")
	}

	return p.PlaybookEdit(userID, playbook)
}

// PlaybookViewConditions returns an error if the user cannot view conditions for the playbook
func (p *PermissionsService) PlaybookViewConditions(userID string, playbookID string) error {
	if !p.licenseChecker.ConditionalPlaybooksAllowed() {
		return errors.Wrapf(ErrLicensedFeature, "conditional playbooks feature is not covered by current server license")
	}

	return p.PlaybookView(userID, playbookID)
}

// RunViewConditions returns an error if the user cannot view conditions for the run
func (p *PermissionsService) RunViewConditions(userID string, runID string) error {
	if !p.licenseChecker.ConditionalPlaybooksAllowed() {
		return errors.Wrapf(ErrLicensedFeature, "conditional playbooks feature is not covered by current server license")
	}

	return p.RunView(userID, runID)
}

// PlaybookodifyWithFixes checks both ManageProperties and ManageMembers permissions
// performs permissions checks that can be resolved though modification of the input.
// This function modifies the playbook argument.
func (p *PermissionsService) PlaybookModifyWithFixes(userID string, playbook *Playbook, oldPlaybook Playbook) error {
	if err := p.PlaybookEdit(userID, oldPlaybook); err != nil {
		return err
	}

	// Toggling AdminOnlyEdit changes who can edit the playbook, so the flip itself must be
	// restricted to playbook admins (or system admins) regardless of direction. Without this,
	// a user with PlaybookManageProperties could enable the lock when oldPlaybook.AdminOnlyEdit=false,
	// because PlaybookEdit only enforces the admin-only path against the old state.
	if oldPlaybook.AdminOnlyEdit != playbook.AdminOnlyEdit {
		if !IsSystemAdmin(userID, p.pluginAPI) && !p.IsPlaybookAdmin(userID, oldPlaybook) {
			return errors.Wrapf(ErrNoPermissions, "only a playbook admin can change admin_only_edit on playbook %s", oldPlaybook.ID)
		}
	}

	if err := p.NoAddedBroadcastChannelsWithoutPermission(userID, playbook.BroadcastChannelIDs, oldPlaybook.BroadcastChannelIDs); err != nil {
		return err
	}

	filteredUsers := p.FilterInvitedUserIDs(playbook.InvitedUserIDs, playbook.TeamID)
	playbook.InvitedUserIDs = filteredUsers

	filteredGroups := p.FilterInvitedGroupIDs(playbook.InvitedGroupIDs)
	playbook.InvitedGroupIDs = filteredGroups

	if playbook.DefaultOwnerID != "" {
		if !p.pluginAPI.User.HasPermissionToTeam(playbook.DefaultOwnerID, playbook.TeamID, model.PermissionViewTeam) {
			logrus.WithFields(logrus.Fields{
				"team_id": playbook.TeamID,
				"user_id": playbook.DefaultOwnerID,
			}).Warn("owner is not a member of the playbook's team, disabling default owner")
			playbook.DefaultOwnerID = ""
			playbook.DefaultOwnerEnabled = false
		}
	}

	// Check if we have changed members, if so check that permission.
	if err := p.noAddedMembersWithoutPermission(userID, oldPlaybook, oldPlaybook.Members, playbook.Members); err != nil {
		return err
	}

	// Check if team is being changed
	if oldPlaybook.TeamID != playbook.TeamID {
		// Require ManageMembers permission (since changing teams effectively removes members not in destination team)
		// This is the fix for MM-66474 - prevents privilege escalation when users only have "Manage Playbook Configurations"
		if err := p.PlaybookManageMembers(userID, oldPlaybook); err != nil {
			return errors.Wrap(err, "attempted to change playbook team without manage members permission")
		}

		// Verify user has access to destination team
		if !p.canViewTeam(userID, playbook.TeamID) {
			return errors.Wrapf(ErrNoPermissions, "user `%s` does not have access to destination team `%s`", userID, playbook.TeamID)
		}
	}

	// Check if we have done a public conversion
	if oldPlaybook.Public != playbook.Public {
		if oldPlaybook.Public {
			if err := p.PlaybookMakePrivate(userID, oldPlaybook); err != nil {
				return errors.Wrap(err, "attempted to make playbook private without permissions")
			}
		} else {
			if err := p.PlaybookMakePublic(userID, oldPlaybook); err != nil {
				return errors.Wrap(err, "attempted to make playbook public without permissions")
			}
		}
	}

	// Toggling OwnerGroupOnlyActions changes who can finish/restore/reassign in-flight runs,
	// so it must be restricted to playbook admins (matching the UI gate). PlaybookManageProperties
	// alone is too permissive: any playbook member with that permission could lock or unlock the flag.
	if oldPlaybook.OwnerGroupOnlyActions != playbook.OwnerGroupOnlyActions {
		if !p.IsPlaybookAdmin(userID, oldPlaybook) && !IsSystemAdmin(userID, p.pluginAPI) {
			return errors.Wrapf(ErrNoPermissions, "only a playbook admin can change OwnerGroupOnlyActions")
		}
	}

	if !p.licenseChecker.PlaybookAllowed(p.PlaybookIsPublic(*playbook)) {
		return errors.Wrapf(ErrLicensedFeature, "the playbook is not valid with the current license")
	}

	return nil
}

func (p *PermissionsService) FilterInvitedUserIDs(invitedUserIDs []string, teamID string) []string {
	filteredUsers := []string{}
	for _, userID := range invitedUserIDs {
		if !p.pluginAPI.User.HasPermissionToTeam(userID, teamID, model.PermissionViewTeam) {
			logrus.WithFields(logrus.Fields{
				"team_id": teamID,
				"user_id": userID,
			}).Warn("user does not have permissions to playbook's team, removing from automated invite list")
			continue
		}
		filteredUsers = append(filteredUsers, userID)
	}
	return filteredUsers
}

func (p *PermissionsService) FilterInvitedGroupIDs(invitedGroupIDs []string) []string {
	filteredGroups := []string{}
	for _, groupID := range invitedGroupIDs {
		var group *model.Group
		group, err := p.pluginAPI.Group.Get(groupID)
		if err != nil {
			logrus.WithField("group_id", groupID).Error("failed to query group")
			continue
		}

		if !group.AllowReference {
			logrus.WithField("group_id", groupID).Warn("group does not allow references, removing from automated invite list")
			continue
		}

		filteredGroups = append(filteredGroups, groupID)
	}
	return filteredGroups
}

func (p *PermissionsService) DeletePlaybook(userID string, playbook Playbook) error {
	return p.PlaybookEdit(userID, playbook)
}

func (p *PermissionsService) NoAddedBroadcastChannelsWithoutPermission(userID string, broadcastChannelIDs, oldBroadcastChannelIDs []string) error {
	oldChannelsSet := make(map[string]bool)
	for _, channelID := range oldBroadcastChannelIDs {
		oldChannelsSet[channelID] = true
	}

	for _, channelID := range broadcastChannelIDs {
		if !oldChannelsSet[channelID] &&
			!p.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionCreatePost) {
			return errors.Wrapf(
				ErrNoPermissions,
				"user `%s` does not have permission to create posts in channel `%s`",
				userID,
				channelID,
			)
		}
	}

	return nil
}

// noAddedMembersWithoutPermission checks that changing oldMembers to newMembers is permitted: any
// change to the list requires ManageMembers, and assigning a role other than a plain new
// "playbook_member" additionally requires ManageRoles. permCheckPlaybook resolves the permission
// scope (playbook-level role if it exists, else team-level).
func (p *PermissionsService) noAddedMembersWithoutPermission(userID string, permCheckPlaybook Playbook, oldMembers, newMembers []PlaybookMember) error {
	if (len(oldMembers) == 0 && len(newMembers) == 0) || reflect.DeepEqual(oldMembers, newMembers) {
		return nil
	}

	if err := p.PlaybookManageMembers(userID, permCheckPlaybook); err != nil {
		return errors.Wrap(err, "attempted to modify members without permissions")
	}

	oldMemberRoles := map[string][]string{}
	for _, member := range oldMembers {
		oldMemberRoles[member.UserID] = member.Roles
	}

	// Also need to check if roles changed. If so we need to check manage roles permission.
	for _, member := range newMembers {
		oldRoles, memberExisted := oldMemberRoles[member.UserID]
		userAddedAsMember := !memberExisted && len(member.Roles) == 1 && member.Roles[0] == PlaybookRoleMember
		rolesHaveNotChanged := memberExisted && sameRoleSet(member.Roles, oldRoles)
		if !userAddedAsMember && !rolesHaveNotChanged {
			if err := p.PlaybookManageRoles(userID, permCheckPlaybook); err != nil {
				return errors.Wrap(err, "attempted to modify members without permissions")
			}
			break
		}
	}

	return nil
}

func sameRoleSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}

	leftCopy := append([]string(nil), left...)
	rightCopy := append([]string(nil), right...)
	slices.Sort(leftCopy)
	slices.Sort(rightCopy)

	return slices.Equal(leftCopy, rightCopy)
}

func (p *PermissionsService) PlaybookManageMembers(userID string, playbook Playbook) error {
	permission := model.PermissionPrivatePlaybookManageMembers
	if p.PlaybookIsPublic(playbook) {
		permission = model.PermissionPublicPlaybookManageMembers
	}

	if p.hasPermissionsToPlaybook(userID, playbook, permission) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to manage members for playbook `%s`", userID, playbook.ID)
}

// PlaybookEditMembers authorizes adding or removing a member of a playbook directly (outside a
// playbook update). It requires ManageMembers and, when the playbook is admin-only edit, also
// requires PlaybookEdit (playbook admin or system admin) unless the caller is acting on
// themselves (e.g. joining a public playbook).
func (p *PermissionsService) PlaybookEditMembers(userID string, playbook Playbook, targetUserID string) error {
	if err := p.PlaybookManageMembers(userID, playbook); err != nil {
		return err
	}
	if playbook.AdminOnlyEdit && userID != targetUserID {
		return p.PlaybookEdit(userID, playbook)
	}
	return nil
}

func (p *PermissionsService) PlaybookManageRoles(userID string, playbook Playbook) error {
	permission := model.PermissionPrivatePlaybookManageRoles
	if p.PlaybookIsPublic(playbook) {
		permission = model.PermissionPublicPlaybookManageRoles
	}

	if p.hasPermissionsToPlaybook(userID, playbook, permission) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to manage roles for playbook `%s`", userID, playbook.ID)
}

func (p *PermissionsService) PlaybookView(userID string, playbookID string) error {
	playbook, err := p.playbookService.Get(playbookID)
	if err != nil {
		return errors.Wrapf(err, "Unable to get playbook to determine permissions, playbook id `%s`", playbookID)
	}

	return p.PlaybookViewWithPlaybook(userID, playbook)
}

func (p *PermissionsService) PlaybookList(userID, teamID string) error {
	// Can list playbooks if you are on the team
	if p.canViewTeam(userID, teamID) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to list playbooks for team `%s`", userID, teamID)
}

func (p *PermissionsService) PlaybookViewWithPlaybook(userID string, playbook Playbook) error {
	return p.playbookViewWithPlaybookCached(nil, userID, playbook)
}

func (p *PermissionsService) playbookViewWithPlaybookCached(cache teamPermCache, userID string, playbook Playbook) error {
	noAccessErr := errors.Wrapf(
		ErrNoPermissions,
		"user `%s` to access playbook `%s`",
		userID,
		playbook.ID,
	)

	// Playbooks are tied to teams. You must have permission to the team to have permission to the playbook.
	if !p.canViewTeamCached(cache, userID, playbook.TeamID) {
		return errors.Wrapf(noAccessErr, "no playbook access; no team view permission for team `%s`", playbook.TeamID)
	}

	if p.PlaybookIsPublic(playbook) {
		if p.hasPermissionsToPlaybookCached(cache, userID, playbook, model.PermissionPublicPlaybookView) {
			return nil
		}
	}

	if p.hasPermissionsToPlaybookCached(cache, userID, playbook, model.PermissionPrivatePlaybookView) {
		return nil
	}

	return noAccessErr
}

// FilterPlaybooksByViewPermission returns only the playbooks the user has permission to view.
func (p *PermissionsService) FilterPlaybooksByViewPermission(userID string, playbooks []Playbook) []Playbook {
	filtered := make([]Playbook, 0, len(playbooks))
	for _, playbook := range playbooks {
		if p.PlaybookViewWithPlaybook(userID, playbook) == nil {
			filtered = append(filtered, playbook)
		}
	}
	return filtered
}

func (p *PermissionsService) PlaybookMakePrivate(userID string, playbook Playbook) error {
	if p.hasPermissionsToPlaybook(userID, playbook, model.PermissionPublicPlaybookMakePrivate) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to make playbook `%s` private", userID, playbook.ID)
}

func (p *PermissionsService) PlaybookMakePublic(userID string, playbook Playbook) error {
	if p.hasPermissionsToPlaybook(userID, playbook, model.PermissionPrivatePlaybookMakePublic) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to make playbook `%s` public", userID, playbook.ID)
}

func (p *PermissionsService) RunCreate(userID string, playbook Playbook, targetTeamID string) error {
	if !p.hasPermissionsToPlaybook(userID, playbook, model.PermissionRunCreate) {
		return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to run playbook `%s`", userID, playbook.ID)
	}

	if targetTeamID != "" && targetTeamID != playbook.TeamID {
		if !p.pluginAPI.User.HasPermissionToTeam(userID, targetTeamID, model.PermissionRunCreate) {
			return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to create a run in team `%s`", userID, targetTeamID)
		}
	}

	return nil
}

func (p *PermissionsService) RunManageProperties(userID, runID string) error {
	run, err := p.runService.GetPlaybookRun(runID)
	if err != nil {
		return errors.Wrapf(err, "Unable to get run to determine permissions, run id `%s`", runID)
	}

	return p.runManagePropertiesWithPlaybookRun(userID, run)
}

func (p *PermissionsService) runManagePropertiesWithPlaybookRun(userID string, run *PlaybookRun) error {
	// For DM/GM runs (empty TeamID), skip team check and use channel-based permissions
	if run.TeamID != "" && !p.canViewTeam(userID, run.TeamID) {
		return errors.Wrapf(ErrNoPermissions, "no run access; no team view permission for team `%s`", run.TeamID)
	}

	// For channelChecklists (including DM/GM runs), use channel-based permissions
	if p.isChannelChecklist(run) || run.TeamID == "" {
		// Cannot modify checklists in archived channels
		if p.isChannelArchived(run.ChannelID) {
			return errors.Wrap(ErrNoPermissions, "cannot modify checklist in archived channel")
		}

		// Allow modification if user can post in channel
		if p.pluginAPI.User.HasPermissionToChannel(userID, run.ChannelID, model.PermissionCreatePost) {
			return nil
		}

		return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to modify channelChecklist `%s`", userID, run.ID)
	}

	// For playbook-based runs, use existing logic
	if run.OwnerUserID == userID {
		return nil
	}

	if slices.Contains(run.ParticipantIDs, userID) {
		return nil
	}

	if IsSystemAdmin(userID, p.pluginAPI) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to manage run `%s`", userID, run.ID)
}

func (p *PermissionsService) RunView(userID, runID string) error {
	run, err := p.runService.GetPlaybookRun(runID)
	if err != nil {
		return errors.Wrapf(err, "Unable to get run to determine permissions, run id `%s`", runID)
	}

	return p.runViewWithPlaybook(nil, userID, run, func() (Playbook, error) {
		return p.playbookService.Get(run.PlaybookID)
	})
}

// runViewWithPlaybook checks view access to an already-loaded run. getPlaybook is only called
// for users whose access depends on the parent playbook; callers checking many users against
// the same run should memoize it so the playbook is read at most once. A non-nil cache
// deduplicates the team-permission lookups repeated across those users.
func (p *PermissionsService) runViewWithPlaybook(cache teamPermCache, userID string, run *PlaybookRun, getPlaybook func() (Playbook, error)) error {
	// For DM/GM runs (empty TeamID), skip team check and use channel-based permissions
	if run.TeamID != "" && !p.canViewTeamCached(cache, userID, run.TeamID) {
		return errors.Wrapf(ErrNoPermissions, "no run access; no team view permission for team `%s`", run.TeamID)
	}

	// For channelChecklists (including DM/GM runs), use channel-based permissions
	if p.RunViewIsChannelScoped(run) {
		if p.ChannelContentView(userID, run.ChannelID) == nil {
			return nil
		}

		return errors.Wrapf(ErrNoPermissions, "user `%s` does not have channel access to view channelChecklist `%s`", userID, run.ID)
	}

	// For playbook-based runs, use existing logic
	// Has permission if is the owner of the run
	if run.OwnerUserID == userID {
		return nil
	}

	// Or if is a participant of the run
	if slices.Contains(run.ParticipantIDs, userID) {
		return nil
	}

	// Or has view access to the playbook that created it
	playbook, err := getPlaybook()
	if err != nil {
		return errors.Wrapf(err, "Unable to get playbook to determine permissions, playbook id `%s`", run.PlaybookID)
	}

	return p.playbookViewWithPlaybookCached(cache, userID, playbook)
}

// RunViewIsChannelScoped reports whether access to the run's channel is by itself enough to
// view the run. When it is not, membership of the run's channel says nothing about who may see
// the run's contents.
func (p *PermissionsService) RunViewIsChannelScoped(run *PlaybookRun) bool {
	return p.isChannelChecklist(run) || run.TeamID == ""
}

// FilterRunViewers returns the subset of userIDs allowed to view the run, applying the same
// predicate as RunView. The parent playbook is read at most once for the whole batch, whether
// or not that read succeeds: a run channel can hold thousands of candidates, and retrying a
// failed read per candidate would multiply one bad read across every websocket event. The
// team-permission lookups repeated for each candidate are likewise memoized for the batch.
func (p *PermissionsService) FilterRunViewers(userIDs []string, run *PlaybookRun) []string {
	getPlaybook := sync.OnceValues(func() (Playbook, error) {
		playbook, err := p.playbookService.Get(run.PlaybookID)
		if err != nil {
			// Only the run's owner and participants pass from here on; they need no playbook.
			logrus.WithError(err).WithFields(logrus.Fields{
				"playbook_id":     run.PlaybookID,
				"playbook_run_id": run.ID,
			}).Warn("failed to get playbook while filtering run viewers")
		}

		return playbook, err
	})

	cache := make(teamPermCache)
	viewers := make([]string, 0, len(userIDs))
	for _, userID := range userIDs {
		if p.runViewWithPlaybook(cache, userID, run, getPlaybook) == nil {
			viewers = append(viewers, userID)
		}
	}

	return viewers
}

func (p *PermissionsService) ChannelActionCreate(userID, channelID string) error {
	if IsSystemAdmin(userID, p.pluginAPI) || CanManageChannelProperties(userID, channelID, p.pluginAPI) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to create actions for channel `%s`", userID, channelID)
}

func (p *PermissionsService) ChannelView(userID, channelID string) error {
	return p.ChannelContentView(userID, channelID)
}

// ChannelContentView must guard any path that exposes channel contents (posts, checklists).
// Unlike read_channel, read_channel_content is withheld from delegated admin roles that hold
// read_channel system-wide.
func (p *PermissionsService) ChannelContentView(userID, channelID string) error {
	if p.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionReadChannelContent) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to read content of channel `%s`", userID, channelID)
}

func (p *PermissionsService) ChannelManageMembers(userID, channelID string) error {
	channel, err := p.pluginAPI.Channel.Get(channelID)
	if err != nil {
		return errors.Wrapf(err, "failed to get channel `%s`", channelID)
	}

	permission := model.PermissionManagePublicChannelMembers
	if channel.Type == model.ChannelTypePrivate {
		permission = model.PermissionManagePrivateChannelMembers
	}

	if p.pluginAPI.User.HasPermissionToChannel(userID, channelID, permission) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to manage members of channel `%s`", userID, channelID)
}

func (p *PermissionsService) ChannelActionView(userID, channelID string) error {
	if p.pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionReadChannel) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to view actions for channel `%s`", userID, channelID)
}

func (p *PermissionsService) ChannelActionUpdate(userID, channelID string) error {
	if IsSystemAdmin(userID, p.pluginAPI) || CanManageChannelProperties(userID, channelID, p.pluginAPI) {
		return nil
	}

	return errors.Wrapf(ErrNoPermissions, "user `%s` does not have permission to update actions for channel `%s`", userID, channelID)
}

// IsSystemAdmin returns true if the userID is a system admin
func IsSystemAdmin(userID string, pluginAPI *pluginapi.Client) bool {
	return pluginAPI.User.HasPermissionTo(userID, model.PermissionManageSystem)
}

// CanManageChannelProperties returns true if the userID is allowed to manage the properties of channelID
func CanManageChannelProperties(userID, channelID string, pluginAPI *pluginapi.Client) bool {
	channel, err := pluginAPI.Channel.Get(channelID)
	if err != nil {
		return false
	}

	permission := model.PermissionManagePublicChannelProperties
	if channel.Type == model.ChannelTypePrivate {
		permission = model.PermissionManagePrivateChannelProperties
	}

	return pluginAPI.User.HasPermissionToChannel(userID, channelID, permission)
}

func CanPostToChannel(userID, channelID string, pluginAPI *pluginapi.Client) bool {
	return pluginAPI.User.HasPermissionToChannel(userID, channelID, model.PermissionCreatePost)
}

func IsMemberOfTeam(userID, teamID string, pluginAPI *pluginapi.Client) bool {
	teamMember, err := pluginAPI.Team.GetMember(teamID, userID)
	if err != nil {
		return false
	}

	return teamMember.DeleteAt == 0
}

// RequesterInfo holds the userID and teamID that this request is regarding, and permissions
// for the user making the request
type RequesterInfo struct {
	UserID  string
	TeamID  string
	IsAdmin bool
	IsGuest bool
}

// IsGuest returns true if the userID is a system guest
func IsGuest(userID string, pluginAPI *pluginapi.Client) (bool, error) {
	user, err := pluginAPI.User.Get(userID)
	if err != nil {
		return false, errors.Wrapf(err, "Unable to get user to determine permissions, user id `%s`", userID)
	}

	return user.IsGuest(), nil
}

func GetRequesterInfo(userID string, pluginAPI *pluginapi.Client) (RequesterInfo, error) {
	isAdmin := IsSystemAdmin(userID, pluginAPI)

	isGuest, err := IsGuest(userID, pluginAPI)
	if err != nil {
		return RequesterInfo{}, err
	}

	return RequesterInfo{
		UserID:  userID,
		IsAdmin: isAdmin,
		IsGuest: isGuest,
	}, nil
}

// RunToggleRetrospective checks whether userID can enable or disable the retrospective for runID.
// Only the run owner or a system admin may change this setting. Channel membership is required
// because re-enabling can trigger a bot @channel reminder post.
func (p *PermissionsService) RunToggleRetrospective(userID, runID string) error {
	run, err := p.runService.GetPlaybookRun(runID)
	if err != nil {
		return errors.Wrapf(err, "failed to get run %s for permission check", runID)
	}
	if IsSystemAdmin(userID, p.pluginAPI) {
		return nil
	}
	if p.ChannelContentView(userID, run.ChannelID) != nil {
		return errors.Wrapf(ErrNoPermissions, "user %s does not have channel access to toggle retrospective for run %s", userID, runID)
	}
	if run.OwnerUserID == userID {
		return nil
	}
	return errors.Wrapf(ErrNoPermissions, "only the run owner or a system admin can toggle retrospective for run %s", runID)
}

// isChannelChecklist returns true if the run is a channelChecklist (not created from a playbook)
func (p *PermissionsService) isChannelChecklist(run *PlaybookRun) bool {
	return run.Type == RunTypeChannelChecklist
}

// isChannelArchived returns true if the channel has been archived/deleted
func (p *PermissionsService) isChannelArchived(channelID string) bool {
	channel, err := p.pluginAPI.Channel.Get(channelID)
	if err != nil {
		logrus.WithError(err).WithField("channel_id", channelID).Error("failed to get channel")
		return false
	}
	return channel.DeleteAt > 0
}

// loadRunAndPlaybook loads the run and its associated playbook.
// Returns (run, playbook, error). When the run has no playbook (channel checklist or
// standalone), returns (run, nil, nil).
func (p *PermissionsService) loadRunAndPlaybook(runID string) (*PlaybookRun, *Playbook, error) {
	run, err := p.runService.GetPlaybookRun(runID)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed to get run %s for permission check", runID)
	}
	if p.isChannelChecklist(run) || run.PlaybookID == "" {
		return run, nil, nil
	}
	playbook, err := p.playbookService.Get(run.PlaybookID)
	if err != nil {
		return run, nil, errors.Wrapf(err, "failed to get playbook %s for run %s", run.PlaybookID, runID)
	}
	return run, &playbook, nil
}

// runRequiresOwnerOrAdmin enforces base participant access, then further restricts to the
// run owner or a system admin when OwnerGroupOnlyActions is set on the playbook.
// actionName is used in the denial message (e.g. "finish/restore", "reassign ownership of").
// Returns the loaded run and playbook so callers can reuse them without a second DB round-trip.
// NOTE: OwnerGroupOnlyActions is read from the current playbook state, not from a snapshot at
// run creation time. Toggling OwnerGroupOnlyActions on a playbook immediately affects all existing
// in-progress runs — participants who could previously finish/restore a run will lose that
// ability the moment the flag is enabled, with no per-run grandfathering.
func (p *PermissionsService) runRequiresOwnerOrAdmin(userID, runID, actionName string) (*PlaybookRun, *Playbook, error) {
	run, playbook, err := p.loadRunAndPlaybook(runID)
	if err != nil {
		if run == nil {
			return nil, nil, err
		}
		if !errors.Is(err, ErrNotFound) {
			return run, nil, err
		}
		// Playbook deleted — require team access plus owner or system admin.
		if !p.canViewTeam(userID, run.TeamID) {
			return run, nil, errors.Wrapf(ErrNoPermissions, "no run access; no team view permission for team `%s`", run.TeamID)
		}
		if run.OwnerUserID == userID || IsSystemAdmin(userID, p.pluginAPI) {
			return run, nil, nil
		}
		return run, nil, errors.Wrapf(ErrNoPermissions, "only the run owner or a system admin can %s run %s (playbook deleted)", actionName, runID)
	}
	// Base participant/membership check
	if err := p.runManagePropertiesWithPlaybookRun(userID, run); err != nil {
		return run, playbook, errors.Wrapf(err, "cannot %s run %s", actionName, runID)
	}
	if playbook == nil || !playbook.OwnerGroupOnlyActions { // nil == channel checklist or standalone run
		return run, playbook, nil
	}
	if run.OwnerUserID == userID {
		return run, playbook, nil
	}
	if IsSystemAdmin(userID, p.pluginAPI) {
		logrus.WithFields(logrus.Fields{
			"event":       "system_admin_owner_only_bypass",
			"user_id":     userID,
			"run_id":      run.ID,
			"playbook_id": playbook.ID,
			"action":      actionName,
		}).Warn("system admin performing owner-only action on run they do not own")
		return run, playbook, nil
	}
	return run, playbook, errors.Wrapf(ErrOwnerGroupOnlyAction, "only the run owner or admin can %s run %s", actionName, runID)
}

// RunFinish checks whether userID can finish runID.
// When Playbook.OwnerGroupOnlyActions is set, only the run owner or a system admin can finish the run.
func (p *PermissionsService) RunFinish(userID, runID string) error {
	_, _, err := p.runRequiresOwnerOrAdmin(userID, runID, "finish")
	return err
}

// RunRestore checks whether userID can restore runID.
// Applies the same OwnerGroupOnlyActions gate as RunFinish — only the run owner
// or a system admin can restore when the flag is set.
func (p *PermissionsService) RunRestore(userID, runID string) error {
	_, _, err := p.runRequiresOwnerOrAdmin(userID, runID, "restore")
	return err
}

// RunSetPhase checks whether userID can change the phases of runID: the run owner, an admin of the
// run's playbook, or a system admin, as for the other owner-only run actions. It is the one place to
// change who may do so.
func (p *PermissionsService) RunSetPhase(userID, runID string) error {
	run, playbook, err := p.loadRunAndPlaybook(runID)
	if err != nil && run == nil {
		return err
	}
	if run.OwnerUserID == userID {
		return nil
	}
	if playbook != nil && p.IsPlaybookAdmin(userID, *playbook) {
		return nil
	}
	if IsSystemAdmin(userID, p.pluginAPI) {
		return nil
	}
	return errors.Wrapf(ErrNoPermissions, "only the run owner, a playbook admin or a system admin can set the phase of run %s", runID)
}

// RunChangeOwner checks if the user can change the owner of a run.
// When OwnerGroupOnlyActions is set, playbook admins may change ownership even without
// being a run participant, enabling handoffs when the original owner is unavailable.
func (p *PermissionsService) RunChangeOwner(userID, runID string) error {
	run, playbook, baseErr := p.runRequiresOwnerOrAdmin(userID, runID, "reassign ownership of")
	if baseErr == nil {
		return nil
	}

	if run == nil {
		return baseErr
	}
	// When OwnerGroupOnlyActions is set, playbook admins can reassign ownership even if they
	// are not a run participant — enabling legitimate handoffs when the original owner is unavailable.
	if playbook != nil && playbook.OwnerGroupOnlyActions && p.IsPlaybookAdmin(userID, *playbook) {
		logrus.WithFields(logrus.Fields{
			"event":       "playbook_admin_owner_only_bypass",
			"user_id":     userID,
			"run_id":      runID,
			"playbook_id": playbook.ID,
		}).Warn("playbook admin taking ownership of OwnerGroupOnlyActions run")
		return nil
	}

	return baseErr
}
