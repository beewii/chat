package xoloprovisioning

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// pipeline builds a graph running the plugins in order between a generator
// and a model node holding data.
func pipeline(model string, plugins ...string) graph {
	g := graph{Nodes: []node{{ID: "gen", Type: "generator"}, {ID: "model", Type: nodeModel, Data: json.RawMessage(model)}}}
	previous := "gen"
	for i, plugin := range plugins {
		id := fmt.Sprintf("p%d", i)
		g.Nodes = append(g.Nodes, node{ID: id, Type: nodePlugin, Data: json.RawMessage(`{"pluginName":"` + plugin + `","config":{"step":"` + id + `"}}`)})
		g.Edges = append(g.Edges, edge{Source: previous, Target: id})
		previous = id
	}
	g.Edges = append(g.Edges, edge{Source: previous, Target: "model"})
	return g
}

const passthrough = `{"passthrough":true}`

func plugins(profile domain.ModelProfile) []string {
	var names []string
	for _, step := range profile.Steps {
		names = append(names, step.Source+":"+step.Plugin)
	}
	return names
}

func TestProfileResolvesTheGatewayChain(t *testing.T) {
	s := &snapshot{
		slug:            "acme",
		teams:           map[string]string{"legal": "team-legal", "sales": "team-sales"},
		teamMiddlewares: map[string][]string{"team-legal": {"mw-legal"}, "team-sales": {"mw-sales", "mw-sales-llm"}},
		middlewares: []middleware{
			{ID: "mw-late", Name: "late", Enabled: true, Priority: 20, AppliesToAll: true, Graph: pipeline(passthrough, "audit")},
			{ID: "mw-b", Name: "b", Enabled: true, Priority: 10, AppliesToAll: true, Graph: pipeline(passthrough, "pseudonymizer")},
			{ID: "mw-a", Name: "a", Enabled: true, Priority: 10, AppliesToAll: true, Graph: pipeline(passthrough, "guard")},
			{ID: "mw-off", Name: "off", Priority: 0, AppliesToAll: true, Graph: pipeline(passthrough, "off")},
			{ID: "mw-empty", Name: "empty", Enabled: true, AppliesToAll: true},
			{ID: "mw-legal", Name: "legal", Enabled: true, Priority: 0, AppliesToAll: true, Graph: pipeline(passthrough, "legal")},
			{ID: "mw-sales", Name: "sales", Enabled: true, Priority: 0, AppliesToAll: true, Graph: pipeline(passthrough, "sales")},
			{ID: "mw-router", Name: "router", Enabled: true, Priority: 30, Targets: []target{{Kind: "virtual", ID: "vm-router"}}, Graph: pipeline(passthrough, "routed")},
			{ID: "mw-llm", Name: "llm", Enabled: true, Priority: 40, Targets: []target{{Kind: "llm", ID: "llm-1"}}, Graph: pipeline(passthrough, "llm")},
			{ID: "mw-sales-llm", Name: "sales-llm", Enabled: true, Priority: 50, Targets: []target{{Kind: "llm", ID: "llm-1"}}, Graph: pipeline(passthrough, "sales-llm")},
		},
		virtualModels: map[string]virtualModel{
			"router": {ID: "vm-router", Name: "router", Graph: pipeline(`{"proxyName":"acme/inner"}`, "outer")},
			"inner":  {ID: "vm-inner", Name: "inner", Graph: pipeline(`{"proxyName":"acme/gpt"}`, "pseudonymizer")},
			"loop":   {ID: "vm-loop", Name: "loop", Graph: pipeline(`{"proxyName":"loop"}`, "looped")},
		},
		llmModels: map[string]llmModel{
			"gpt":     {ID: "llm-1", Kind: completion},
			"mistral": {ID: "llm-2", Kind: completion},
			"judge":   {ID: "llm-3", Kind: "decision"},
		},
	}
	organization := []string{"a:guard", "b:pseudonymizer", "late:audit"}
	tests := []struct {
		name, model string
		want        []string
		exact       bool
	}{
		{"an LLM model gets the organization middlewares and those targeting it", "gpt", append(slices.Clone(organization), "llm:llm"), true},
		{"an LLM model no middleware targets gets the organization middlewares", "mistral", organization, true},
		{"a model of another kind gets no middleware", "judge", nil, true},
		{"a model the snapshot does not know is not exact", "gone", nil, false},
		{"a virtual model adds its targeted middlewares, then its pipeline and the one it names", "router", append(slices.Clone(organization), "router:routed", "router:outer", "inner:pseudonymizer"), true},
		{"a team model adds the team middlewares after the organization's", "legal/router", append(slices.Clone(organization), "router:routed", "legal:legal", "router:outer", "inner:pseudonymizer"), true},
		{"a segment that names no team belongs to the model name", "unknown/router", nil, false},
		{"a cycle of virtual models is not exact", "loop", append(slices.Clone(organization), "loop:looped"), false},
		{"an LLM model of a team gets the team middlewares, those targeting it included", "sales/gpt", append(slices.Clone(organization), "llm:llm", "sales:sales", "sales-llm:sales-llm"), true},
		{"another LLM model of a team gets no middleware targeting the first", "sales/mistral", append(slices.Clone(organization), "sales:sales"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := s.profile(tt.model)
			if got := plugins(profile); !slices.Equal(got, tt.want) {
				t.Errorf("profile(%q) steps = %v, want %v", tt.model, got, tt.want)
			}
			if profile.Exact != tt.exact {
				t.Errorf("profile(%q) exact = %v, want %v", tt.model, profile.Exact, tt.exact)
			}
		})
	}
}

