package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/session"
)

// ErrNoAllowedChannels is returned when channel permission filtering removes all available channels.
// Handlers should return 403 Forbidden when they receive this error.
var ErrNoAllowedChannels = errors.New("no channels available after permission filtering")

// ErrCompositeNoRouteForModel is returned when a Responses composite channel has no
// rule for the requested model and no fallback rule is configured. Selection stops
// instead of silently falling through to other channels, so the client sees a stable
// rejection. Messages composites keep their historical fall-through behavior.
var ErrCompositeNoRouteForModel = errors.New("composite channel has no route for the requested model")

// ErrCompositeTargetUnavailable is returned when an explicit Responses rule matched but
// the one channel it assigns is unusable — unavailable, denied by the caller's
// permissions, or already failed. Selection stops rather than substituting another
// channel, which is the point of assigning a model to a specific channel.
var ErrCompositeTargetUnavailable = errors.New("composite channel's assigned target is unavailable")

// isTerminalCompositeError reports whether a composite resolution failure must end
// selection instead of letting the request fall through to an unrelated channel.
func isTerminalCompositeError(err error) bool {
	return errors.Is(err, ErrCompositeNoRouteForModel) || errors.Is(err, ErrCompositeTargetUnavailable)
}

// SuspensionChecker interface for checking channel suspension status
type SuspensionChecker interface {
	IsChannelSuspended(channelID int, channelType string) (bool, time.Time, string)
}

type ChannelScheduler struct {
	mu                      sync.RWMutex
	configManager           *config.ConfigManager
	messagesMetricsManager  *metrics.MetricsManager
	responsesMetricsManager *metrics.MetricsManager
	geminiMetricsManager    *metrics.MetricsManager
	chatMetricsManager      *metrics.MetricsManager
	traceAffinity           *session.TraceAffinityManager
	suspensionChecker       SuspensionChecker // For checking quota channel suspension
	modelCooldown           *ModelCooldown    // Channels recently caught substituting a model
	// Round-robin counters for channel-level load balancing
	messagesRoundRobinCounter  int
	responsesRoundRobinCounter int
	geminiRoundRobinCounter    int
	chatRoundRobinCounter      int
}

func NewChannelScheduler(
	cfgManager *config.ConfigManager,
	messagesMetrics *metrics.MetricsManager,
	responsesMetrics *metrics.MetricsManager,
	traceAffinity *session.TraceAffinityManager,
) *ChannelScheduler {
	return &ChannelScheduler{
		configManager:           cfgManager,
		messagesMetricsManager:  messagesMetrics,
		responsesMetricsManager: responsesMetrics,
		geminiMetricsManager:    metrics.NewMetricsManager(), // Create dedicated Gemini metrics
		chatMetricsManager:      metrics.NewMetricsManager(), // Create dedicated Chat metrics
		traceAffinity:           traceAffinity,
		modelCooldown:           NewModelCooldown(),
	}
}

// ModelCooldown exposes the substituted-model cooldown so handlers can record a mismatch
// and the admin API can show and clear what is cooling.
func (s *ChannelScheduler) ModelCooldown() *ModelCooldown {
	return s.modelCooldown
}

