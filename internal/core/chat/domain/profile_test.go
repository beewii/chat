package domain

import "testing"

func TestStepsOfKeepsTheRunOrder(t *testing.T) {
	profile := ModelProfile{Steps: []PluginStep{
		{Plugin: PluginPseudonymizer, Source: "compliance"},
		{Plugin: "audit", Source: "compliance"},
		{Plugin: PluginPseudonymizer, Source: "router"},
	}}
	steps := profile.StepsOf(PluginPseudonymizer)
	if len(steps) != 2 || steps[0].Source != "compliance" || steps[1].Source != "router" {
		t.Errorf("StepsOf(pseudonymizer) = %+v", steps)
	}
	if steps := profile.StepsOf("unknown"); steps != nil {
		t.Errorf("StepsOf(unknown) = %+v, want none", steps)
	}
}