func TestProfileKeepsThePluginConfiguration(t *testing.T) {
	g := pipeline(`{"proxyName":"acme/gpt"}`)
	g.Nodes = append(g.Nodes, node{ID: "bare", Type: nodePlugin, Data: json.RawMessage(`{"pluginName":"pseudonymizer"}`)})
	g.Edges = append(g.Edges, edge{Source: "gen", Target: "bare"}, edge{Source: "bare", Target: "model"})
	s := &snapshot{slug: "acme", virtualModels: map[string]virtualModel{"vm": {ID: "vm", Name: "vm", Graph: pipeline(`{"proxyName":"acme/gpt"}`, "pseudonymizer")}, "bare": {ID: "bare", Name: "bare", Graph: g}}}

	profile := s.profile("vm")
	want := domain.PluginStep{Plugin: "pseudonymizer", Origin: domain.OriginVirtualModel, Source: "vm", Config: []byte(`{"step":"p0"}`)}
	if len(profile.Steps) != 1 || !profile.Exact || profile.Steps[0].Plugin != want.Plugin || profile.Steps[0].Origin != want.Origin || string(profile.Steps[0].Config) != string(want.Config) {
		t.Fatalf("profile(vm) = %+v, want exactly %+v", profile, want)
	}
	if steps := s.profile("bare").StepsOf(domain.PluginPseudonymizer); len(steps) != 1 || string(steps[0].Config) != "{}" {
		t.Errorf("a plugin without configuration = %+v, want the empty object", steps)
	}
}

func TestProfileStopsAtTheFirstModelNode(t *testing.T) {
	// The engine runs every node that resolves no model first, a node
	// unconnected included, and stops once a model resolves: a plugin
	// reading the model's output never runs forward.
	g := graph{
		Nodes: []node{
			{ID: "after", Type: nodePlugin, Data: json.RawMessage(`{"pluginName":"after"}`)},
			{ID: "alone", Type: nodePlugin, Data: json.RawMessage(`{"pluginName":"alone"}`)},
			{ID: "gen", Type: "generator"},
			{ID: "model", Type: nodeModel, Data: json.RawMessage(`{"proxyName":"acme/gpt"}`)},
		},
		Edges: []edge{{Source: "gen", Target: "model"}, {Source: "model", Target: "after"}},
	}
	s := &snapshot{slug: "acme", virtualModels: map[string]virtualModel{"vm": {ID: "vm", Name: "vm", Graph: g}}}
	if got := plugins(s.profile("vm")); !slices.Equal(got, []string{"vm:alone"}) {
		t.Errorf("steps = %v, want the unconnected plugin only", got)
	}
}

func TestProfileIsNotExactWhenTheModelIsChosenAtRunTime(t *testing.T) {
	dynamic := pipeline(`{"proxyName":"acme/inner"}`)
	dynamic.Nodes = append(dynamic.Nodes, node{ID: "ref", Type: "model_ref", Data: json.RawMessage(`{"proxyName":"acme/inner"}`)})
	dynamic.Edges = append(dynamic.Edges, edge{Source: "ref", Target: "model", TargetPort: modelNamePort})
	s := &snapshot{slug: "acme", virtualModels: map[string]virtualModel{
		"dynamic":    {ID: "dynamic", Name: "dynamic", Graph: dynamic},
		"personal":   {ID: "personal", Name: "personal", Graph: pipeline(`{"proxyName":"~/mine"}`)},
		"foreign":    {ID: "foreign", Name: "foreign", Graph: pipeline(`{"proxyName":"other/gpt"}`)},
		"broken":     {ID: "broken", Name: "broken", Graph: graph{Nodes: []node{{ID: "gen", Type: "generator"}}}},
		"unnamed":    {ID: "unnamed", Name: "unnamed", Graph: pipeline(`{}`)},
		"unreadable": {ID: "unreadable", Name: "unreadable", Graph: pipeline(`{"proxyName":42}`)},
		"inner":      {ID: "inner", Name: "inner", Graph: pipeline(`{"proxyName":"acme/gpt"}`, "pseudonymizer")},
	}}
	for model, exact := range map[string]bool{"dynamic": false, "personal": false, "broken": false, "unnamed": false, "unreadable": false, "foreign": true} {
		if profile := s.profile(model); profile.Exact != exact || len(profile.Steps) != 0 {
			t.Errorf("profile(%q) = %+v, want no step and exact %v", model, profile, exact)
		}
	}
}

