// Command ui-plugin is a test fixture that serves a UI through
// pluginsdk.ServeWithUI, echoing what the host states about each request.
// While a file named after it with a .slow suffix exists, Describe stalls;
// with a .hang suffix, the process stalls before it announces its address.
// Tests use them to hold a restart in progress.
package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/beewii/chat/pkg/pluginsdk"
)

type fixture struct{}

func (fixture) Describe(ctx context.Context) (pluginsdk.Descriptor, error) {
	if _, err := os.Stat(os.Args[0] + ".slow"); err == nil {
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
	}
	return pluginsdk.Descriptor{Name: "ui-plugin", Version: "0.0.0"}, nil
}

func main() {
	if _, err := os.Stat(os.Args[0] + ".hang"); err == nil {
		time.Sleep(time.Minute)
	}
	pluginsdk.ServeWithUI(fixture{}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := pluginsdk.RequestFromContext(r.Context())
		_, _ = io.WriteString(w, "ui-plugin "+r.URL.Path+" tenant="+request.TenantID+" base="+request.BasePath)
	}))
}
