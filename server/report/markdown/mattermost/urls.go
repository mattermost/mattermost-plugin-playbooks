// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package mattermost

import (
	"net/url"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// PermalinkPostID returns the post a permalink to the site points to, as in
// https://chat.example.com/team/pl/<post ID>, or "" when rawURL isn't one.
func PermalinkPostID(rawURL, siteURL string) string {
	path, ok := sitePath(rawURL, siteURL)
	if !ok {
		return ""
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] != "" && parts[1] == "pl" && model.IsValidId(parts[2]) {
		return parts[2]
	}
	return ""
}

// FileID returns the uploaded file a link to the site's file API points to,
// as in /api/v4/files/<file ID>/preview, or "" when rawURL isn't one.
func FileID(rawURL, siteURL string) string {
	path, ok := sitePath(rawURL, siteURL)
	if !ok {
		return ""
	}
	rest, ok := strings.CutPrefix(path, "/api/v4/files/")
	if !ok {
		return ""
	}
	id, variant, _ := strings.Cut(rest, "/")
	if !model.IsValidId(id) || (variant != "" && variant != "preview" && variant != "thumbnail") {
		return ""
	}
	return id
}

// sitePath returns rawURL's path relative to the site, for a URL on the site
// or a path without a host.
func sitePath(rawURL, siteURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Opaque != "" {
		return "", false
	}
	var sitePrefix string
	if siteURL != "" {
		site, err := url.Parse(siteURL)
		if err != nil {
			return "", false
		}
		sitePrefix = strings.TrimRight(site.Path, "/")
		if u.Host != "" && (!strings.EqualFold(u.Host, site.Host) || u.Scheme != "" && !strings.EqualFold(u.Scheme, site.Scheme)) {
			return "", false
		}
	}
	if u.Host == "" && u.Scheme != "" {
		return "", false
	}
	if u.Host != "" && siteURL == "" {
		return "", false
	}
	path, ok := strings.CutPrefix(u.Path, sitePrefix)
	if !ok || !strings.HasPrefix(path, "/") {
		return "", false
	}
	return path, true
}
