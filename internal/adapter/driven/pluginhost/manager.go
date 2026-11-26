package pluginhost

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/beewii/chat/pkg/pluginsdk"
	"github.com/beewii/chat/pkg/pluginsdk/pluginv1"
)

var (
	// ErrNotFound reports an unknown plugin or one that serves no UI.
	ErrNotFound = errors.New("plugin not found")
	// ErrUnavailable reports a plugin that is not running and cannot be
	// restarted now.
	ErrUnavailable = errors.New("plugin unavailable")
)

// Options configure a Manager. Logger is required. Settings backs the Host
// service; SecretsEnabled reports that its secret methods have a key.
type Options struct {
	Dir             string
	StartTimeout    time.Duration
	RestartCooldown time.Duration
	MemLimit        string
	LogLevel        slog.Level
	Logger          *slog.Logger
	Settings        Settings
	SecretsEnabled  bool
}

// Plugin describes a loaded plugin.
type Plugin struct {
	Name        string
	Version     string
	DisplayName string
	Description string
	HasUI       bool
}

// Target is where the UI of a running plugin listens, on 127.0.0.1, and the
// token each request to it must carry.
type Target struct {
	Port  uint32
	Token string
}

// Manager runs the plugins of one directory. life ends with Shutdown, which
// waits for the restarts tracked by restarts.
type Manager struct {
	options Options

	life     context.Context
	end      context.CancelFunc
	restarts sync.WaitGroup

	mu      sync.Mutex
	root    string
	entries map[string]*entry
	started bool
	closed  bool
}

// entry is one plugin. restart, a one-slot semaphore, serializes restarts,
// which can last a whole start timeout, and guards launched; a caller waits
// for it only while its context lives. mu guards plugin, client and target
// only briefly, so Plugins and Shutdown never wait for a restart.
type entry struct {
	restart  chan struct{}
	mu       sync.Mutex
	plugin   Plugin
	client   *goplugin.Client
	target   Target
	launched time.Time
}

func (e *entry) state() (Plugin, *goplugin.Client, Target) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plugin, e.client, e.target
}

func New(options Options) *Manager {
	life, end := context.WithCancel(context.Background())
	return &Manager{options: options, life: life, end: end, entries: map[string]*entry{}}
}

// Start launches every plugin found in the directory, once. An unreadable
// directory, or one writable by group or others, is an error. Start stops
// launching when ctx is done.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.started || m.closed {
		m.mu.Unlock()
		return errors.New("plugin manager already started or shut down")
	}
	m.started = true
	m.mu.Unlock()
	logger := m.options.Logger
	root, candidates, err := scan(m.options.Dir, logger)
	if errors.Is(err, fs.ErrNotExist) {
		logger.WarnContext(ctx, "plugins directory not found, no plugin loaded", "dir", m.options.Dir)
		return nil
	}
	if err != nil {
		return fmt.Errorf("scan plugins directory: %w", err)
	}
	if len(candidates) == 0 {
		logger.WarnContext(ctx, "no plugin found", "dir", m.options.Dir)
	}
	m.mu.Lock()
	m.root = root
	m.mu.Unlock()
	for _, found := range candidates {
		if ctx.Err() != nil || m.isClosed() {
			return nil
		}
		// The checks of the scan are repeated just before the launch: an
		// earlier plugin's handshake can take a whole start timeout.
		if err := checkDirectory(root); err != nil {
			// The plugins already launched would outlive a failed Start.
			m.Shutdown()
			return err
		}
		name := found.name
		found, err := inspect(root, name)
		if err != nil {
			logger.WarnContext(ctx, "plugin skipped", "plugin", name, "reason", err.Error())
			continue
		}
		started := time.Now()
		loaded, err := m.launch(ctx, found)
		if err != nil {
			logger.WarnContext(ctx, "plugin not loaded", "plugin", found.name, "error", err)
			continue
		}
		loaded.launched = started
		plugin := loaded.plugin
		m.mu.Lock()
		closed := m.closed
		if !closed {
			m.entries[found.name] = loaded
		}
		m.mu.Unlock()
		if closed {
			loaded.client.Kill()
			return nil
		}
		logger.InfoContext(ctx, "plugin loaded", "plugin", found.name, "version", plugin.Version, "ui", plugin.HasUI)
	}
	return nil
}

