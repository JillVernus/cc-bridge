package utils

import "testing"

func TestIsSupportedThinkingSuffix_NewGPT56Efforts(t *testing.T) {
	for _, effort := range []string{"max", "ultra", "persistent", " MAX ", " Ultra ", " Persistent "} {
		if !IsSupportedThinkingSuffix(effort) {
			t.Fatalf("expected %q to be supported", effort)
		}
	}
}
