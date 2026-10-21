package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beewii/chat/internal/config"
)

type testAddr string

func (a testAddr) Network() string { return "test" }
func (a testAddr) String() string  { return string(a) }

type blockingListener struct {
	once      sync.Once
	closed    chan struct{}
	acceptErr error
}

func newBlockingListener(err error) *blockingListener {
	return &blockingListener{closed: make(chan struct{}), acceptErr: err}
}
func (l *blockingListener) Accept() (net.Conn, error) {
	if l.acceptErr != nil {
		return nil, l.acceptErr
	}
	<-l.closed
	return nil, net.ErrClosed
}
func (l *blockingListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *blockingListener) Addr() net.Addr { return testAddr("listener") }

func TestRunServersStopsPeerAfterUnexpectedFailure(t *testing.T) {
	sentinel := errors.New("listener failed")
	failed := newBlockingListener(sentinel)
	peer := newBlockingListener(nil)
	servers := []runningServer{{name: "public", server: &http.Server{}, listener: failed}, {name: "provisioning", server: &http.Server{}, listener: peer}}
	err := runServers(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second, servers, nil)
	if err == nil || !strings.Contains(err.Error(), "public") {
		t.Fatalf("error=%v", err)
	}
	select {
	case <-peer.closed:
	default:
		t.Fatal("peer listener was not stopped")
	}
}

func TestRunServersGracefullyStopsAllOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	first, second := newBlockingListener(nil), newBlockingListener(nil)
	err := runServers(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second, []runningServer{{name: "public", server: &http.Server{}, listener: first}, {name: "provisioning", server: &http.Server{}, listener: second}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, listener := range []*blockingListener{first, second} {
		select {
		case <-listener.closed:
		default:
			t.Fatal("listener remained open")
		}
	}
}

// The drain runs once the servers stopped, within the shutdown timeout, and
// a drain that outlasts it fails the shutdown.
func TestRunServersDrainsWithinTheShutdownTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	listener := newBlockingListener(nil)
	err := runServers(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), 50*time.Millisecond, []runningServer{{name: "public", server: &http.Server{}, listener: listener}}, func(ctx context.Context) error {
		select {
		case <-listener.closed:
		default:
			t.Error("drain ran before the servers stopped")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("drain has no deadline")
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error=%v", err)
	}
}

// The brand is loaded before the database pool opens, so a bad file stops
// serve with a brand error and nothing else to unwind.
func TestServeRefusesAnInvalidBrandBeforeOpeningAnything(t *testing.T) {
	cfg := config.Config{BrandName: "Chat", BrandLogoFile: filepath.Join(t.TempDir(), "missing.svg"), DatabaseURL: "postgres://unreachable.invalid:1/chat"}
	err := serve(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), BuildInfo{})
	if err == nil || !strings.Contains(err.Error(), "load brand") {
		t.Fatalf("serve error = %v", err)
	}
}
