package indexer

import (
	"testing"

	"github.com/tetedu/tuitio-backend/internal/store"
)

func TestResourcesForApplied(t *testing.T) {
	got := resourcesForApplied([]store.Applied{
		{Event: "institution_verified"},
		{Event: "term_released"},
		{Event: "unknown_event"},
	})
	resources := make(map[string]bool, len(got))
	for _, resource := range got {
		resources[resource] = true
	}
	for _, want := range []string{"institutions", "grants", "stats", "institution-stats"} {
		if !resources[want] {
			t.Errorf("resourcesForApplied missing %q: %v", want, got)
		}
	}
	if got, want := len(resources), 4; got != want {
		t.Errorf("resource count = %d, want %d: %v", got, want, resources)
	}
}
