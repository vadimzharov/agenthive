package instances

import (
	"encoding/json"
	"testing"
)

func TestMarshalCatalogEntry(t *testing.T) {
	allCaps := AllCatalogCapabilities()
	for _, c := range allCaps {
		info := c.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		// Try to find which SettingSchema has the bad Default
		for i, fs := range info.FleetSettings {
			if len(fs.Default) > 0 {
				if err := json.Unmarshal(fs.Default, new(interface{})); err != nil {
					t.Errorf("%s fleetSettings[%d] (%s): invalid Default: %s err=%v", c.ID(), i, fs.Key, fs.Default, err)
				}
			}
		}
		for i, s := range info.Settings {
			if len(s.Default) > 0 {
				if err := json.Unmarshal(s.Default, new(interface{})); err != nil {
					t.Errorf("%s settings[%d] (%s): invalid Default: %s err=%v", c.ID(), i, s.Key, s.Default, err)
				}
			}
		}
		data, err := json.Marshal(info)
		if err != nil {
			t.Errorf("%s: marshal error: %v", c.ID(), err)
		} else {
			t.Logf("%s: %d bytes", c.ID(), len(data))
		}
	}
}
