package handlers

import (
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
)

func resolveOAuthQuotaUpdateContext(upstream *config.UpstreamConfig, logChannelIndex int, logChannelName string) (int, string, string) {
	if upstream == nil {
		return logChannelIndex, "", strings.TrimSpace(logChannelName)
	}

	channelIndex := logChannelIndex
	if channelIndex < 0 {
		channelIndex = upstream.Index
	}

	channelName := strings.TrimSpace(logChannelName)
	if channelName == "" {
		channelName = strings.TrimSpace(upstream.Name)
	}

	return channelIndex, strings.TrimSpace(upstream.ID), channelName
}

func codexOAuthQuotaRefreshContextFromUpstream(
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	logChannelIndex int,
	logChannelName string,
	accessToken string,
	accountID string,
) *codexOAuthQuotaRefreshContext {
	if upstream == nil || upstream.OAuthTokens == nil {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(upstream.ServiceType), "openai-oauth") {
		return nil
	}

	tokens := *upstream.OAuthTokens
	if strings.TrimSpace(accessToken) != "" {
		tokens.AccessToken = accessToken
	}
	if strings.TrimSpace(accountID) != "" {
		tokens.AccountID = accountID
	}

	channelIndex, stableID, channelName := resolveOAuthQuotaUpdateContext(upstream, logChannelIndex, logChannelName)
	return &codexOAuthQuotaRefreshContext{
		cfgManager:   cfgManager,
		tokens:       tokens,
		upstreamName: strings.TrimSpace(upstream.Name),
		channelID:    channelIndex,
		stableID:     stableID,
		channelName:  channelName,
	}
}
