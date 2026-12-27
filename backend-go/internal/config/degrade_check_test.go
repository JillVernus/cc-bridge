package config

import (
	"reflect"
	"testing"
)

func TestShouldCheckDegrade(t *testing.T) {
	channel := UpstreamConfig{DegradeCheck: &DegradeCheck{Enabled: true, Rules: []DegradeCheckRule{
		{Model: "gpt-6.3-astra"},
		{Model: "gpt-6.2-sol", Efforts: []string{"medium", "high"}},
	}}}
	tests := []struct {
		model, effort string
		want          bool
	}{
		{"gpt-6.3-astra", "low", true},
		{"gpt-6.3-astra", "", true},
		{"GPT-6.3-astra(high)", "high", true},
		{"gpt-6.3-astra-mini", "low", false},
		{"gpt-6.2-sol", "Medium", true},
		{"gpt-6.2-sol", "low", false},
		{"gpt-6.2-sol", "", false},
	}
	for _, tt := range tests {
		if got := channel.ShouldCheckDegrade(tt.model, tt.effort); got != tt.want {
			t.Errorf("%s %q: got %v, want %v", tt.model, tt.effort, got, tt.want)
		}
	}
	channel.DegradeCheck.Enabled = false
	if channel.ShouldCheckDegrade("gpt-6.3-astra", "low") || (&UpstreamConfig{}).ShouldCheckDegrade("gpt-6.3-astra", "low") {
		t.Error("checked although switched off")
	}
}

func TestNormalizeDegradeCheck(t *testing.T) {
	setting := func() *DegradeCheck {
		return &DegradeCheck{Enabled: true, SwitchSession: true, SearchLimit: 99, Rules: []DegradeCheckRule{{Model: " m ", Efforts: []string{"LOW", "low", ""}}, {Model: " "}}}
	}
	channel := UpstreamConfig{ServiceType: "responses", ContinueThinkingEnabled: true, ResponsesWebSocketEnabled: true, DegradeCheck: setting()}
	normalizeUpstreamDegradeCheck("responses", &channel)
	want := &DegradeCheck{Enabled: true, SwitchSession: true, SearchLimit: maxDegradeSearch, Rules: []DegradeCheckRule{{Model: "m", Efforts: []string{"low"}}}}
	if !reflect.DeepEqual(channel.DegradeCheck, want) {
		t.Errorf("got %+v", channel.DegradeCheck)
	}
	if channel.ContinueThinkingEnabled || channel.ResponsesWebSocketEnabled {
		t.Error("transports that bypass the check stayed on")
	}

	channel = UpstreamConfig{ServiceType: "responses", ContinueThinkingEnabled: true, DegradeCheck: &DegradeCheck{}}
	normalizeUpstreamDegradeCheck("responses", &channel)
	if !channel.ContinueThinkingEnabled {
		t.Error("a disabled check changed other settings")
	}
	for pool, service := range map[string]string{"messages": "responses", "responses": "openai-oauth"} {
		channel = UpstreamConfig{ServiceType: service, DegradeCheck: setting()}
		if normalizeUpstreamDegradeCheck(pool, &channel); channel.DegradeCheck != nil {
			t.Errorf("%s/%s kept the check", pool, service)
		}
	}
}

func TestDegradeCheckSurvivesSaveAndLoad(t *testing.T) {
	storage, db := newConfigTestDBStorage(t)
	defer db.Close()
	cfg := Config{LoadBalance: "failover", ResponsesUpstream: []UpstreamConfig{{ID: "r", Name: "r", BaseURL: "https://example.com", ServiceType: "responses", APIKeys: []string{"k"}}}}

	// The first save inserts the row, the others update it.
	for _, want := range []*DegradeCheck{
		{Enabled: true, SwitchSession: true, SearchLimit: 8, Rules: []DegradeCheckRule{{Model: "a"}, {Model: "b", Efforts: []string{"low"}}}},
		{Enabled: false, Rules: []DegradeCheckRule{{Model: "a"}}},
		nil,
	} {
		cfg.ResponsesUpstream[0].DegradeCheck = want
		if err := storage.SaveConfigToDB(&cfg); err != nil {
			t.Fatal(err)
		}
		got, err := storage.LoadConfigFromDB()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.ResponsesUpstream[0].DegradeCheck, want) {
			t.Errorf("got %+v, want %+v", got.ResponsesUpstream[0].DegradeCheck, want)
		}
	}
}

func TestValidateDegradeCheck(t *testing.T) {
	for _, tt := range []struct {
		check *DegradeCheck
		ok    bool
	}{
		{nil, true},
		{&DegradeCheck{}, true},
		{&DegradeCheck{Enabled: true}, false},
		{&DegradeCheck{Enabled: true, Rules: []DegradeCheckRule{{Model: " "}}}, false},
		{&DegradeCheck{Enabled: true, Rules: []DegradeCheckRule{{Model: "m"}}}, true},
	} {
		if err := validateDegradeCheck(&UpstreamConfig{DegradeCheck: tt.check}); (err == nil) != tt.ok {
			t.Errorf("%+v: err %v", tt.check, err)
		}
	}
}