func TestProfileIgnoresTheLLMMiddlewaresOfOtherTeams(t *testing.T) {
	s := &snapshot{
		slug:            "acme",
		teams:           map[string]string{"legal": "team-legal", "sales": "team-sales"},
		teamMiddlewares: map[string][]string{"team-sales": {"mw-sales-llm"}},
		middlewares: []middleware{
			{ID: "mw-all", Name: "compliance", Enabled: true, AppliesToAll: true, Graph: pipeline(passthrough, domain.PluginPseudonymizer)},
			{ID: "mw-sales-llm", Name: "sales-llm", Enabled: true, Targets: []target{{Kind: "llm", ID: "llm-1"}}, Graph: pipeline(passthrough, "sales-llm")},
		},
		llmModels: map[string]llmModel{"gpt": {ID: "llm-1", Kind: completion}},
	}
	for _, model := range []string{"gpt", "legal/gpt"} {
		profile := s.profile(model)
		if got := plugins(profile); !slices.Equal(got, []string{"compliance:pseudonymizer"}) || !profile.Exact {
			t.Errorf("profile(%q) = %v, exact %v, want the organization middleware alone, exactly", model, got, profile.Exact)
		}
	}
}

func TestProfileEndsAtAModelFallback(t *testing.T) {
	// The fallback's candidates are real models: the engine runs neither a
	// candidate's pipeline nor, from a middleware, the rest of the chain.
	fallback := func(models string, plugins ...string) graph {
		g := pipeline(`{}`, plugins...)
		g.Nodes[1] = node{ID: "model", Type: nodeModelFallback, Data: json.RawMessage(`{"models":` + models + `}`)}
		return g
	}
	s := &snapshot{
		slug: "acme",
		middlewares: []middleware{
			{ID: "mw-first", Name: "first", Enabled: true, Priority: 0, Targets: []target{{Kind: "virtual", ID: "routed"}}, Graph: fallback(`["acme/gpt"]`, "guard")},
			{ID: "mw-next", Name: "next", Enabled: true, Priority: 10, Targets: []target{{Kind: "virtual", ID: "routed"}}, Graph: pipeline(passthrough, "audit")},
		},
		virtualModels: map[string]virtualModel{
			"inner":   {ID: "inner", Name: "inner", Graph: pipeline(`{"proxyName":"acme/gpt"}`, domain.PluginPseudonymizer)},
			"primary": {ID: "primary", Name: "primary", Graph: fallback(`["acme/inner","acme/gpt"]`, "outer")},
			"backup":  {ID: "backup", Name: "backup", Graph: fallback(`["acme/gpt","acme/inner"]`)},
			"routed":  {ID: "routed", Name: "routed", Graph: pipeline(`{"proxyName":"acme/inner"}`, "routed")},
		},
	}
	tests := map[string][]string{
		"primary": {"primary:outer"},
		"backup":  nil,
		"routed":  {"first:guard"},
	}
	for model, want := range tests {
		profile := s.profile(model)
		if got := plugins(profile); !slices.Equal(got, want) || !profile.Exact {
			t.Errorf("profile(%q) = %v, exact %v, want %v exactly", model, got, profile.Exact, want)
		}
	}
}

func TestProfileIsNotExactWhenSeveralModelNodesAreReady(t *testing.T) {
	// The engine takes the first ready model node in its stored order, which
	// the API sorts by ID instead.
	g := pipeline(`{"proxyName":"acme/inner"}`)
	g.Nodes = append(g.Nodes, node{ID: "other", Type: nodeModel, Data: json.RawMessage(`{"proxyName":"acme/gpt"}`)})
	g.Edges = append(g.Edges, edge{Source: "gen", Target: "other"})
	s := &snapshot{slug: "acme", virtualModels: map[string]virtualModel{
		"router": {ID: "router", Name: "router", Graph: g},
		"inner":  {ID: "inner", Name: "inner", Graph: pipeline(`{"proxyName":"acme/gpt"}`, domain.PluginPseudonymizer)},
	}}
	if profile := s.profile("router"); profile.Exact {
		t.Errorf("profile(router) = %+v, want it not exact", profile)
	}
	if profile := s.profile("inner"); !profile.Exact {
		t.Errorf("profile(inner) = %+v, want an exact one", profile)
	}
}

