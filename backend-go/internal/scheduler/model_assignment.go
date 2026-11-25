package scheduler

import (
	"context"
	"fmt"

	"github.com/JillVernus/cc-bridge/internal/config"
)

type modelAssignmentKey struct{}
type modelAssignment struct{ pool, channelID string }

func WithModelAssignment(ctx context.Context, pool, channelID string) context.Context {
	return context.WithValue(ctx, modelAssignmentKey{}, modelAssignment{pool, channelID})
}

func AssignedChannel(ctx context.Context, pool string) string {
	assignment, _ := ctx.Value(modelAssignmentKey{}).(modelAssignment)
	if assignment.pool == pool {
		return assignment.channelID
	}
	return ""
}

// selectAssignedChannel runs before enabled-channel ordering. A failed primary is not retried within this request.
func (s *ChannelScheduler) selectAssignedChannel(ctx context.Context, pool string, failed map[int]bool, allowed []string) (*SelectionResult, error) {
	id := AssignedChannel(ctx, pool)
	if id == "" {
		return nil, nil
	}
	cfg := s.configManager.GetConfig()
	channels := cfg.Upstream
	metrics := s.messagesMetricsManager
	switch pool {
	case "responses":
		channels, metrics = cfg.ResponsesUpstream, s.responsesMetricsManager
	case "gemini":
		channels, metrics = cfg.GeminiUpstream, s.geminiMetricsManager
	case "chat":
		channels, metrics = cfg.ChatUpstream, s.chatMetricsManager
	}
	for i, channel := range channels {
		if channel.ID != id {
			continue
		}
		if len(allowed) > 0 {
			permitted := false
			for _, candidate := range allowed {
				if candidate == id {
					permitted = true
					break
				}
			}
			if !permitted {
				return nil, ErrNoAllowedChannels
			}
		}
		if failed[i] || config.GetChannelStatus(&channel) == "suspended" {
			return nil, nil
		}
		if config.IsCompositeChannel(&channel) {
			return nil, fmt.Errorf("assigned upstream must be a concrete channel")
		}
		if !s.upstreamHasCredentials(&channel, pool == "responses") {
			return nil, fmt.Errorf("assigned upstream has no credentials")
		}
		if s.suspensionChecker != nil {
			if suspended, _, _ := s.suspensionChecker.IsChannelSuspended(i, pool); suspended {
				return nil, nil
			}
		}
		if !cfg.Failover.Enabled && !metrics.IsChannelHealthyByIdentity(i, id) {
			return nil, nil
		}
		channel.Index = i
		return &SelectionResult{Upstream: &channel, ChannelIndex: i, CompositeChannelIndex: -1, FailedChannelKey: i, TargetPool: pool, Reason: "model_assignment"}, nil
	}
	return nil, fmt.Errorf("assigned upstream no longer exists")
}
