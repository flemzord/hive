package client

import (
	"slices"

	"github.com/flemzord/hive/internal/api"
)

// WithoutArchivedAgents projects a state response for CLI and MCP discovery.
// Preserve all notification and message authors, even those outside the roster.
func WithoutArchivedAgents(result api.Result) api.Result {
	archived := map[string]bool{}
	for _, p := range result.Participants {
		if p.OwnerID != "" && p.Presence == "archived" {
			archived[p.ID] = true
		}
	}
	if len(archived) == 0 {
		return result
	}
	result.Participants = slices.DeleteFunc(slices.Clone(result.Participants), func(p api.Participant) bool { return archived[p.ID] })
	omit := func(id string) bool { return archived[id] }
	result.Channels = slices.Clone(result.Channels)
	for i := range result.Channels {
		ch := &result.Channels[i]
		ch.Members = slices.DeleteFunc(slices.Clone(ch.Members), omit)
	}
	return result
}
