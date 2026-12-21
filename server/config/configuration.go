// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package config

// Configuration captures the plugin's external configuration as exposed in the Mattermost server
// configuration, as well as values computed from the configuration. Any public fields will be
// deserialized from the Mattermost server configuration in OnConfigurationChange.
//
// As plugins are inherently concurrent (hooks being called asynchronously), and the plugin
// configuration can change at any time, access to the configuration must be synchronized. The
// strategy used in this plugin is to guard a pointer to the configuration, and clone the entire
// struct whenever it changes. You may replace this with whatever strategy you choose.
//
// If you add non-reference types to your configuration struct, be sure to rewrite Clone as a deep
// copy appropriate for your types.
type Configuration struct {
	// BotUserID used to post messages.
	BotUserID string

	EnableTeamsTabApp    bool   `json:"enableteamstabapp"`
	TeamsTabAppTenantIDs string `json:"teamstabapptenantids"`
	TeamsTabAppBotUserID string

	// EnableIncrementalUpdates controls whether the server sends incremental WebSocket updates
	// instead of full playbook run objects. When enabled, the server compares previous and current
	// states to determine what fields changed and only sends those changes.
	// Defaults to true (see plugin.json): incremental updates avoid broken syncing on large
	// playbook run updates, and the feature has been stable since its July 2025 release.
	EnableIncrementalUpdates bool `json:"enableincrementalupdates"`

	// EnableExperimentalFeatures controls whether experimental features are enabled in the plugin.
	// These features may have in-progress UI, bugs, and other issues.
	EnableExperimentalFeatures bool `json:"enableexperimentalfeatures"`

	// BetaFeatures holds individual beta feature toggles (task requirements, etc.).
	// Stored as a JSON object in plugin settings; disabled by default.
	BetaFeatures BetaFeaturesConfig `json:"betafeatures"`

	// ExposeMCPExternal controls whether the Playbooks MCP tools may be exposed
	// through the Agents plugin's external MCP endpoint.
	ExposeMCPExternal bool `json:"exposemcpexternal"`

	// ReportTemplates is a JSON array of report.Template.
	ReportTemplates string `json:"reporttemplates"`
}

// BetaFeaturesConfig stores per-feature beta toggles from the System Console accordion.
type BetaFeaturesConfig struct {
	TaskRequirements bool `json:"task_requirements"`
	// Reports enables exporting runs as HTML, Markdown or PDF.
	Reports bool `json:"reports"`
}

// Clone shallow copies the configuration. Your implementation may require a deep copy if
// your configuration has reference types.
func (c *Configuration) Clone() *Configuration {
	var clone = *c
	return &clone
}

func (c *Configuration) serialize() map[string]any {
	ret := make(map[string]any)
	// Keys with a plugin.json settings_schema entry MUST match the key the
	// System Console saves, or the console's copy and this one become duplicate
	// keys. See reconcileLegacyConfigKeys. BotUserID/TeamsTabAppBotUserID have no
	// schema entry.
	ret["BotUserID"] = c.BotUserID
	ret["enableTeamsTabApp"] = c.EnableTeamsTabApp
	ret["teamsTabAppTenantIDs"] = c.TeamsTabAppTenantIDs
	ret["TeamsTabAppBotUserID"] = c.TeamsTabAppBotUserID
	ret["enableincrementalupdates"] = c.EnableIncrementalUpdates
	ret["EnableExperimentalFeatures"] = c.EnableExperimentalFeatures
	// The console saves the BetaFeatures setting under its lowercased key.
	// Store it as a plain map so SavePluginConfig can gob-encode it across
	// plugin RPC without registering a custom type.
	ret["betafeatures"] = map[string]any{
		"task_requirements": c.BetaFeatures.TaskRequirements,
		"reports":           c.BetaFeatures.Reports,
	}
	ret["ExposeMCPExternal"] = c.ExposeMCPExternal
	ret["ReportTemplates"] = c.ReportTemplates
	return ret
}
