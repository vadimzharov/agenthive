package instances

import (
	"testing"
)

func TestCatalogCapabilityDocs(t *testing.T) {
	for _, c := range AllCatalogCapabilities() {
		info := c.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		if info.Docs == "" {
			t.Errorf("%s: Docs is empty", c.catalogID)
			continue
		}
		if info.Docs[:5] != "/docs" {
			t.Errorf("%s: Docs does not start with /docs/: %q", c.catalogID, info.Docs)
		}
	}
}
