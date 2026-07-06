package handlers

import (
	"strings"
	"testing"
)

func TestWithWebUITitleReplacesAndEscapesTitle(t *testing.T) {
	indexHTML := []byte(`<!DOCTYPE html><html><head><title>CC-Bridge</title></head><body></body></html>`)

	result := string(withWebUITitle(indexHTML, `Customer <Bridge> & "Portal"`))

	if !strings.Contains(result, `<title>Customer &lt;Bridge&gt; &amp; &#34;Portal&#34;</title>`) {
		t.Fatalf("expected escaped custom title, got %q", result)
	}
}

func TestWithWebUITitleDefaultsBlankTitle(t *testing.T) {
	indexHTML := []byte(`<!DOCTYPE html><html><head><title>Old</title></head><body></body></html>`)

	result := string(withWebUITitle(indexHTML, "  "))

	if !strings.Contains(result, `<title>CC-Bridge</title>`) {
		t.Fatalf("expected default title, got %q", result)
	}
}

func TestWithWebUITitleLeavesHTMLWithoutTitleUnchanged(t *testing.T) {
	indexHTML := []byte(`<!DOCTYPE html><html><head></head><body></body></html>`)

	result := string(withWebUITitle(indexHTML, "Customer Bridge"))

	if result != string(indexHTML) {
		t.Fatalf("expected unchanged html without title tag, got %q", result)
	}
}
