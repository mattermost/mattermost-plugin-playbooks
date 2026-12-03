// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package main

import (
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi"

	"github.com/mattermost/mattermost-plugin-playbooks/server/app"
	"github.com/mattermost/mattermost-plugin-playbooks/server/boardssource"
)

type boardsSourceUsers struct {
	pluginAPI *pluginapi.Client
}

func (u boardsSourceUsers) GetUser(id string) (*model.User, error) {
	return u.pluginAPI.User.Get(id)
}

func (u boardsSourceUsers) RequesterInfo(userID string) (app.RequesterInfo, error) {
	return app.GetRequesterInfo(userID, u.pluginAPI)
}

func (p *Plugin) newBoardsSourceHandler(auditor app.Auditor) *boardssource.Handler {
	return boardssource.NewHandler(boardssource.NewProvider(boardssource.Deps{
		Playbooks:         p.playbookService,
		Runs:              p.playbookRunService,
		Permissions:       p.permissions,
		Properties:        p.propertyService,
		Users:             boardsSourceUsers{pluginAPI: p.pluginAPI},
		AttributesAllowed: p.licenseChecker.PlaybookAttributesAllowed,
		SiteURL:           p.siteURL,
		Auditor:           auditor,
	}))
}

func (p *Plugin) siteURL() string {
	siteURL := p.pluginAPI.Configuration.GetConfig().ServiceSettings.SiteURL
	if siteURL == nil {
		return ""
	}

	return strings.TrimRight(*siteURL, "/")
}