// Plugins lists the loaded plugins by name.
func (m *Manager) Plugins() []Plugin {
	m.mu.Lock()
	entries := make([]*entry, 0, len(m.entries))
	for _, loaded := range m.entries {
		entries = append(entries, loaded)
	}
	m.mu.Unlock()
	plugins := make([]Plugin, 0, len(entries))
	for _, loaded := range entries {
		plugin, _, _ := loaded.state()
		plugins = append(plugins, plugin)
	}
	slices.SortFunc(plugins, func(a, b Plugin) int { return strings.Compare(a.Name, b.Name) })
	return plugins
}

// UITarget returns the UI of a plugin, restarting the plugin first when its
// process has exited and the restart cooldown, counted from its previous
// start attempt, has elapsed. A caller stops waiting, with ErrUnavailable,
// once ctx ends; a restart it started carries on for the next caller.
func (m *Manager) UITarget(ctx context.Context, name string) (Target, error) {
	m.mu.Lock()
	loaded, root := m.entries[name], m.root
	m.mu.Unlock()
	if loaded == nil {
		return Target{}, ErrNotFound
	}
	select {
	case loaded.restart <- struct{}{}:
	case <-ctx.Done():
		return Target{}, ErrUnavailable
	}
	plugin, client, target := loaded.state()
	switch {
	case !plugin.HasUI:
		<-loaded.restart
		return Target{}, ErrNotFound
	// A request cancelled while it waited gets no target and must not use up
	// the cooldown.
	case ctx.Err() != nil:
		<-loaded.restart
		return Target{}, ErrUnavailable
	case !client.Exited():
		<-loaded.restart
		return target, nil
	case time.Since(loaded.launched) < m.options.RestartCooldown:
		<-loaded.restart
		return Target{}, ErrUnavailable
	}
	// Counted under mu with the closed check, so Shutdown waits for every
	// restart it did not refuse.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-loaded.restart
		return Target{}, ErrUnavailable
	}
	m.restarts.Add(1)
	m.mu.Unlock()
	loaded.launched = time.Now()
	type result struct {
		target Target
		err    error
	}
	done := make(chan result, 1)
	// The restart serves every caller waiting on it, so the request that
	// starts it must not cancel it: Shutdown does, and handshake bounds it by
	// the start timeout. It releases the semaphore when it ends.
	restartCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(m.life, cancel)
	go func() {
		defer m.restarts.Done()
		defer func() { <-loaded.restart }()
		defer cancel()
		defer stop()
		target, err := m.restart(restartCtx, loaded, client, root, name)
		done <- result{target, err}
	}()
	select {
	case restarted := <-done:
		return restarted.target, restarted.err
	case <-ctx.Done():
		return Target{}, ErrUnavailable
	}
}

// restart replaces the exited client of loaded with a new process of the
// plugin, revalidated in root.
func (m *Manager) restart(ctx context.Context, loaded *entry, exited *goplugin.Client, root, name string) (Target, error) {
	logger := m.options.Logger
	logger.WarnContext(ctx, "plugin exited, restarting", "plugin", name)
	err := checkDirectory(root)
	var found candidate
	if err == nil {
		found, err = inspect(root, name)
	}
	if err != nil {
		logger.WarnContext(ctx, "plugin not restarted", "plugin", name, "error", err)
		return Target{}, ErrUnavailable
	}
	restarted, err := m.launch(ctx, found)
	if err != nil {
		logger.WarnContext(ctx, "plugin not restarted", "plugin", name, "error", err)
		return Target{}, ErrUnavailable
	}
	exited.Kill()
	// Shutdown sets closed before it takes mu, so a client published here
	// after the check is killed by Shutdown.
	loaded.mu.Lock()
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if !closed {
		loaded.plugin, loaded.client, loaded.target = restarted.plugin, restarted.client, restarted.target
	}
	loaded.mu.Unlock()
	if closed {
		restarted.client.Kill()
		return Target{}, ErrUnavailable
	}
	logger.InfoContext(ctx, "plugin restarted", "plugin", name)
	if !restarted.plugin.HasUI {
		return Target{}, ErrNotFound
	}
	return restarted.target, nil
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// Shutdown stops every plugin concurrently, cancels the restarts in progress
// and waits for them, so no plugin outlives it. Later starts and restarts are
// refused.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	entries := make([]*entry, 0, len(m.entries))
	for _, loaded := range m.entries {
		entries = append(entries, loaded)
	}
	m.mu.Unlock()
	m.end()
	var stopping sync.WaitGroup
	for _, loaded := range entries {
		stopping.Go(func() {
			loaded.mu.Lock()
			defer loaded.mu.Unlock()
			loaded.client.Kill()
		})
	}
	stopping.Wait()
	// A cancelled restart kills its own child, and one that completes sees
	// closed and kills it.
	m.restarts.Wait()
	m.options.Logger.Info("plugins stopped", "count", len(entries))
}

