package pluginhost

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestManager(t *testing.T, dir string, logs *bytes.Buffer) *Manager {
	t.Helper()
	return New(Options{Dir: dir, StartTimeout: 5 * time.Second, RestartCooldown: time.Second, Logger: slog.New(slog.NewTextHandler(logs, nil))})
}

func TestStartWithAMissingOrEmptyDirectoryOnlyWarns(t *testing.T) {
	for name, dir := range map[string]string{"missing": filepath.Join(t.TempDir(), "missing"), "empty": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			manager := newTestManager(t, dir, &logs)
			if err := manager.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(manager.Plugins()) != 0 || !bytes.Contains(logs.Bytes(), []byte("level=WARN")) {
				t.Fatalf("plugins=%v logs=%s", manager.Plugins(), logs.String())
			}
			manager.Shutdown()
			manager.Shutdown()
		})
	}
}

func TestStartFailsOnAnUnusableDirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unreadable := t.TempDir()
	if err := os.Chmod(unreadable, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })
	writable := t.TempDir()
	if err := os.Chmod(writable, 0o777); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"file": file, "unreadable": unreadable, "writable by others": writable} {
		t.Run(name, func(t *testing.T) {
			if name == "unreadable" && os.Geteuid() == 0 {
				t.Skip("root reads any directory")
			}
			var logs bytes.Buffer
			if err := newTestManager(t, dir, &logs).Start(t.Context()); err == nil {
				t.Fatal("Start error = nil")
			}
		})
	}
}

func TestStartRunsOnceAndNotAfterShutdown(t *testing.T) {
	var logs bytes.Buffer
	manager := newTestManager(t, t.TempDir(), &logs)
	if err := manager.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(t.Context()); err == nil {
		t.Fatal("second Start error = nil")
	}
	closed := newTestManager(t, t.TempDir(), &logs)
	closed.Shutdown()
	if err := closed.Start(t.Context()); err == nil {
		t.Fatal("Start after Shutdown error = nil")
	}
}

func TestStartSkipsAPluginThatFailsTheHandshake(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "broken"), 0o755)
	var logs bytes.Buffer
	manager := newTestManager(t, dir, &logs)
	if err := manager.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer manager.Shutdown()
	if len(manager.Plugins()) != 0 || !bytes.Contains(logs.Bytes(), []byte("plugin not loaded")) {
		t.Fatalf("plugins=%v logs=%s", manager.Plugins(), logs.String())
	}
}

func TestUITargetOfAnUnknownPlugin(t *testing.T) {
	var logs bytes.Buffer
	manager := newTestManager(t, t.TempDir(), &logs)
	if _, err := manager.UITarget(t.Context(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

// A request waiting behind a restart in progress gives up when its context
// ends, so the proxy can still answer before the public write deadline.
func TestUITargetStopsWaitingForARestartWhenTheRequestEnds(t *testing.T) {
	var logs bytes.Buffer
	manager := newTestManager(t, t.TempDir(), &logs)
	loaded := &entry{restart: make(chan struct{}, 1)}
	manager.entries["slow"] = loaded
	loaded.restart <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := manager.UITarget(ctx, "slow"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("UITarget behind a restart error = %v, want ErrUnavailable", err)
	}
	if waited := time.Since(started); waited > 2*time.Second {
		t.Fatalf("UITarget waited %s past the request deadline", waited)
	}
}
