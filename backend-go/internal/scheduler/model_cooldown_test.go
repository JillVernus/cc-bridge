package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
)

func TestModelCooldownRecordAndCooling(t *testing.T) {
	t.Run("a recorded pair cools and its siblings do not", func(t *testing.T) {
		cooldown := NewModelCooldown()
		cooldown.Record("resp-a", "gpt-5.1-codex", time.Minute)

		if !cooldown.Cooling("resp-a", "gpt-5.1-codex") {
			t.Fatal("recorded pair is not cooling")
		}
		// Substitution is decided per model, so another model on the same channel stays usable.
		if cooldown.Cooling("resp-a", "gpt-5.1") {
			t.Fatal("a different model on the same channel must not cool")
		}
		if cooldown.Cooling("resp-b", "gpt-5.1-codex") {
			t.Fatal("a different channel must not cool")
		}
	})

	t.Run("matching ignores case and surrounding space", func(t *testing.T) {
		cooldown := NewModelCooldown()
		cooldown.Record("resp-a", "  GPT-5.1-Codex  ", time.Minute)

		if !cooldown.Cooling("resp-a", "gpt-5.1-codex") {
			t.Fatal("model matching must ignore case and space")
		}
	})

	t.Run("a non-positive duration records nothing", func(t *testing.T) {
		cooldown := NewModelCooldown()
		cooldown.Record("resp-a", "gpt-5.1-codex", 0)
		cooldown.Record("resp-b", "gpt-5.1-codex", -time.Minute)

		if cooldown.Cooling("resp-a", "gpt-5.1-codex") || cooldown.Cooling("resp-b", "gpt-5.1-codex") {
			t.Fatal("zero or negative cooldown must record nothing")
		}
		if got := cooldown.Active(); len(got) != 0 {
			t.Fatalf("Active() = %v, want empty", got)
		}
	})

	t.Run("a lapsed entry stops cooling and is dropped", func(t *testing.T) {
		cooldown := NewModelCooldown()
		cooldown.Record("resp-a", "gpt-5.1-codex", time.Millisecond)
		time.Sleep(5 * time.Millisecond)

		if cooldown.Cooling("resp-a", "gpt-5.1-codex") {
			t.Fatal("a lapsed entry must not cool")
		}
		if got := cooldown.Active(); len(got) != 0 {
			t.Fatalf("Active() = %v, want empty after lapse", got)
		}
	})

	t.Run("a shorter cooldown never shortens one already in flight", func(t *testing.T) {
		cooldown := NewModelCooldown()
		cooldown.Record("resp-a", "gpt-5.1-codex", time.Hour)
		cooldown.Record("resp-a", "gpt-5.1-codex", time.Second)

		active := cooldown.Active()
		if len(active) != 1 {
			t.Fatalf("Active() = %v, want one entry", active)
		}
		if active[0].RemainingSeconds < 60 {
			t.Fatalf("remaining = %ds, want the longer cooldown to stand", active[0].RemainingSeconds)
		}
	})

	t.Run("a blank channel is ignored rather than keyed", func(t *testing.T) {
		cooldown := NewModelCooldown()
		cooldown.Record("  ", "gpt-5.1-codex", time.Minute)

		if got := cooldown.Active(); len(got) != 0 {
			t.Fatalf("Active() = %v, want empty", got)
		}
	})

	t.Run("a nil cooldown is inert", func(t *testing.T) {
		var cooldown *ModelCooldown
		cooldown.Record("resp-a", "gpt-5.1-codex", time.Minute)

		if cooldown.Cooling("resp-a", "gpt-5.1-codex") {
			t.Fatal("a nil cooldown must never report cooling")
		}
		if got := cooldown.Clear("", ""); got != 0 {
			t.Fatalf("Clear() = %d, want 0", got)
		}
	})
}

