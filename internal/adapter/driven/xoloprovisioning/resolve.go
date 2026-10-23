package xoloprovisioning

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// maxModelDepth bounds the virtual models followed through the model nodes
// of one another.
const maxModelDepth = 4

// Node types and the model node port the gateway's engine reads, from
// xolo/internal/core/model/pipeline_graph.go.
const (
	nodePlugin        = "plugin"
	nodeModel         = "model"
	nodeModelFallback = "model_fallback"
	modelNamePort     = "model_name"
	personalOrg       = "~"
)

type graph struct {
	Nodes []node `json:"nodes"`
	Edges []edge `json:"edges"`
}

// UnmarshalJSON refuses a graph without its nodes or edges, which the API
// always writes (an unconfigured pipeline has none): a missing key would read
// as an unconfigured pipeline.
func (g *graph) UnmarshalJSON(data []byte) error {
	var fields struct {
		Nodes *[]node `json:"nodes"`
		Edges *[]edge `json:"edges"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields.Nodes == nil || fields.Edges == nil {
		return errMalformed
	}
	g.Nodes, g.Edges = *fields.Nodes, *fields.Edges
	return nil
}

type node struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type edge struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	TargetPort string `json:"target_port"`
}

type target struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type middleware struct {
	ID           string
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Priority     int      `json:"priority"`
	AppliesToAll bool     `json:"applies_to_all"`
	Targets      []target `json:"targets"`
	Graph        graph    `json:"graph"`
}

type virtualModel struct {
	ID    string
	Name  string `json:"name"`
	Graph graph  `json:"graph"`
}

// llmModel is an enabled model of a provider of the organization.
type llmModel struct {
	ID   string
	Kind string
}

// completion is the kind of model middlewares serve, the only one so far.
const completion = "completion"

// snapshot is the configuration of one organization of the gateway, or the
// personal models of one member, read at once so that every model resolves
// from the same state.
type snapshot struct {
	slug string
	// personal marks the personal models of a member, whose slug is "~".
	personal bool
	// teams maps a team slug to its ID; teamMiddlewares a team ID to the
	// middlewares attached to it.
	teams           map[string]string
	teamMiddlewares map[string][]string
	middlewares     []middleware
	// virtualModels and llmModels are keyed by name: the name of a virtual
	// or personal model, the proxy name of an enabled LLM model.
	virtualModels map[string]virtualModel
	llmModels     map[string]llmModel
}

// profile resolves what the gateway applies to the model named rest in the
// organization, after its "<org>/" prefix, the way
// xolo/internal/adapter/proxy/plugin_hook_adapter.go does: the virtual model
// of that name, otherwise the enabled LLM model of that proxy name; the
// middlewares wrapping it, the organization's then those of the request's
// team, each by priority then name; then the pipeline of the virtual model
// and of the virtual models it names. A name the snapshot does not know, read
// before the model existed, gives an inexact profile.
func (s *snapshot) profile(rest string) domain.ModelProfile {
	team, local := "", rest
	if segment, name, found := strings.Cut(rest, "/"); found && segment != "" && name != "" {
		if id, ok := s.teams[segment]; ok {
			team, local = id, name
		}
	}
	ref, vm, known := s.target(local)
	switch {
	case !known:
		return domain.ModelProfile{}
	case ref.Kind == "":
		// Middlewares serve completion models only, "applies to all"
		// included, and an LLM model has no pipeline.
		return domain.ModelProfile{Exact: true}
	}
	r := resolution{snapshot: s, exact: true, origin: domain.OriginVirtualModel}
	for _, mw := range s.applicable(ref, team) {
		// In a middleware, every model node wraps the requested model,
		// whatever its data (ForcePassthrough in
		// xolo/internal/adapter/proxy/plugin_hook_adapter.go), so its data is
		// not read. A fallback resolves real models at once: neither the next
		// middlewares nor the virtual model's pipeline run.
		if terminal, ok := r.walk(mw.Graph, domain.OriginMiddleware, mw.Name); ok && terminal.Type == nodeModelFallback {
			return domain.ModelProfile{Steps: r.steps, Exact: r.exact}
		}
	}
	if ref.Kind == "virtual" {
		r.virtual(vm, map[string]bool{}, 0)
	}
	return domain.ModelProfile{Steps: r.steps, Exact: r.exact}
}

// personalProfile resolves what the gateway applies to the member's personal
// model name: no middleware wraps a personal model, so its own pipeline runs,
// then the personal models it names. organization reads the snapshot of an
// organization of the member's tenant, nil when it cannot.
func (s *snapshot) personalProfile(name string, organization func(slug string) *snapshot) domain.ModelProfile {
	vm, ok := s.virtualModels[name]
	if !ok {
		return domain.ModelProfile{}
	}
	r := resolution{snapshot: s, organization: organization, exact: true, origin: domain.OriginPersonalModel}
	r.virtual(vm, map[string]bool{}, 0)
	return domain.ModelProfile{Steps: r.steps, Exact: r.exact}
}

// target is the reference a middleware targets to wrap the model of local
// name: a virtual model, or an enabled LLM model of the completion kind. An
// LLM model of another kind is known but no middleware wraps it, and an
// empty reference says so.
func (s *snapshot) target(local string) (ref target, vm virtualModel, known bool) {
	if vm, ok := s.virtualModels[local]; ok {
		return target{Kind: "virtual", ID: vm.ID}, vm, true
	}
	llm, ok := s.llmModels[local]
	switch {
	case !ok:
		return target{}, virtualModel{}, false
	case llm.Kind != completion:
		return target{}, virtualModel{}, true
	}
	return target{Kind: "llm", ID: llm.ID}, virtualModel{}, true
}

// applicable returns the middlewares that wrap the model ref designates, in
// the order they run.
func (s *snapshot) applicable(ref target, team string) []middleware {
	var matching []middleware
	for _, mw := range s.middlewares {
		// The gateway matches a target by kind and ID, so a kind it does not
		// know, which its provisioning API refuses anyway, matches nothing.
		if !mw.Enabled || len(mw.Graph.Nodes) == 0 || (!mw.AppliesToAll && !slices.Contains(mw.Targets, ref)) {
			continue
		}
		matching = append(matching, mw)
	}
	slices.SortStableFunc(matching, func(a, b middleware) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), strings.Compare(a.Name, b.Name))
	})
	attached, ofTeam := map[string]bool{}, map[string]bool{}
	for id, middlewares := range s.teamMiddlewares {
		for _, mw := range middlewares {
			attached[mw] = true
			if team != "" && id == team {
				ofTeam[mw] = true
			}
		}
	}
	var organization, teamLevel []middleware
	for _, mw := range matching {
		switch {
		case !attached[mw.ID]:
			organization = append(organization, mw)
		case ofTeam[mw.ID]:
			teamLevel = append(teamLevel, mw)
		}
	}
	return append(organization, teamLevel...)
}

type resolution struct {
	snapshot *snapshot
	// organization reads an organization of the tenant, which a personal
	// model's pipeline may name a model of; nil for an organization's.
	organization func(slug string) *snapshot
	// origin is that of the steps of the virtual or personal models the
	// resolution follows.
	origin domain.StepOrigin
	steps  []domain.PluginStep
	exact  bool
}

// virtual adds the steps of a virtual model's pipeline, then follows the
// virtual model its model node names, as the engine recurses into it. A
// fallback ends the chain: its candidates are real models, and the engine
// never runs a virtual model's pipeline from it
// (xolo/internal/pipeline/model_fallback_executor.go).
func (r *resolution) virtual(vm virtualModel, visited map[string]bool, depth int) {
	if visited[vm.ID] || depth >= maxModelDepth {
		r.exact = false
		return
	}
	visited[vm.ID] = true
	terminal, ok := r.walk(vm.Graph, r.origin, vm.Name)
	if !ok || terminal.Type == nodeModelFallback {
		return
	}
	var data struct {
		ProxyName   string `json:"proxyName"`
		Passthrough bool   `json:"passthrough"`
	}
	if len(terminal.Data) > 0 && json.Unmarshal(terminal.Data, &data) != nil {
		r.exact = false
		return
	}
	if data.Passthrough {
		return
	}
	// A connected model_name port names the model at run time, and the
	// gateway refuses a model node naming no model.
	if data.ProxyName == "" || slices.ContainsFunc(vm.Graph.Edges, func(e edge) bool { return e.Target == terminal.ID && e.TargetPort == modelNamePort }) {
		r.exact = false
		return
	}
	next, virtual, known := r.named(data.ProxyName)
	switch {
	case !known:
		r.exact = false
	case virtual:
		r.virtual(next, visited, depth+1)
	}
}

// named resolves a model name a pipeline holds: a virtual model of the
// snapshot, another model, or a name it cannot tell. The gateway refuses a
// pipeline naming a model qualified with a team (ErrTeamQualifiedReference in
// xolo/internal/http/handler/api/teams.go and the provisioning API), and a
// model node recurses only into the virtual models of the request's
// organization (resolveByName in xolo/internal/pipeline/model_executor.go): a
// name of another organization is a plain model, whose pipeline never runs.
//
// A personal model's pipeline resolves its personal names among the member's
// models, and an organization's model in the organization of the request's
// token, which the chat cannot tell: a name no virtual model of its
// organization holds is a plain model whatever that organization, any other
// is unknown. An organization's pipeline resolves a personal name among the
// requesting member's models, which it does not read.
func (r *resolution) named(name string) (vm virtualModel, virtual, known bool) {
	s := r.snapshot
	org, local, qualified := strings.Cut(name, "/")
	switch {
	case qualified && org == s.slug:
		vm, virtual = s.virtualModels[local]
		// A personal name the member has no model of fails at the gateway.
		return vm, virtual, virtual || !s.personal
	case org == personalOrg, s.personal && !qualified:
		return virtualModel{}, false, false
	case s.personal:
		if o := r.organization(org); o != nil {
			if _, virtual := o.virtualModels[local]; !virtual {
				return virtualModel{}, false, true
			}
		}
		return virtualModel{}, false, false
	case !qualified:
		vm, virtual = s.virtualModels[name]
		return vm, virtual, true
	}
	return virtualModel{}, false, true
}

// walk adds the plugin steps the engine runs before the first node resolving
// a model, which ends its forward pass, and returns that node. It orders the
// nodes as xolo/internal/pipeline/engine.go topoSort does: Kahn's algorithm
// from the graph order, taking a ready node that resolves no model first.
func (r *resolution) walk(g graph, origin domain.StepOrigin, source string) (node, bool) {
	inDegree := make(map[string]int, len(g.Nodes))
	next := make(map[string][]string, len(g.Nodes))
	for _, e := range g.Edges {
		next[e.Source] = append(next[e.Source], e.Target)
		inDegree[e.Target]++
	}
	byID := make(map[string]node, len(g.Nodes))
	var queue []string
	for _, n := range g.Nodes {
		byID[n.ID] = n
		if inDegree[n.ID] == 0 {
			queue = append(queue, n.ID)
		}
	}
	for len(queue) > 0 {
		pick := 0
		for i, id := range queue {
			if !terminal(byID[id].Type) {
				pick = i
				break
			}
		}
		current := byID[queue[pick]]
		queue = slices.Delete(queue, pick, pick+1)
		if terminal(current.Type) {
			// Among model nodes ready at once, the engine takes the first in
			// its stored order, which the API does not give.
			if slices.ContainsFunc(queue, func(id string) bool { return terminal(byID[id].Type) }) {
				r.exact = false
			}
			return current, true
		}
		if current.Type == nodePlugin {
			r.plugin(current, origin, source)
		}
		for _, id := range next[current.ID] {
			inDegree[id]--
			if inDegree[id] == 0 {
				queue = append(queue, id)
			}
		}
	}
	// A pipeline without a model node, or with a cycle, fails at the gateway.
	r.exact = false
	return node{}, false
}

func terminal(nodeType string) bool { return nodeType == nodeModel || nodeType == nodeModelFallback }

func (r *resolution) plugin(n node, origin domain.StepOrigin, source string) {
	var data struct {
		PluginName string          `json:"pluginName"`
		Config     json.RawMessage `json:"config"`
	}
	if json.Unmarshal(n.Data, &data) != nil || data.PluginName == "" {
		r.exact = false
		return
	}
	config := []byte(data.Config)
	if len(bytes.TrimSpace(config)) == 0 || bytes.Equal(config, []byte("null")) {
		config = []byte("{}")
	}
	r.steps = append(r.steps, domain.PluginStep{Plugin: data.PluginName, Origin: origin, Source: source, Config: config})
}
