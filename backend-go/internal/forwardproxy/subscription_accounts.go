package forwardproxy

import "log"

// Caller holds s.mu; database labels are read afresh so other instances can rename accounts.
func (s *Server) subscriptionAliasMaps() (map[string]string, map[string]string) {
	if !s.subscriptionAliasesInDB {
		return cloneAliasMap(s.codexAccountAliases), map[string]string{}
	}
	aliases, err := s.requestLogManager.SubscriptionAccountAliases()
	if err != nil {
		log.Printf("[fwd-proxy] failed to load account labels: %v", err)
		return map[string]string{}, map[string]string{}
	}
	return SplitSubscriptionAliases(aliases)
}

func SplitSubscriptionAliases(aliases map[string]string) (map[string]string, map[string]string) {
	codexAliases, claudeAliases := map[string]string{}, map[string]string{}
	for key, alias := range aliases {
		if alias == "" {
			continue
		}
		if len(key) > 6 && key[:6] == "codex:" {
			codexAliases[key[6:]] = alias
		}
		if len(key) > 7 && key[:7] == "claude:" {
			claudeAliases[key[7:]] = alias
		}
	}
	return codexAliases, claudeAliases
}
