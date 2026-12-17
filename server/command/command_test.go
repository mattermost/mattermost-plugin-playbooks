// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package command

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutocompleteDescriptionMatchesSubcommands(t *testing.T) {
	command := getCommand(false)

	var subcommands []string
	for _, sub := range command.AutocompleteData.SubCommands {
		subcommands = append(subcommands, sub.Trigger)
	}

	advertised := func(desc string) []string {
		list, found := strings.CutPrefix(desc, "Available commands: ")
		require.True(t, found, "unexpected description format: %q", desc)
		return strings.Split(list, ", ")
	}

	require.Equal(t, subcommands, advertised(command.AutoCompleteDesc))
	require.Equal(t, subcommands, advertised(command.AutocompleteData.HelpText))
}
