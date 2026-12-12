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

func TestCoreSkillUpdateStatusUsesRecordedBase(t *testing.T) {
	c := FindCatalogCapability("browser")
	labels := HarnessCapabilityLabels{}
	def := "new bundled content"
	for name, tc := range map[string]struct {
		base string
		want bool
	}{
		"matching":     {skillHash(def), false},
		"changed":      {skillHash("old bundled content"), true},
		"unknown base": {"", false},
	} {
		info := c.DescribeForCatalog(true, UserFieldGatingSettings{}, labels, map[string]HarnessSkill{
			"browser": {Content: "edited", Default: def, IsOverride: true, BaseHash: tc.base},
		})
		if !info.Skill.Edited || info.Skill.NewerBuiltInAvailable != tc.want {
			t.Errorf("%s status = %#v", name, info.Skill)
		}
		if info.Skill.Default != def {
			t.Errorf("admin detail default = %q", info.Skill.Default)
		}
		user := c.DescribeForCatalog(false, UserFieldGatingSettings{}, labels, map[string]HarnessSkill{
			"browser": {Content: "edited", Default: def, IsOverride: true, BaseHash: tc.base},
		})
		if user.Skill.Edited || user.Skill.NewerBuiltInAvailable || user.Skill.Default != "" {
			t.Errorf("non-admin status exposed: %#v", user.Skill)
		}
	}
}