func TestProfileReadsNoModelDataInAMiddleware(t *testing.T) {
	// The gateway runs every model node of a middleware as a passthrough, and
	// matches targets by kind: neither the node's data nor an unknown kind
	// makes the profile uncertain.
	dynamic := pipeline(`{"proxyName":"acme/other"}`, domain.PluginPseudonymizer)
	dynamic.Nodes = append(dynamic.Nodes, node{ID: "ref", Type: "model_ref", Data: json.RawMessage(`{"proxyName":"acme/other"}`)})
	dynamic.Edges = append(dynamic.Edges, edge{Source: "ref", Target: "model", TargetPort: modelNamePort})
	s := &snapshot{
		slug: "acme",
		middlewares: []middleware{
			{ID: "mw-unreadable", Name: "a", Enabled: true, AppliesToAll: true, Graph: pipeline(`{"proxyName":42}`, "audit")},
			{ID: "mw-dynamic", Name: "b", Enabled: true, AppliesToAll: true, Graph: dynamic},
			{ID: "mw-unknown", Name: "c", Enabled: true, Targets: []target{{Kind: "team", ID: "vm"}}, Graph: pipeline(passthrough, "unknown")},
		},
		virtualModels: map[string]virtualModel{"vm": {ID: "vm", Name: "vm", Graph: pipeline(`{"proxyName":"acme/gpt"}`)}},
		llmModels:     map[string]llmModel{"gpt": {ID: "llm-1", Kind: completion}},
	}
	for _, model := range []string{"vm", "gpt"} {
		profile := s.profile(model)
		if got := plugins(profile); !slices.Equal(got, []string{"a:audit", "b:pseudonymizer"}) || !profile.Exact {
			t.Errorf("profile(%q) = %v, exact %v, want both middlewares exactly, without the unknown kind", model, got, profile.Exact)
		}
	}
}

func TestPersonalProfileFollowsTheMembersModels(t *testing.T) {
	// No middleware wraps a personal model. Its pipeline names the member's
	// personal models, and organization models it can tell apart only when
	// their organization has no virtual model of that name.
	acme := &snapshot{slug: "acme", virtualModels: map[string]virtualModel{"router": {ID: "vm-router", Name: "router"}}}
	organization := func(slug string) *snapshot {
		if slug == "acme" {
			return acme
		}
		return nil
	}
	s := &snapshot{slug: personalOrg, personal: true, virtualModels: map[string]virtualModel{
		"mine":      {ID: "p-mine", Name: "mine", Graph: pipeline(`{"proxyName":"~/inner"}`, "outer")},
		"inner":     {ID: "p-inner", Name: "inner", Graph: pipeline(`{"proxyName":"acme/gpt"}`, domain.PluginPseudonymizer)},
		"routed":    {ID: "p-routed", Name: "routed", Graph: pipeline(`{"proxyName":"acme/router"}`, domain.PluginPseudonymizer)},
		"elsewhere": {ID: "p-elsewhere", Name: "elsewhere", Graph: pipeline(`{"proxyName":"other/gpt"}`)},
		"bare":      {ID: "p-bare", Name: "bare", Graph: pipeline(`{"proxyName":"gpt"}`)},
		"missing":   {ID: "p-missing", Name: "missing", Graph: pipeline(`{"proxyName":"~/gone"}`)},
	}}
	tests := []struct {
		model string
		want  []string
		exact bool
	}{
		{"mine", []string{"mine:outer", "inner:pseudonymizer"}, true},
		{"routed", []string{"routed:pseudonymizer"}, false},
		{"elsewhere", nil, false},
		{"bare", nil, false},
		{"missing", nil, false},
		{"gone", nil, false},
	}
	for _, tt := range tests {
		profile := s.personalProfile(tt.model, organization)
		if got := plugins(profile); !slices.Equal(got, tt.want) || profile.Exact != tt.exact {
			t.Errorf("personalProfile(%q) = %v, exact %v, want %v, exact %v", tt.model, got, profile.Exact, tt.want, tt.exact)
		}
		for _, step := range profile.Steps {
			if step.Origin != domain.OriginPersonalModel {
				t.Errorf("personalProfile(%q) step %+v, want a personal model's", tt.model, step)
			}
		}
	}
}
