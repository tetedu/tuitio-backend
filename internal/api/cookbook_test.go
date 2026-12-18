package api

import (
	"os"
	"strings"
	"testing"
)

// TestCookbookCoversEveryRoute keeps docs/api-cookbook.md from drifting: every
// registered route needs a section, and that section needs a curl example.
func TestCookbookCoversEveryRoute(t *testing.T) {
	raw, err := os.ReadFile("../../docs/api-cookbook.md")
	if err != nil {
		t.Fatalf("read cookbook: %v", err)
	}
	doc := string(raw)

	headings := []string{"GET /metrics"} // registered outside routes()
	for _, r := range New(nil).routes() {
		headings = append(headings, r.method+" "+strings.TrimSuffix(r.pattern, "{$}"))
	}
	for _, h := range headings {
		_, section, ok := strings.Cut(doc, "\n### `"+h+"`\n")
		if !ok {
			t.Errorf("cookbook has no section for %s", h)
			continue
		}
		section, _, _ = strings.Cut(section, "\n### ")
		if !strings.Contains(section, "\ncurl ") {
			t.Errorf("cookbook section for %s has no curl example", h)
		}
	}
}