// launch starts one plugin and runs Describe and Initialize under the start
// timeout. ctx bounds only these calls: the child outlives it.
func (m *Manager) launch(ctx context.Context, found candidate) (*entry, error) {
	// starting ends only when the handshake is abandoned, such as by Shutdown
	// during a restart: os/exec then kills the process, which ends go-plugin's
	// wait for its address. client.Kill cannot, since that wait holds the
	// client lock. A plugin that starts keeps running until client.Kill.
	starting, abandon := context.WithCancel(context.Background())
	cmd := exec.CommandContext(starting, found.path)
	cmd.Env = pluginEnv(m.options.LogLevel, m.options.MemLimit)
	bindToHost(cmd)
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig:  pluginsdk.Handshake(),
		Plugins:          pluginsdk.Plugins(),
		Cmd:              cmd,
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		AutoMTLS:         true,
		SkipHostEnv:      true,
		StartTimeout:     m.options.StartTimeout,
		Logger:           pluginLogger(m.options.Logger, found.name, m.options.LogLevel),
	})
	host := &hostServer{plugin: found.name, settings: m.options.Settings, secrets: m.options.SecretsEnabled, logger: m.options.Logger}
	stop := context.AfterFunc(ctx, abandon)
	loaded, err := handshake(ctx, client, host, m.options.StartTimeout)
	if !stop() && err == nil {
		err = fmt.Errorf("start: %w", context.Cause(ctx))
	}
	if err != nil {
		abandon()
		client.Kill()
		return nil, err
	}
	return loaded, nil
}

// handshake serves host only once the plugin has described itself under the
// name host is bound to.
func handshake(ctx context.Context, client *goplugin.Client, host *hostServer, timeout time.Duration) (*entry, error) {
	name := host.plugin
	protocol, err := client.Client()
	if err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	raw, err := protocol.Dispense(pluginsdk.PluginKey)
	if err != nil {
		return nil, fmt.Errorf("dispense: %w", err)
	}
	plugin, ok := raw.(*pluginsdk.Client)
	if !ok {
		return nil, fmt.Errorf("unexpected plugin client %T", raw)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	descriptor, err := plugin.Plugin.Describe(ctx, &pluginv1.DescribeRequest{})
	if err != nil {
		return nil, fmt.Errorf("describe: %w", err)
	}
	if descriptor.GetName() != name {
		return nil, fmt.Errorf("the plugin describes itself as %q, not as its file name", descriptor.GetName())
	}
	brokerID := plugin.Broker.NextId()
	go plugin.Broker.AcceptAndServe(brokerID, func(options []grpc.ServerOption) *grpc.Server {
		server := grpc.NewServer(options...)
		pluginv1.RegisterHostServer(server, host)
		return server
	})
	token := rand.Text()
	response, err := plugin.Plugin.Initialize(ctx, &pluginv1.InitializeRequest{HostBrokerId: brokerID, UiToken: token})
	if err != nil {
		return nil, fmt.Errorf("initialize: %w", err)
	}
	if response.GetUiPort() > 65535 {
		return nil, fmt.Errorf("initialize: UI port %d is not a TCP port", response.GetUiPort())
	}
	return &entry{
		plugin: Plugin{
			Name:        descriptor.GetName(),
			Version:     descriptor.GetVersion(),
			DisplayName: descriptor.GetDisplayName(),
			Description: descriptor.GetDescription(),
			HasUI:       response.GetUiPort() != 0,
		},
		client:  client,
		target:  Target{Port: response.GetUiPort(), Token: token},
		restart: make(chan struct{}, 1),
	}, nil
}