func TestModelCooldownActiveIsOrderedSoonestFirst(t *testing.T) {
	cooldown := NewModelCooldown()
	cooldown.Record("resp-b", "gpt-5.1", time.Hour)
	cooldown.Record("resp-a", "gpt-5.1-codex", time.Minute)

	active := cooldown.Active()
	if len(active) != 2 {
		t.Fatalf("Active() = %v, want two entries", active)
	}
	if active[0].ChannelID != "resp-a" || active[1].ChannelID != "resp-b" {
		t.Fatalf("Active() order = %v, want the soonest to lapse first", active)
	}
	// Rounded up, so anything still cooling never reads as "0s left".
	if active[0].RemainingSeconds <= 0 {
		t.Fatalf("remaining = %ds, want a positive countdown", active[0].RemainingSeconds)
	}
}

func TestModelCooldownClearGranularities(t *testing.T) {
	seed := func() *ModelCooldown {
		cooldown := NewModelCooldown()
		cooldown.Record("resp-a", "gpt-5.1-codex", time.Hour)
		cooldown.Record("resp-a", "gpt-5.1", time.Hour)
		cooldown.Record("resp-b", "gpt-5.1-codex", time.Hour)
		return cooldown
	}

	t.Run("one pair", func(t *testing.T) {
		cooldown := seed()
		if got := cooldown.Clear("resp-a", "gpt-5.1-codex"); got != 1 {
			t.Fatalf("Clear() = %d, want 1", got)
		}
		if cooldown.Cooling("resp-a", "gpt-5.1-codex") {
			t.Fatal("cleared pair still cooling")
		}
		if !cooldown.Cooling("resp-a", "gpt-5.1") {
			t.Fatal("clearing one pair must not clear the channel's other models")
		}
	})

	t.Run("every model on a channel", func(t *testing.T) {
		cooldown := seed()
		if got := cooldown.Clear("resp-a", ""); got != 2 {
			t.Fatalf("Clear() = %d, want 2", got)
		}
		if !cooldown.Cooling("resp-b", "gpt-5.1-codex") {
			t.Fatal("clearing one channel must not clear another")
		}
	})

	t.Run("everything", func(t *testing.T) {
		cooldown := seed()
		if got := cooldown.Clear("", ""); got != 3 {
			t.Fatalf("Clear() = %d, want 3", got)
		}
		if got := cooldown.Active(); len(got) != 0 {
			t.Fatalf("Active() = %v, want empty", got)
		}
	})
}

// The cooldown only earns its keep if routing actually skips the cooling channel.
func TestSelectChannel_CompositeSkipsCoolingTarget(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a", "resp-b"),
	))

	s.ModelCooldown().Record("resp-a", "gpt-5.1", time.Hour)

	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if selection.Upstream.Name != "Codex B" {
		t.Fatalf("target = %q, want Codex B while Codex A is cooling", selection.Upstream.Name)
	}

	// Clearing must put it back in service immediately, which is what the admin reset is for.
	s.ModelCooldown().Clear("resp-a", "")
	resumed, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if resumed.Upstream.Name != "Codex A" {
		t.Fatalf("target = %q, want Codex A once cleared", resumed.Upstream.Name)
	}
}

// A substitution affecting every target must degrade the answer, not remove it.
func TestSelectChannel_CompositeUsesChainWhenEveryTargetIsCooling(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a", "resp-b"),
	))

	s.ModelCooldown().Record("resp-a", "gpt-5.1", time.Hour)
	s.ModelCooldown().Record("resp-b", "gpt-5.1", time.Hour)

	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v, want the primary to be used anyway", err)
	}
	if selection.Upstream.Name != "Codex A" {
		t.Fatalf("target = %q, want the primary Codex A", selection.Upstream.Name)
	}
}

// The cooldown is keyed on the model actually sent upstream, which a rule may override.
func TestSelectChannel_CoolingIsKeyedOnTheResolvedModel(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "gpt-5.1-codex", "resp-a", "resp-b"),
	))

	// Cooling the client's model must not divert a rule that sends a different one.
	s.ModelCooldown().Record("resp-a", "gpt-5.1", time.Hour)
	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if selection.Upstream.Name != "Codex A" {
		t.Fatalf("target = %q, want Codex A: only the resolved model cools", selection.Upstream.Name)
	}

	s.ModelCooldown().Record("resp-a", "gpt-5.1-codex", time.Hour)
	diverted, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if diverted.Upstream.Name != "Codex B" {
		t.Fatalf("target = %q, want Codex B once the resolved model cools", diverted.Upstream.Name)
	}
}
