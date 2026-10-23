package domain

import "errors"

// ErrProfileUnavailable means the gateway's configuration of a model could
// not be read.
var ErrProfileUnavailable = errors.New("chat model profile unavailable")

// PluginPseudonymizer names the gateway plugin that pseudonymizes the
// requests it receives and restores the values in its replies.
const PluginPseudonymizer = "pseudonymizer"

// StepOrigin tells which kind of gateway pipeline holds a step.
type StepOrigin string

const (
	OriginMiddleware    StepOrigin = "middleware"
	OriginVirtualModel  StepOrigin = "virtual_model"
	OriginPersonalModel StepOrigin = "personal_model"
)

// PluginStep is one plugin the gateway runs on a request before the model
// answers. Config is the plugin's configuration as the gateway stores it, a
// JSON object the core relays without reading; it never holds the plugin's
// secrets.
type PluginStep struct {
	Plugin string
	Origin StepOrigin
	// Source names the middleware, virtual model or personal model holding
	// the step.
	Source string
	Config []byte
}

// ModelProfile is what the gateway applies to the requests of one model: its
// plugin steps in the order they run. Exact is false when a rule could not be
// resolved, so Steps may hold a step that does not run, or miss one that does.
type ModelProfile struct {
	Steps []PluginStep
	Exact bool
}

// StepsOf returns the steps of plugin, in the order they run.
func (p ModelProfile) StepsOf(plugin string) []PluginStep {
	var steps []PluginStep
	for _, step := range p.Steps {
		if step.Plugin == plugin {
			steps = append(steps, step)
		}
	}
	return steps
}