// ModelMismatchCooldown is how long a channel is routed around after it answers with a
// model its rule does not accept. Zero — the default — keeps the check working while
// leaving every request free to probe the channel again.
func (s *ChannelScheduler) ModelMismatchCooldown() time.Duration {
	seconds := s.configManager.GetConfig().Failover.ModelMismatchCooldownSeconds
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// SetSuspensionChecker sets the suspension checker (called after requestLogManager is initialized)
func (s *ChannelScheduler) SetSuspensionChecker(checker SuspensionChecker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.suspensionChecker = checker
}

func (s *ChannelScheduler) getMetricsManager(isResponses bool) *metrics.MetricsManager {
	if isResponses {
		return s.responsesMetricsManager
	}
	return s.messagesMetricsManager
}

// isChannelSuspended checks if a quota channel is suspended
// Returns (isSuspended, suspendedUntil, reason)
func (s *ChannelScheduler) isChannelSuspended(channelIndex int, isResponses bool) (bool, time.Time, string) {
	if s.suspensionChecker == nil {
		return false, time.Time{}, ""
	}
	channelType := "messages"
	if isResponses {
		channelType = "responses"
	}
	return s.suspensionChecker.IsChannelSuspended(channelIndex, channelType)
}

// upstreamHasCredentials reports whether the upstream can be used for requests.
// Composite channels are always usable (they route to other channels).
// Regular channels require API keys, except Responses channels of type "openai-oauth" which use OAuth tokens instead.
func (s *ChannelScheduler) upstreamHasCredentials(upstream *config.UpstreamConfig, isResponses bool) bool {
	if upstream == nil {
		return false
	}
	if config.IsCompositeChannel(upstream) {
		return true
	}
	if len(upstream.APIKeys) > 0 {
		return true
	}
	if isResponses && upstream.ServiceType == "openai-oauth" {
		return upstream.OAuthTokens != nil && strings.TrimSpace(upstream.OAuthTokens.AccessToken) != ""
	}
	return false
}

type SelectionResult struct {
	Upstream     *config.UpstreamConfig
	ChannelIndex int
	Reason       string
	TargetPool   string // messages | responses

	// Composite channel fields (populated when routing through a composite channel)
	CompositeUpstream     *config.UpstreamConfig // The composite channel used for routing (nil if direct)
	CompositeChannelIndex int                    // Index of the composite channel (-1 if direct)
	CompositeMapping      *config.CompositeMapping
	ResolvedModel         string // The model name after composite resolution (may be overridden)
	FailoverChain         []config.CompositeTargetRef
	FailoverChainIndex    int // Current position in failover chain (0 = primary, 1+ = failover)
	FailedChannelKey      int // Request-scope failure key (pool-safe for mixed-pool composites)
}

// model: The requested model name (used for composite channel routing)
func (s *ChannelScheduler) SelectChannel(
	ctx context.Context,
	userID string,
	failedChannels map[int]bool,
	isResponses bool,
	allowedChannels []string,
	model string,
) (*SelectionResult, error) {
	return s.selectChannel(ctx, userID, failedChannels, isResponses, allowedChannels, model, true)
}

// SelectChannelDeferredComposite selects a top-level channel without resolving
// composite routing. Transports that learn the requested model only after channel
// selection (the Responses WebSocket) use this and then call ResolveCompositeForModel
// once the first model-bearing request arrives.
func (s *ChannelScheduler) SelectChannelDeferredComposite(
	ctx context.Context,
	userID string,
	failedChannels map[int]bool,
	isResponses bool,
	allowedChannels []string,
) (*SelectionResult, error) {
	return s.selectChannel(ctx, userID, failedChannels, isResponses, allowedChannels, "", false)
}

func (s *ChannelScheduler) selectChannel(
	ctx context.Context,
	userID string,
	failedChannels map[int]bool,
	isResponses bool,
	allowedChannels []string,
	model string,
	resolveComposite bool,
) (*SelectionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pool := "messages"
	if isResponses {
		pool = "responses"
	}
	if selected, err := s.selectAssignedChannel(ctx, pool, failedChannels, allowedChannels); selected != nil || err != nil {
		return selected, err
	}

	activeChannels := s.getActiveChannels(isResponses)
	if len(activeChannels) == 0 {
		return nil, fmt.Errorf("no active channels available")
	}

	// Filter by allowed channels if specified
	if len(allowedChannels) > 0 {
		activeChannels = s.filterByAllowedChannels(activeChannels, allowedChannels)
		if len(activeChannels) == 0 {
			return nil, fmt.Errorf("%w (allowed channels: %v)", ErrNoAllowedChannels, allowedChannels)
		}
	}

	metricsManager := s.getMetricsManager(isResponses)

	cfg := s.configManager.GetConfig()
	useCircuitBreaker := !cfg.Failover.Enabled

	// finalize turns a top-level pick into the final selection: composite channels are
	// resolved to a concrete target unless the caller defers resolution.
	finalize := func(result *SelectionResult) (*SelectionResult, error) {
		if !resolveComposite {
			return deferCompositeResolution(result, model, isResponses), nil
		}
		return s.resolveCompositeChannel(result, model, isResponses, failedChannels, metricsManager, useCircuitBreaker, nil)
	}

	promotedChannel := s.findPromotedChannel(activeChannels, isResponses)
	if promotedChannel != nil && !failedChannels[promotedChannel.Index] {
		if suspended, until, reason := s.isChannelSuspended(promotedChannel.Index, isResponses); suspended {
			log.Printf("⏸️ Promoted channel [%d] %s is suspended (reason: %s, until: %s)", promotedChannel.Index, promotedChannel.Name, reason, until.Format(time.RFC3339))
		} else if !useCircuitBreaker || metricsManager.IsChannelHealthyByIdentity(promotedChannel.Index, promotedChannel.ID) {
			upstream := s.getUpstreamByIndex(promotedChannel.Index, isResponses)
			if s.upstreamHasCredentials(upstream, isResponses) {
				log.Printf("🎉 Selected promoted channel: [%d] %s (user: %s)", promotedChannel.Index, upstream.Name, maskUserID(userID))
				result := &SelectionResult{
					Upstream:     upstream,
					ChannelIndex: promotedChannel.Index,
					Reason:       "promotion_priority",
				}
				resolved, err := finalize(result)
				if err == nil {
					return resolved, nil
				}
				if isTerminalCompositeError(err) {
					return nil, err
				}
				log.Printf("⚠️ [Composite] Failed to resolve promoted channel [%d] %s: %v", promotedChannel.Index, upstream.Name, err)
				failedChannels[promotedChannel.Index] = true
			} else if upstream != nil {
				log.Printf("⚠️ Promoted channel [%d] %s has no credentials; skipping", promotedChannel.Index, upstream.Name)
			}
		} else {
			log.Printf("⚠️ Promoted channel [%d] %s is unhealthy; skipping", promotedChannel.Index, promotedChannel.Name)
		}
	} else if promotedChannel != nil {
		log.Printf("⚠️ Promoted channel [%d] %s already failed in this request; skipping", promotedChannel.Index, promotedChannel.Name)
	}

	if userID != "" {
		if preferredIdx, ok := s.traceAffinity.GetPreferredChannel(userID); ok {
			for _, ch := range activeChannels {
				if ch.Index == preferredIdx && !failedChannels[preferredIdx] {
					if ch.Status != "active" {
						log.Printf("⏸️ Trace-affinity channel [%d] %s status is %s (user: %s)", preferredIdx, ch.Name, ch.Status, maskUserID(userID))
						continue
					}
					if suspended, until, reason := s.isChannelSuspended(preferredIdx, isResponses); suspended {
						log.Printf("⏸️ Trace-affinity channel [%d] %s is suspended (reason: %s, until: %s, user: %s)", preferredIdx, ch.Name, reason, until.Format(time.RFC3339), maskUserID(userID))
						continue
					}
					if !useCircuitBreaker || metricsManager.IsChannelHealthyByIdentity(preferredIdx, ch.ID) {
						upstream := s.getUpstreamByIndex(preferredIdx, isResponses)
						if upstream != nil {
							log.Printf("🎯 Selected trace-affinity channel: [%d] %s (user: %s)", preferredIdx, upstream.Name, maskUserID(userID))
							result := &SelectionResult{
								Upstream:     upstream,
								ChannelIndex: preferredIdx,
								Reason:       "trace_affinity",
							}
							resolved, err := finalize(result)
							if err == nil {
								return resolved, nil
							}
							if isTerminalCompositeError(err) {
								return nil, err
							}
							log.Printf("⚠️ [Composite] Failed to resolve trace affinity channel [%d] %s: %v", preferredIdx, upstream.Name, err)
							failedChannels[preferredIdx] = true
						}
					}
				}
			}
		}
	}

	// 2. Build list of healthy candidate channels
	var healthyCandidates []ChannelInfo
	for _, ch := range activeChannels {
		if failedChannels[ch.Index] {
			continue
		}

		if ch.Status != "active" {
			log.Printf("⏸️ Skipping channel: [%d] %s (status: %s)", ch.Index, ch.Name, ch.Status)
			continue
		}

		if useCircuitBreaker && !metricsManager.IsChannelHealthyByIdentity(ch.Index, ch.ID) {
			log.Printf("⚠️ Skipping unhealthy channel: [%d] %s (failure rate: %.1f%%)",
				ch.Index, ch.Name, metricsManager.CalculateFailureRateByIdentity(ch.Index, ch.ID)*100)
			continue
		}

		if suspended, until, reason := s.isChannelSuspended(ch.Index, isResponses); suspended {
			log.Printf("⏸️ Skipping suspended channel: [%d] %s (reason: %s, until: %s)",
				ch.Index, ch.Name, reason, until.Format(time.RFC3339))
			continue
		}

		upstream := s.getUpstreamByIndex(ch.Index, isResponses)
		if s.upstreamHasCredentials(upstream, isResponses) {
			healthyCandidates = append(healthyCandidates, ch)
		}
	}

	if len(healthyCandidates) == 0 {
		return s.selectFallbackChannel(activeChannels, failedChannels, isResponses, metricsManager, finalize)
	}

	// 3. Apply channel selection strategy
	loadBalanceStrategy := cfg.LoadBalance
	if isResponses {
		loadBalanceStrategy = cfg.ResponsesLoadBalance
	}

	// Order candidates based on strategy
	orderedCandidates := s.orderChannelsByStrategy(healthyCandidates, loadBalanceStrategy, isResponses)

	// Try each candidate in order
	for _, ch := range orderedCandidates {
		upstream := s.getUpstreamByIndex(ch.Index, isResponses)
		if upstream == nil {
			continue
		}

		reason := "priority_order"
		switch loadBalanceStrategy {
		case "round-robin":
			reason = "round_robin"
		case "random":
			reason = "random"
		}

		log.Printf("✅ Selected channel: [%d] %s (reason: %s)", ch.Index, upstream.Name, reason)
		result := &SelectionResult{
			Upstream:     upstream,
			ChannelIndex: ch.Index,
			Reason:       reason,
		}
		resolved, err := finalize(result)
		if err == nil {
			return resolved, nil
		}
		if isTerminalCompositeError(err) {
			return nil, err
		}
		log.Printf("⚠️ [Composite] Failed to resolve channel [%d] %s: %v", ch.Index, upstream.Name, err)
		failedChannels[ch.Index] = true
	}

	return s.selectFallbackChannel(activeChannels, failedChannels, isResponses, metricsManager, finalize)
}

func (s *ChannelScheduler) findPromotedChannel(activeChannels []ChannelInfo, isResponses bool) *ChannelInfo {
	for i := range activeChannels {
		ch := &activeChannels[i]
		if ch.Status != "active" {
			continue
		}
		upstream := s.getUpstreamByIndex(ch.Index, isResponses)
		if upstream != nil {
			if config.IsChannelInPromotion(upstream) {
				log.Printf("🎉 Found promoted channel: [%d] %s (promotionUntil: %v)", ch.Index, upstream.Name, upstream.PromotionUntil)
				return ch
			}
		}
	}
	return nil
}

// orderChannelsByStrategy orders channels based on the load balancing strategy
// - failover: keep priority order (already sorted)
// - round-robin: rotate starting position based on counter
// - random: shuffle the channels
func (s *ChannelScheduler) orderChannelsByStrategy(channels []ChannelInfo, strategy string, isResponses bool) []ChannelInfo {
	if len(channels) <= 1 {
		return channels
	}

	// Make a copy to avoid modifying the original
	result := make([]ChannelInfo, len(channels))
	copy(result, channels)

	switch strategy {
	case "round-robin":
		// Get and increment the counter (need write lock for this)
		// Note: We're already holding RLock, so we need to be careful
		// For simplicity, use atomic-like behavior by reading counter value
		var counter int
		if isResponses {
			counter = s.responsesRoundRobinCounter
			s.responsesRoundRobinCounter++
		} else {
			counter = s.messagesRoundRobinCounter
			s.messagesRoundRobinCounter++
		}
		// Rotate the slice: start from counter % len position
		startIdx := counter % len(result)
		if startIdx > 0 {
			rotated := make([]ChannelInfo, len(result))
			copy(rotated, result[startIdx:])
			copy(rotated[len(result)-startIdx:], result[:startIdx])
			result = rotated
		}
		log.Printf("🔄 Round-robin: counter=%d, startIdx=%d, first=[%d] %s",
			counter, startIdx, result[0].Index, result[0].Name)

	case "random":
		// Shuffle using Fisher-Yates algorithm
		for i := len(result) - 1; i > 0; i-- {
			j := rand.Intn(i + 1)
			result[i], result[j] = result[j], result[i]
		}
		log.Printf("🎲 Random: first=[%d] %s", result[0].Index, result[0].Name)

	default: // "failover" or any other value - keep priority order
		log.Printf("🔀 Failover: first=[%d] %s (priority: %d)", result[0].Index, result[0].Name, result[0].Priority)
	}

	return result
}

// filterByAllowedChannels filters channels to only those in the allowed list (by channel ID)
func (s *ChannelScheduler) filterByAllowedChannels(channels []ChannelInfo, allowed []string) []ChannelInfo {
	if len(allowed) == 0 {
		return channels
	}
	allowedSet := make(map[string]bool)
	for _, id := range allowed {
		allowedSet[id] = true
	}
	var filtered []ChannelInfo
	for _, ch := range channels {
		if allowedSet[ch.ID] {
			filtered = append(filtered, ch)
		}
	}
	return filtered
}

const crossPoolFailedChannelOffset = 1000000

func endpointPool(isResponses bool) string {
	if isResponses {
		return config.CompositeTargetPoolResponses
	}
	return config.CompositeTargetPoolMessages
}

func targetFailureKey(targetPool string, targetIndex int, isResponses bool) int {
	if targetIndex < 0 {
		return targetIndex
	}
	if config.NormalizeCompositeTargetPool(targetPool) == endpointPool(isResponses) {
		return targetIndex
	}
	return crossPoolFailedChannelOffset + targetIndex
}

// CompositeTargetFilter restricts which chain targets a composite may resolve to. It
// receives the target's own pool ("messages" | "responses") because a legacy composite
// may bridge pools, and callers such as API-key ACL checks must apply the permission
// list that belongs to the target's pool rather than the endpoint's.
type CompositeTargetFilter func(target *config.UpstreamConfig, targetPool string) bool

// CombineCompositeTargetFilters returns a filter that accepts a target only when every
// non-nil filter accepts it.
func CombineCompositeTargetFilters(filters ...CompositeTargetFilter) CompositeTargetFilter {
	active := make([]CompositeTargetFilter, 0, len(filters))
	for _, filter := range filters {
		if filter != nil {
			active = append(active, filter)
		}
	}
	if len(active) == 0 {
		return nil
	}
	return func(target *config.UpstreamConfig, targetPool string) bool {
		for _, filter := range active {
			if !filter(target, targetPool) {
				return false
			}
		}
		return true
	}
}

// deferCompositeResolution fills the non-composite selection defaults without
// resolving composite routing, so a caller can resolve it later once the model is
// known. Composite channels are returned as-is.
func deferCompositeResolution(result *SelectionResult, model string, isResponses bool) *SelectionResult {
	if result == nil {
		return nil
	}
	result.CompositeChannelIndex = -1
	result.ResolvedModel = model
	result.TargetPool = endpointPool(isResponses)
	result.FailedChannelKey = targetFailureKey(result.TargetPool, result.ChannelIndex, isResponses)
	return result
}

// ResolveCompositeTarget resolves a composite channel that was picked outside the
// scheduler — single-active-channel mode reads the current upstream directly — using the
// same matching and availability rules as multi-channel selection, so the two paths
// cannot disagree about what a stored rule set means.
func (s *ChannelScheduler) ResolveCompositeTarget(
	composite *config.UpstreamConfig,
	compositeIndex int,
	model string,
	isResponses bool,
	failedChannels map[int]bool,
	targetFilter CompositeTargetFilter,
) (*SelectionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if composite == nil {
		return nil, fmt.Errorf("composite channel is required")
	}
	if failedChannels == nil {
		failedChannels = make(map[int]bool)
	}
	result := &SelectionResult{
		Upstream:              composite,
		ChannelIndex:          compositeIndex,
		Reason:                "single_channel",
		CompositeChannelIndex: -1,
	}
	useCircuitBreaker := !s.configManager.GetConfig().Failover.Enabled
	return s.resolveCompositeChannel(result, model, isResponses, failedChannels, s.getMetricsManager(isResponses), useCircuitBreaker, targetFilter)
}

// ResolveCompositeForModel resolves a deferred composite selection once the model is
// known. Non-composite selections are returned unchanged. targetFilter, when non-nil,
// restricts which chain targets are usable.
func (s *ChannelScheduler) ResolveCompositeForModel(
	result *SelectionResult,
	model string,
	isResponses bool,
	failedChannels map[int]bool,
	targetFilter CompositeTargetFilter,
) (*SelectionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if result == nil || result.Upstream == nil || !config.IsCompositeChannel(result.Upstream) {
		return deferCompositeResolution(result, model, isResponses), nil
	}
	if failedChannels == nil {
		failedChannels = make(map[int]bool)
	}
	useCircuitBreaker := !s.configManager.GetConfig().Failover.Enabled
	return s.resolveCompositeChannel(result, model, isResponses, failedChannels, s.getMetricsManager(isResponses), useCircuitBreaker, targetFilter)
}

// resolveCompositeChannel resolves a composite channel to its target channel based on the model.
// If the selected channel is not composite, it returns the original result unchanged.
// If the selected channel is composite but the target is unavailable, returns an error.
// For composite channels, this finds the first available channel in the failover chain.
func (s *ChannelScheduler) resolveCompositeChannel(
	result *SelectionResult,
	model string,
	isResponses bool,
	failedChannels map[int]bool,
	metricsManager *metrics.MetricsManager,
	useCircuitBreaker bool,
	targetFilter CompositeTargetFilter,
) (*SelectionResult, error) {
	if result == nil || result.Upstream == nil {
		return result, nil
	}

	// Check if this is a composite channel
	if !config.IsCompositeChannel(result.Upstream) {
		// Not composite - return as-is with default composite fields
		return deferCompositeResolution(result, model, isResponses), nil
	}

	// Get all upstreams for resolution
	cfg := s.configManager.GetConfig()

	composite := result.Upstream
	compositeIndex := result.ChannelIndex

	// Find the routing rule for this model
	matchedMapping, matched, explicitRules := config.MatchCompositeMappingForModel(composite, model)
	if !matched {
		if explicitRules {
			// Explicit rule sets reject unmatched models instead of letting the request
			// silently fall through to an unrelated channel.
			return nil, fmt.Errorf("%w: composite channel '%s', model '%s'", ErrCompositeNoRouteForModel, composite.Name, model)
		}
		return nil, fmt.Errorf("composite channel '%s' has no mapping for model '%s'", composite.Name, model)
	}

	// Build the pool-aware target chain: the rule's primary channel followed by the ordered
	// backups it declares. Explicit Responses rules carry backups too, so an unusable target
	// has somewhere to go rather than failing the request outright.
	primaryTarget := config.GetCompositePrimaryTargetRef(matchedMapping)
	fullChain := append(
		[]config.CompositeTargetRef{primaryTarget},
		config.GetCompositeFailoverTargetRefs(matchedMapping)...,
	)

	// Determine resolved model (may be overridden by the rule)
	resolvedModel := config.ResolveResponsesCompositeModel(matchedMapping, model)
	fullChain = s.withoutCoolingTargets(fullChain, resolvedModel)

	// Try each channel in the chain until we find an available one
	// For composite targets, we skip status checks (composite decides routing)
	for chainIdx, targetRef := range fullChain {
		targetPool := config.NormalizeCompositeTargetPool(targetRef.Pool)
		channelID := strings.TrimSpace(targetRef.ChannelID)
		if channelID == "" {
			continue
		}

		var upstreams []config.UpstreamConfig
		if targetPool == config.CompositeTargetPoolResponses {
			upstreams = cfg.ResponsesUpstream
		} else {
			upstreams = cfg.Upstream
		}

		targetIndex := -1
		for j := range upstreams {
			if upstreams[j].ID == channelID {
				targetIndex = j
				break
			}
		}

		if targetIndex < 0 || targetIndex >= len(upstreams) {
			log.Printf("⚠️ [Composite] '%s' → channel ID '%s' (pool: %s) not found, skipping", composite.Name, channelID, targetPool)
			continue
		}

		targetCopy := upstreams[targetIndex]
		target := &targetCopy

		if targetFilter != nil && !targetFilter(target, targetPool) {
			log.Printf("⚠️ [Composite] '%s' → target [%d] '%s' (pool: %s) not usable by this transport, trying next in chain",
				composite.Name, targetIndex, target.Name, targetPool)
			continue
		}

		// For composite channel targets, skip status/suspension/circuit-breaker checks
		// The composite channel decides routing, not the target's status
		if s.isTargetChannelAvailable(target, targetIndex, targetPool, isResponses, failedChannels, metricsManager, useCircuitBreaker, true) {
			reason := result.Reason + "_via_composite"
			if chainIdx > 0 {
				reason = result.Reason + "_via_composite_failover"
			}
			log.Printf("🔀 [Composite] '%s' → target [%d] '%s' (pool: %s) for model '%s' (chain pos: %d, resolved: '%s')",
				composite.Name, targetIndex, target.Name, targetPool, model, chainIdx, resolvedModel)
			return &SelectionResult{
				Upstream:              target,
				ChannelIndex:          targetIndex,
				Reason:                reason,
				TargetPool:            targetPool,
				CompositeUpstream:     composite,
				CompositeChannelIndex: compositeIndex,
				CompositeMapping:      matchedMapping,
				ResolvedModel:         resolvedModel,
				FailoverChain:         fullChain[chainIdx+1:], // Remaining chain for retry
				FailoverChainIndex:    chainIdx,
				FailedChannelKey:      targetFailureKey(targetPool, targetIndex, isResponses),
			}, nil
		}
		log.Printf("⚠️ [Composite] '%s' → target [%d] '%s' (pool: %s) unavailable (no API keys or already failed), trying next in chain",
			composite.Name, targetIndex, target.Name, targetPool)
	}

	if explicitRules {
		// Every channel this rule names — primary and backups alike — is unusable. Stop
		// here: silently answering from an unrelated channel is exactly what an explicit
		// model→channel assignment forbids.
		return nil, fmt.Errorf("%w: composite channel '%s', model '%s'", ErrCompositeTargetUnavailable, composite.Name, model)
	}

	// All channels in chain exhausted
	return nil, fmt.Errorf("composite channel '%s' exhausted all failover channels for model '%s'", composite.Name, model)
}

// withoutCoolingTargets drops chain entries whose channel recently answered this model with
// a substitution — but never all of them. If every entry is cooling the chain is returned
// untouched, so a substitution affecting every target degrades the answer instead of
// failing the request: a weaker answer beats no answer.
func (s *ChannelScheduler) withoutCoolingTargets(chain []config.CompositeTargetRef, model string) []config.CompositeTargetRef {
	if s.modelCooldown == nil || len(chain) <= 1 {
		return chain
	}

	usable := make([]config.CompositeTargetRef, 0, len(chain))
	for _, target := range chain {
		if s.modelCooldown.Cooling(target.ChannelID, model) {
			continue
		}
		usable = append(usable, target)
	}
	if len(usable) == 0 {
		return chain
	}
	return usable
}

// GetNextCompositeFailover returns the next channel in the composite failover chain.
// This is called when the current target fails and we need to try the next one.
//
// A rule that declares no backups has an empty chain here and reports exhaustion
// immediately. Explicit Responses rules arrive with whatever backups their rule declares,
// the same as Messages composites and legacy Responses records.
func (s *ChannelScheduler) GetNextCompositeFailover(
	prevResult *SelectionResult,
	isResponses bool,
	failedChannels map[int]bool,
	metricsManager *metrics.MetricsManager,
	useCircuitBreaker bool,
) (*SelectionResult, error) {
	if prevResult == nil || prevResult.CompositeUpstream == nil {
		return nil, fmt.Errorf("not a composite channel result")
	}

	if len(prevResult.FailoverChain) == 0 {
		return nil, fmt.Errorf("composite failover chain exhausted")
	}

	// Get all upstreams
	cfg := s.configManager.GetConfig()

	composite := prevResult.CompositeUpstream
	compositeIndex := prevResult.CompositeChannelIndex

	// Try remaining channels in the failover chain
	for i, targetRef := range prevResult.FailoverChain {
		targetPool := config.NormalizeCompositeTargetPool(targetRef.Pool)
		channelID := strings.TrimSpace(targetRef.ChannelID)
		if channelID == "" {
			continue
		}

		var upstreams []config.UpstreamConfig
		if targetPool == config.CompositeTargetPoolResponses {
			upstreams = cfg.ResponsesUpstream
		} else {
			upstreams = cfg.Upstream
		}

		targetIndex := -1
		for j := range upstreams {
			if upstreams[j].ID == channelID {
				targetIndex = j
				break
			}
		}

		if targetIndex < 0 || targetIndex >= len(upstreams) {
			continue
		}

		targetCopy := upstreams[targetIndex]
		target := &targetCopy

		// Skip status checks for composite targets
		if s.isTargetChannelAvailable(target, targetIndex, targetPool, isResponses, failedChannels, metricsManager, useCircuitBreaker, true) {
			chainPosition := prevResult.FailoverChainIndex + 1 + i
			log.Printf("🔀 [Composite Failover] '%s' → target [%d] '%s' (pool: %s, chain pos: %d)",
				composite.Name, targetIndex, target.Name, targetPool, chainPosition)
			return &SelectionResult{
				Upstream:              target,
				ChannelIndex:          targetIndex,
				Reason:                "composite_failover",
				TargetPool:            targetPool,
				CompositeUpstream:     composite,
				CompositeChannelIndex: compositeIndex,
				// Same rule, so the accepted-model list and resolved model carry over.
				CompositeMapping:   prevResult.CompositeMapping,
				ResolvedModel:      prevResult.ResolvedModel,
				FailoverChain:      prevResult.FailoverChain[i+1:],
				FailoverChainIndex: chainPosition,
				FailedChannelKey:   targetFailureKey(targetPool, targetIndex, isResponses),
			}, nil
		}
	}

	return nil, fmt.Errorf("composite failover chain exhausted for '%s'", composite.Name)
}

// isTargetChannelAvailable checks if a target channel is available for use
// skipStatusCheck: when true, allows disabled/suspended channels (for composite failover chain)
func (s *ChannelScheduler) isTargetChannelAvailable(
	target *config.UpstreamConfig,
	targetIndex int,
	targetPool string,
	isResponses bool,
	failedChannels map[int]bool,
	metricsManager *metrics.MetricsManager,
	useCircuitBreaker bool,
	skipStatusCheck bool,
) bool {
	// Check if already failed in this request
	if failedChannels[targetFailureKey(targetPool, targetIndex, isResponses)] {
		return false
	}

	targetIsResponses := config.NormalizeCompositeTargetPool(targetPool) == config.CompositeTargetPoolResponses

	// Check status (skip for composite failover chain targets)
	if !skipStatusCheck {
		status := config.GetChannelStatus(target)
		if status != "active" {
			return false
		}
	}

	// Check if suspended (skip for composite failover chain targets)
	if !skipStatusCheck {
		if suspended, _, _ := s.isChannelSuspended(targetIndex, targetIsResponses); suspended {
			return false
		}
	}

	// Check circuit breaker health (skip for composite failover chain targets)
	if !skipStatusCheck && useCircuitBreaker {
		targetMetricsManager := metricsManager
		if targetMetricsManager == nil || targetIsResponses != isResponses {
			targetMetricsManager = s.getMetricsManager(targetIsResponses)
		}
		if targetMetricsManager != nil && !targetMetricsManager.IsChannelHealthyByIdentity(targetIndex, strings.TrimSpace(target.ID)) {
			return false
		}
	}

	// Check if has usable credentials
	if !s.upstreamHasCredentials(target, targetIsResponses) {
		return false
	}

	return true
}

func (s *ChannelScheduler) selectFallbackChannel(
	activeChannels []ChannelInfo,
	failedChannels map[int]bool,
	isResponses bool,
	metricsManager *metrics.MetricsManager,
	finalize func(*SelectionResult) (*SelectionResult, error),
) (*SelectionResult, error) {
	var bestChannel *ChannelInfo
	var bestUpstream *config.UpstreamConfig
	bestFailureRate := float64(2)

	for i := range activeChannels {
		ch := &activeChannels[i]
		if failedChannels[ch.Index] {
			continue
		}
		if ch.Status != "active" {
			continue
		}
		if suspended, _, _ := s.isChannelSuspended(ch.Index, isResponses); suspended {
			continue
		}

		upstream := s.getUpstreamByIndex(ch.Index, isResponses)
		if upstream == nil {
			continue
		}
		if !s.upstreamHasCredentials(upstream, isResponses) {
			continue
		}

		failureRate := metricsManager.CalculateFailureRateByIdentity(ch.Index, ch.ID)
		if failureRate < bestFailureRate {
			bestFailureRate = failureRate
			bestChannel = ch
			bestUpstream = upstream
		}
	}

	if bestChannel != nil && bestUpstream != nil {
		log.Printf("⚠️ Selected fallback channel: [%d] %s (failure rate: %.1f%%)",
			bestChannel.Index, bestUpstream.Name, bestFailureRate*100)
		result := &SelectionResult{
			Upstream:     bestUpstream,
			ChannelIndex: bestChannel.Index,
			Reason:       "fallback",
		}
		resolved, err := finalize(result)
		if err == nil {
			return resolved, nil
		}
		if isTerminalCompositeError(err) {
			return nil, err
		}
		log.Printf("⚠️ [Composite] Failed to resolve fallback channel [%d] %s: %v", bestChannel.Index, bestUpstream.Name, err)
		failedChannels[bestChannel.Index] = true
		// Recursively try to find another fallback
		return s.selectFallbackChannel(activeChannels, failedChannels, isResponses, metricsManager, finalize)
	}

	return nil, fmt.Errorf("all channels are unavailable")
}

type ChannelInfo struct {
	Index    int
	ID       string // Stable channel ID for permission matching
	Name     string
	Priority int
	Status   string
}

func (s *ChannelScheduler) getActiveChannels(isResponses bool) []ChannelInfo {
	cfg := s.configManager.GetConfig()

	var upstreams []config.UpstreamConfig
	if isResponses {
		upstreams = cfg.ResponsesUpstream
	} else {
		upstreams = cfg.Upstream
	}

	var activeChannels []ChannelInfo
	for i, upstream := range upstreams {
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		if status != "disabled" {
			priority := upstream.Priority
			if priority == 0 {
				priority = i
			}

			activeChannels = append(activeChannels, ChannelInfo{
				Index:    i,
				ID:       upstream.ID,
				Name:     upstream.Name,
				Priority: priority,
				Status:   status,
			})
		}
	}

	sort.Slice(activeChannels, func(i, j int) bool {
		return activeChannels[i].Priority < activeChannels[j].Priority
	})

	return activeChannels
}

func (s *ChannelScheduler) getUpstreamByIndex(index int, isResponses bool) *config.UpstreamConfig {
	cfg := s.configManager.GetConfig()

	var upstreams []config.UpstreamConfig
	if isResponses {
		upstreams = cfg.ResponsesUpstream
	} else {
		upstreams = cfg.Upstream
	}

	if index >= 0 && index < len(upstreams) {
		upstream := upstreams[index]
		return &upstream
	}
	return nil
}

func (s *ChannelScheduler) getChannelIdentityByIndex(index int, isResponses bool) (string, string) {
	upstream := s.getUpstreamByIndex(index, isResponses)
	if upstream == nil {
		return "", ""
	}
	return strings.TrimSpace(upstream.ID), strings.TrimSpace(upstream.Name)
}

func (s *ChannelScheduler) getGeminiChannelIdentityByIndex(index int) (string, string) {
	upstream := s.getGeminiUpstreamByIndex(index)
	if upstream == nil {
		return "", ""
	}
	return strings.TrimSpace(upstream.ID), strings.TrimSpace(upstream.Name)
}

func (s *ChannelScheduler) RecordSuccess(channelIndex int, isResponses bool) {
	s.RecordSuccessWithStatus(channelIndex, isResponses, 0)
}

func (s *ChannelScheduler) RecordSuccessWithStatus(channelIndex int, isResponses bool, statusCode int) {
	s.RecordSuccessWithStatusDetail(channelIndex, isResponses, statusCode, "", "")
}

func (s *ChannelScheduler) RecordSuccessWithStatusDetail(channelIndex int, isResponses bool, statusCode int, model, channelName string, routedChannelName ...string) {
	channelID, fallbackName := s.getChannelIdentityByIndex(channelIndex, isResponses)
	ownerName := strings.TrimSpace(channelName)
	if ownerName == "" {
		ownerName = fallbackName
	}
	s.getMetricsManager(isResponses).RecordSuccessWithStatusDetailByIdentity(channelIndex, channelID, statusCode, model, ownerName, routedChannelName...)
}

func (s *ChannelScheduler) RecordFailure(channelIndex int, isResponses bool) {
	s.RecordFailureWithStatus(channelIndex, isResponses, 0)
}

func (s *ChannelScheduler) RecordFailureWithStatus(channelIndex int, isResponses bool, statusCode int) {
	s.RecordFailureWithStatusDetail(channelIndex, isResponses, statusCode, "", "")
}

func (s *ChannelScheduler) RecordFailureWithStatusDetail(channelIndex int, isResponses bool, statusCode int, model, channelName string, routedChannelName ...string) {
	channelID, fallbackName := s.getChannelIdentityByIndex(channelIndex, isResponses)
	ownerName := strings.TrimSpace(channelName)
	if ownerName == "" {
		ownerName = fallbackName
	}
	s.getMetricsManager(isResponses).RecordFailureWithStatusDetailByIdentity(channelIndex, channelID, statusCode, model, ownerName, routedChannelName...)
}

func (s *ChannelScheduler) SetTraceAffinity(userID string, channelIndex int) {
	if userID != "" {
		s.traceAffinity.SetPreferredChannel(userID, channelIndex)
	}
}

func (s *ChannelScheduler) UpdateTraceAffinity(userID string) {
	if userID != "" {
		s.traceAffinity.UpdateLastUsed(userID)
	}
}

func (s *ChannelScheduler) GetMessagesMetricsManager() *metrics.MetricsManager {
	return s.messagesMetricsManager
}

func (s *ChannelScheduler) GetResponsesMetricsManager() *metrics.MetricsManager {
	return s.responsesMetricsManager
}

func (s *ChannelScheduler) GetTraceAffinityManager() *session.TraceAffinityManager {
	return s.traceAffinity
}

func (s *ChannelScheduler) ResetChannelMetrics(channelIndex int, isResponses bool) {
	channelID, _ := s.getChannelIdentityByIndex(channelIndex, isResponses)
	if channelID != "" {
		s.getMetricsManager(isResponses).ResetByIdentity(channelIndex, channelID)
		return
	}
	s.getMetricsManager(isResponses).Reset(channelIndex)
}

func (s *ChannelScheduler) GetActiveChannelCount(isResponses bool) int {
	return len(s.getActiveChannels(isResponses))
}

func (s *ChannelScheduler) IsMultiChannelMode(isResponses bool) bool {
	return s.GetActiveChannelCount(isResponses) > 1
}

// NeedsFailoverRouting reports whether a request must take the failover path. That is the
// case with several channels, and also with a composite as the only active one: its rules
// name backups and accepted models, which only that path honours. A model without a rule has
// neither and stays on the single-channel path, which tells the client so.
func (s *ChannelScheduler) NeedsFailoverRouting(isResponses bool, model string) bool {
	active := s.getActiveChannels(isResponses)
	if len(active) != 1 {
		return len(active) > 1
	}
	upstream := s.getUpstreamByIndex(active[0].Index, isResponses)
	if active[0].Status != "active" || upstream == nil || !config.IsCompositeChannel(upstream) {
		return false
	}
	_, matched, _ := config.MatchCompositeMappingForModel(upstream, model)
	return matched
}

func maskUserID(userID string) string {
	if len(userID) <= 16 {
		return "***"
	}
	return userID[:8] + "***" + userID[len(userID)-4:]
}

// ==================== Gemini Channel Methods ====================

// ChannelInfo for Gemini channels
type GeminiChannelInfo struct {
	Index    int
	Name     string
	Status   string
	Priority int
}

func (s *ChannelScheduler) SelectGeminiChannel(
	ctx context.Context,
	failedChannels map[int]bool,
	allowedChannels []string,
) (*SelectionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if selected, err := s.selectAssignedChannel(ctx, "gemini", failedChannels, allowedChannels); selected != nil || err != nil {
		return selected, err
	}

	// Get active Gemini channels
	activeChannels := s.getActiveGeminiChannels()
	if len(activeChannels) == 0 {
		return nil, fmt.Errorf("no active Gemini channels available")
	}

	// Filter by allowed channels if specified (by channel ID)
	if len(allowedChannels) > 0 {
		allowedSet := make(map[string]bool)
		for _, id := range allowedChannels {
			allowedSet[id] = true
		}
		var filtered []ChannelInfo
		for _, ch := range activeChannels {
			if allowedSet[ch.ID] {
				filtered = append(filtered, ch)
			}
		}
		if len(filtered) == 0 {
			return nil, fmt.Errorf("%w (allowed channels: %v)", ErrNoAllowedChannels, allowedChannels)
		}
		activeChannels = filtered
	}

	// Remove failed channels
	var availableChannels []ChannelInfo
	for _, ch := range activeChannels {
		if !failedChannels[ch.Index] {
			availableChannels = append(availableChannels, ch)
		}
	}
	if len(availableChannels) == 0 {
		return nil, fmt.Errorf("all Gemini channels have failed")
	}

	// Use priority-based selection
	cfg := s.configManager.GetConfig()
	strategy := cfg.GeminiLoadBalance
	if strategy == "" {
		strategy = "failover"
	}
	orderedChannels := s.orderGeminiChannelsByStrategy(availableChannels, strategy)

	// Select first available healthy channel
	for _, ch := range orderedChannels {
		// Check if suspended
		if suspended, _, _ := s.isGeminiChannelSuspended(ch.Index); suspended {
			continue
		}
		// Check if healthy (circuit breaker)
		if !s.geminiMetricsManager.IsChannelHealthyByIdentity(ch.Index, ch.ID) {
			continue
		}
		upstream := s.getGeminiUpstreamByIndex(ch.Index)
		if upstream != nil && len(upstream.APIKeys) > 0 {
			return &SelectionResult{
				Upstream:     upstream,
				ChannelIndex: ch.Index,
				Reason:       "gemini_priority",
			}, nil
		}
	}

	// Fallback: return first available even if unhealthy
	for _, ch := range orderedChannels {
		upstream := s.getGeminiUpstreamByIndex(ch.Index)
		if upstream != nil && len(upstream.APIKeys) > 0 {
			return &SelectionResult{
				Upstream:     upstream,
				ChannelIndex: ch.Index,
				Reason:       "gemini_fallback",
			}, nil
		}
	}

	return nil, fmt.Errorf("no usable Gemini channel found")
}

// getActiveGeminiChannels returns active Gemini channels
func (s *ChannelScheduler) getActiveGeminiChannels() []ChannelInfo {
	cfg := s.configManager.GetConfig()
	var channels []ChannelInfo

	for i, upstream := range cfg.GeminiUpstream {
		status := config.GetChannelStatus(&upstream)
		if status == "active" || status == "" {
			channels = append(channels, ChannelInfo{
				Index:    i,
				ID:       upstream.ID,
				Name:     upstream.Name,
				Status:   status,
				Priority: config.GetChannelPriority(&upstream, i),
			})
		}
	}

	return channels
}

// getGeminiUpstreamByIndex gets Gemini upstream by index
func (s *ChannelScheduler) getGeminiUpstreamByIndex(index int) *config.UpstreamConfig {
	cfg := s.configManager.GetConfig()
	if index < 0 || index >= len(cfg.GeminiUpstream) {
		return nil
	}
	upstream := cfg.GeminiUpstream[index]
	return &upstream
}

// orderGeminiChannelsByStrategy orders Gemini channels by strategy
func (s *ChannelScheduler) orderGeminiChannelsByStrategy(channels []ChannelInfo, strategy string) []ChannelInfo {
	result := make([]ChannelInfo, len(channels))
	copy(result, channels)

	switch strategy {
	case "round-robin":
		// Rotate based on counter
		if len(result) > 0 {
			s.geminiRoundRobinCounter = (s.geminiRoundRobinCounter + 1) % len(result)
			rotated := make([]ChannelInfo, len(result))
			for i := range result {
				rotated[i] = result[(i+s.geminiRoundRobinCounter)%len(result)]
			}
			result = rotated
		}
	case "random":
		// Shuffle
		rand.Shuffle(len(result), func(i, j int) {
			result[i], result[j] = result[j], result[i]
		})
	default: // "failover" or priority-based
		// Sort by priority (lower = higher priority)
		sort.Slice(result, func(i, j int) bool {
			return result[i].Priority < result[j].Priority
		})
	}

	return result
}

// isGeminiChannelSuspended checks if a Gemini channel is suspended
func (s *ChannelScheduler) isGeminiChannelSuspended(channelIndex int) (bool, time.Time, string) {
	if s.suspensionChecker == nil {
		return false, time.Time{}, ""
	}
	return s.suspensionChecker.IsChannelSuspended(channelIndex, "gemini")
}

// RecordGeminiSuccess records success for Gemini channel
func (s *ChannelScheduler) RecordGeminiSuccess(channelIndex int) {
	s.RecordGeminiSuccessWithStatus(channelIndex, 0)
}

// RecordGeminiSuccessWithStatus records success for Gemini channel (optional status code)
func (s *ChannelScheduler) RecordGeminiSuccessWithStatus(channelIndex int, statusCode int) {
	s.RecordGeminiSuccessWithStatusDetail(channelIndex, statusCode, "", "")
}

// RecordGeminiSuccessWithStatusDetail records success for Gemini channel (optional status code/model/channel name)
func (s *ChannelScheduler) RecordGeminiSuccessWithStatusDetail(channelIndex int, statusCode int, model, channelName string, routedChannelName ...string) {
	channelID, fallbackName := s.getGeminiChannelIdentityByIndex(channelIndex)
	ownerName := strings.TrimSpace(channelName)
	if ownerName == "" {
		ownerName = fallbackName
	}
	s.geminiMetricsManager.RecordSuccessWithStatusDetailByIdentity(channelIndex, channelID, statusCode, model, ownerName, routedChannelName...)
}

// RecordGeminiFailure records failure for Gemini channel
func (s *ChannelScheduler) RecordGeminiFailure(channelIndex int) {
	s.RecordGeminiFailureWithStatus(channelIndex, 0)
}

// RecordGeminiFailureWithStatus records failure for Gemini channel (optional status code)
func (s *ChannelScheduler) RecordGeminiFailureWithStatus(channelIndex int, statusCode int) {
	s.RecordGeminiFailureWithStatusDetail(channelIndex, statusCode, "", "")
}

// RecordGeminiFailureWithStatusDetail records failure for Gemini channel (optional status code/model/channel name)
func (s *ChannelScheduler) RecordGeminiFailureWithStatusDetail(channelIndex int, statusCode int, model, channelName string, routedChannelName ...string) {
	channelID, fallbackName := s.getGeminiChannelIdentityByIndex(channelIndex)
	ownerName := strings.TrimSpace(channelName)
	if ownerName == "" {
		ownerName = fallbackName
	}
	s.geminiMetricsManager.RecordFailureWithStatusDetailByIdentity(channelIndex, channelID, statusCode, model, ownerName, routedChannelName...)
}

// ResetGeminiChannelMetrics resets metrics for a Gemini channel
func (s *ChannelScheduler) ResetGeminiChannelMetrics(channelIndex int) {
	channelID, _ := s.getGeminiChannelIdentityByIndex(channelIndex)
	if channelID != "" {
		s.geminiMetricsManager.ResetByIdentity(channelIndex, channelID)
		return
	}
	s.geminiMetricsManager.Reset(channelIndex)
}

// GetGeminiMetricsManager returns the Gemini metrics manager
func (s *ChannelScheduler) GetGeminiMetricsManager() *metrics.MetricsManager {
	return s.geminiMetricsManager
}

// GetActiveGeminiChannelCount returns the number of active Gemini channels
func (s *ChannelScheduler) GetActiveGeminiChannelCount() int {
	return len(s.getActiveGeminiChannels())
}

// IsGeminiMultiChannelMode returns true if there are multiple active Gemini channels
func (s *ChannelScheduler) IsGeminiMultiChannelMode() bool {
	return s.GetActiveGeminiChannelCount() > 1
}

// ==================== Chat Channel Methods ====================

// ChannelInfo for Chat channels
type ChatChannelInfo struct {
	Index    int
	Name     string
	Status   string
	Priority int
}

func (s *ChannelScheduler) SelectChatChannel(
	ctx context.Context,
	failedChannels map[int]bool,
	allowedChannels []string,
) (*SelectionResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if selected, err := s.selectAssignedChannel(ctx, "chat", failedChannels, allowedChannels); selected != nil || err != nil {
		return selected, err
	}

	// Get active Chat channels
	activeChannels := s.getActiveChatChannels()
	if len(activeChannels) == 0 {
		return nil, fmt.Errorf("no active Chat channels available")
	}

	// Filter by allowed channels if specified (by channel ID)
	if len(allowedChannels) > 0 {
		allowedSet := make(map[string]bool)
		for _, id := range allowedChannels {
			allowedSet[id] = true
		}
		var filtered []ChannelInfo
		for _, ch := range activeChannels {
			if allowedSet[ch.ID] {
				filtered = append(filtered, ch)
			}
		}
		if len(filtered) == 0 {
			return nil, fmt.Errorf("%w (allowed channels: %v)", ErrNoAllowedChannels, allowedChannels)
		}
		activeChannels = filtered
	}

	// Remove failed channels
	var availableChannels []ChannelInfo
	for _, ch := range activeChannels {
		if !failedChannels[ch.Index] {
			availableChannels = append(availableChannels, ch)
		}
	}
	if len(availableChannels) == 0 {
		return nil, fmt.Errorf("all Chat channels have failed")
	}

	// Use priority-based selection
	cfg := s.configManager.GetConfig()
	strategy := cfg.ChatLoadBalance
	if strategy == "" {
		strategy = "failover"
	}
	orderedChannels := s.orderChatChannelsByStrategy(availableChannels, strategy)

	// Select first available healthy channel
	for _, ch := range orderedChannels {
		// Check if suspended
		if suspended, _, _ := s.isChatChannelSuspended(ch.Index); suspended {
			continue
		}
		// Check if healthy (circuit breaker)
		if !s.chatMetricsManager.IsChannelHealthyByIdentity(ch.Index, ch.ID) {
			continue
		}
		upstream := s.getChatUpstreamByIndex(ch.Index)
		if upstream != nil && len(upstream.APIKeys) > 0 {
			return &SelectionResult{
				Upstream:     upstream,
				ChannelIndex: ch.Index,
				Reason:       "chat_priority",
			}, nil
		}
	}

	// Fallback: return first available even if unhealthy
	for _, ch := range orderedChannels {
		upstream := s.getChatUpstreamByIndex(ch.Index)
		if upstream != nil && len(upstream.APIKeys) > 0 {
			return &SelectionResult{
				Upstream:     upstream,
				ChannelIndex: ch.Index,
				Reason:       "chat_fallback",
			}, nil
		}
	}

	return nil, fmt.Errorf("no usable Chat channel found")
}

// getActiveChatChannels returns active Chat channels
func (s *ChannelScheduler) getActiveChatChannels() []ChannelInfo {
	cfg := s.configManager.GetConfig()
	var channels []ChannelInfo

	for i, upstream := range cfg.ChatUpstream {
		status := config.GetChannelStatus(&upstream)
		if status == "active" || status == "" {
			channels = append(channels, ChannelInfo{
				Index:    i,
				ID:       upstream.ID,
				Name:     upstream.Name,
				Status:   status,
				Priority: config.GetChannelPriority(&upstream, i),
			})
		}
	}

	return channels
}

// getChatUpstreamByIndex gets Chat upstream by index
func (s *ChannelScheduler) getChatUpstreamByIndex(index int) *config.UpstreamConfig {
	cfg := s.configManager.GetConfig()
	if index < 0 || index >= len(cfg.ChatUpstream) {
		return nil
	}
	upstream := cfg.ChatUpstream[index]
	return &upstream
}

// orderChatChannelsByStrategy orders Chat channels by strategy
func (s *ChannelScheduler) orderChatChannelsByStrategy(channels []ChannelInfo, strategy string) []ChannelInfo {
	result := make([]ChannelInfo, len(channels))
	copy(result, channels)

	switch strategy {
	case "round-robin":
		// Rotate based on counter
		if len(result) > 0 {
			s.chatRoundRobinCounter = (s.chatRoundRobinCounter + 1) % len(result)
			rotated := make([]ChannelInfo, len(result))
			for i := range result {
				rotated[i] = result[(i+s.chatRoundRobinCounter)%len(result)]
			}
			result = rotated
		}
	case "random":
		// Shuffle
		rand.Shuffle(len(result), func(i, j int) {
			result[i], result[j] = result[j], result[i]
		})
	default: // "failover" or priority-based
		// Sort by priority (lower = higher priority)
		sort.Slice(result, func(i, j int) bool {
			return result[i].Priority < result[j].Priority
		})
	}

	return result
}

// isChatChannelSuspended checks if a Chat channel is suspended
func (s *ChannelScheduler) isChatChannelSuspended(channelIndex int) (bool, time.Time, string) {
	if s.suspensionChecker == nil {
		return false, time.Time{}, ""
	}
	return s.suspensionChecker.IsChannelSuspended(channelIndex, "chat")
}

func (s *ChannelScheduler) getChatChannelIdentityByIndex(index int) (string, string) {
	upstream := s.getChatUpstreamByIndex(index)
	if upstream == nil {
		return "", ""
	}
	return strings.TrimSpace(upstream.ID), strings.TrimSpace(upstream.Name)
}

// RecordChatSuccess records success for Chat channel
func (s *ChannelScheduler) RecordChatSuccess(channelIndex int) {
	s.RecordChatSuccessWithStatus(channelIndex, 0)
}

// RecordChatSuccessWithStatus records success for Chat channel (optional status code)
func (s *ChannelScheduler) RecordChatSuccessWithStatus(channelIndex int, statusCode int) {
	s.RecordChatSuccessWithStatusDetail(channelIndex, statusCode, "", "")
}

// RecordChatSuccessWithStatusDetail records success for Chat channel (optional status code/model/channel name)
func (s *ChannelScheduler) RecordChatSuccessWithStatusDetail(channelIndex int, statusCode int, model, channelName string, routedChannelName ...string) {
	channelID, fallbackName := s.getChatChannelIdentityByIndex(channelIndex)
	ownerName := strings.TrimSpace(channelName)
	if ownerName == "" {
		ownerName = fallbackName
	}
	s.chatMetricsManager.RecordSuccessWithStatusDetailByIdentity(channelIndex, channelID, statusCode, model, ownerName, routedChannelName...)
}

// RecordChatFailure records failure for Chat channel
func (s *ChannelScheduler) RecordChatFailure(channelIndex int) {
	s.RecordChatFailureWithStatus(channelIndex, 0)
}

// RecordChatFailureWithStatus records failure for Chat channel (optional status code)
func (s *ChannelScheduler) RecordChatFailureWithStatus(channelIndex int, statusCode int) {
	s.RecordChatFailureWithStatusDetail(channelIndex, statusCode, "", "")
}

// RecordChatFailureWithStatusDetail records failure for Chat channel (optional status code/model/channel name)
func (s *ChannelScheduler) RecordChatFailureWithStatusDetail(channelIndex int, statusCode int, model, channelName string, routedChannelName ...string) {
	channelID, fallbackName := s.getChatChannelIdentityByIndex(channelIndex)
	ownerName := strings.TrimSpace(channelName)
	if ownerName == "" {
		ownerName = fallbackName
	}
	s.chatMetricsManager.RecordFailureWithStatusDetailByIdentity(channelIndex, channelID, statusCode, model, ownerName, routedChannelName...)
}

// ResetChatChannelMetrics resets metrics for a Chat channel
func (s *ChannelScheduler) ResetChatChannelMetrics(channelIndex int) {
	channelID, _ := s.getChatChannelIdentityByIndex(channelIndex)
	if channelID != "" {
		s.chatMetricsManager.ResetByIdentity(channelIndex, channelID)
		return
	}
	s.chatMetricsManager.Reset(channelIndex)
}

// GetChatMetricsManager returns the Chat metrics manager
func (s *ChannelScheduler) GetChatMetricsManager() *metrics.MetricsManager {
	return s.chatMetricsManager
}

// GetActiveChatChannelCount returns the number of active Chat channels
func (s *ChannelScheduler) GetActiveChatChannelCount() int {
	return len(s.getActiveChatChannels())
}

// IsChatMultiChannelMode returns true if there are multiple active Chat channels
func (s *ChannelScheduler) IsChatMultiChannelMode() bool {
	return s.GetActiveChatChannelCount() > 1
}
