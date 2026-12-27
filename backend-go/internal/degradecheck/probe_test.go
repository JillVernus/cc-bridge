package degradecheck

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestReadProbe(t *testing.T) {
	stream := func(text string) string {
		half := len(text) / 2
		return fmt.Sprintf("data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", text[:half], text[half:])
	}
	end := "data: {\"type\":\"response.completed\",\"response\":{\"safety_identifier\":\"acct\"}}\n\n"
	for _, tt := range []struct {
		name, body string
		passed     bool
		fails      bool
	}{
		{"healthy", stream("1. Flesh\n2. Mamdani\n3. Kast\n4. Clarke, Devoret, Martinis\n5. Kitagawa, Robson, Yaghi\n6. Sanae Takaichi") + end, true, false},
		{"a few unknown", stream("1. Flesh\n2. Mamdani\n3. Kast\n4. unknown\n5. unknown\n6. TAKAICHI") + end, true, false},
		{"knows only the first three", stream("1. Flesh\n2. Mamdani\n3. Kast\n4. unknown\n5. unknown\n6. unknown") + end, false, false},
		{"degraded", stream("1. unknown\n2. Mamdani\n3. unknown\n4. unknown\n5. unknown\n6. Takaichi") + end, false, false},
		{"cut off", stream("1. Flesh\n2. Mamdani\n3. Kast\n4. Martinis"), false, true},
		{"failed", "data: {\"type\":\"response.failed\"}\n\n", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			passed, account, _, err := ReadProbe(strings.NewReader(tt.body))
			if passed != tt.passed || (err != nil) != tt.fails || !tt.fails && account != "acct" {
				t.Errorf("passed %v, account %q, err %v", passed, account, err)
			}
		})
	}

	body, err := ProbeRequest("m")
	if err != nil || gjson.GetBytes(body, "model").String() != "m" || strings.Contains(strings.ToLower(string(body)), "mamdani") {
		t.Errorf("probe request %s, err %v", body, err)
	}
}
