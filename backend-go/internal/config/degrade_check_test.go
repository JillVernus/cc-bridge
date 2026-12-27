package config

import (
	"reflect"
	"testing"
)

func TestShouldCheckDegrade(t *testing.T) {
	channel := UpstreamConfig{DegradeCheck: &DegradeCheck{Enabled: true, Rules: []DegradeCheckRule{{Model: "gpt-6.3-astra"}, {Model: "gpt-6.2-sol"}}}}
	for model, want := range map[string]bool{"gpt-6.3-astra": true, "GPT-6.3-astra(high)": true, "gpt-6.2-sol": true, "gpt-6.3-astra-mini": false, "": false} {
		if got := channel.ShouldCheckDegrade(model); got != want {
			t.Errorf("%s: got %v, want %v", model, got, want)
		}
	}
	channel.DegradeCheck.Enabled = false
	if channel.ShouldCheckDegrade("gpt-6.3-astra") || (&UpstreamConfig{}).ShouldCheckDegrade("gpt-6.3-astra") {
		t.Error("checked although switched off")
	}
}

func TestNormalizeDegradeCheck(t *testing.T) {
	setting := func() *DegradeCheck {
		return &DegradeCheck{Enabled: true, CheckMinutes: 99, SearchLimit: 99, Rules: []DegradeCheckRule{{Model: " m "}, {Model: " "}}}
	}
	channel := UpstreamConfig{ServiceType: "responses", ContinueThinkingEnabled: true, ResponsesWebSocketEnabled: true, DegradeCheck: setting()}
	normalizeUpstreamDegradeCheck("responses", &channel)
	want := &DegradeCheck{Enabled: true, CheckMinutes: maxDegradeCheckMinutes, SearchLimit: maxDegradeSearch, Rules: []DegradeCheckRule{{Model: "m"}}}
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
	if got := channel.DegradeCheck; got.CheckMinutes != defaultDegradeCheckMinutes || got.SearchLimit != defaultDegradeSearch {
		t.Errorf("defaults %+v", got)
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
		{Enabled: true, CheckMinutes: 5, SearchLimit: 8, Rules: []DegradeCheckRule{{Model: "a"}, {Model: "b"}}},
		{Enabled: false, CheckMinutes: 30, SearchLimit: 1, Rules: []DegradeCheckRule{{Model: "a"}}},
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
