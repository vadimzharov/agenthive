package instances

import (
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
)

func TestCatalogCapabilityDocs(t *testing.T) {
	for _, c := range AllCatalogCapabilities() {
		info := c.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		if info.Docs == "" {
			t.Errorf("%s: Docs is empty", c.catalogID)
			continue
		}
		if !strings.HasPrefix(info.Docs, "/docs/") {
			t.Errorf("%s: Docs does not start with /docs/: %q", c.catalogID, info.Docs)
		}
	}
}

func TestSeededCapabilityDocsMatchSeeds(t *testing.T) {
	seedIDs := make(map[string]struct{})
	for _, seed := range capabilityseeds.Seeds() {
		seedIDs[seed.ID] = struct{}{}
		if docs, ok := seededCapabilityDocs[seed.ID]; !ok || docs == "" {
			t.Errorf("seed %q has no docs link", seed.ID)
		}
	}
	for id, docs := range seededCapabilityDocs {
		if _, ok := seedIDs[id]; !ok {
			t.Errorf("docs link for %q has no matching seed", id)
		}
		if !strings.HasPrefix(docs, "/docs/") {
			t.Errorf("%s: Docs does not start with /docs/: %q", id, docs)
		}
	}
}
