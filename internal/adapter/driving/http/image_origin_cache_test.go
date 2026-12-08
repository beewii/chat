package httpadapter

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

type countingImageOrigins struct {
	origins map[string][]string
	err     error
	reads   int
}

func (c *countingImageOrigins) List(context.Context, tenantdomain.Actor) ([]tenantdomain.ImageOrigin, error) {
	return nil, nil
}

func (c *countingImageOrigins) Allowed(_ context.Context, tenantID string) ([]string, error) {
	c.reads++
	if c.err != nil {
		return nil, c.err
	}
	return slices.Clone(c.origins[tenantID]), nil
}

func (c *countingImageOrigins) Add(_ context.Context, actor tenantdomain.Actor, origin string) (tenantdomain.ImageOrigin, bool, error) {
	c.origins[actor.TenantID] = append(c.origins[actor.TenantID], origin)
	return tenantdomain.ImageOrigin{TenantID: actor.TenantID, Origin: origin}, true, nil
}

func (c *countingImageOrigins) Remove(_ context.Context, actor tenantdomain.Actor, origin string) (bool, error) {
	c.origins[actor.TenantID] = slices.DeleteFunc(c.origins[actor.TenantID], func(o string) bool { return o == origin })
	return true, nil
}

func TestCachedImageOriginsReadOncePerWindowAndTenant(t *testing.T) {
	ctx := context.Background()
	inner := &countingImageOrigins{origins: map[string][]string{"a": {"https://media.example.com"}, "b": nil}}
	cache := newCachedImageOrigins(inner, time.Second)
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return now }
	for range 3 {
		if got, err := cache.Allowed(ctx, "a"); err != nil || !slices.Equal(got, []string{"https://media.example.com"}) {
			t.Fatalf("Allowed(a) = %v, %v", got, err)
		}
		if got, err := cache.Allowed(ctx, "b"); err != nil || len(got) != 0 {
			t.Fatalf("Allowed(b) = %v, %v", got, err)
		}
	}
	if inner.reads != 2 {
		t.Fatalf("reads within the window = %d, want 2", inner.reads)
	}
	now = now.Add(time.Second)
	if _, err := cache.Allowed(ctx, "a"); err != nil || inner.reads != 3 {
		t.Fatalf("reads after the window = %d, %v", inner.reads, err)
	}
}

func TestCachedImageOriginsForgetATenantOnAChange(t *testing.T) {
	ctx := context.Background()
	inner := &countingImageOrigins{origins: map[string][]string{}}
	cache := newCachedImageOrigins(inner, time.Hour)
	owner := tenantdomain.Actor{TenantID: "a"}
	if got, _ := cache.Allowed(ctx, "a"); len(got) != 0 {
		t.Fatalf("Allowed before = %v", got)
	}
	if _, _, err := cache.Add(ctx, owner, "https://media.example.com"); err != nil {
		t.Fatal(err)
	}
	if got, _ := cache.Allowed(ctx, "a"); !slices.Equal(got, []string{"https://media.example.com"}) {
		t.Fatalf("Allowed after an addition = %v", got)
	}
	if _, err := cache.Remove(ctx, owner, "https://media.example.com"); err != nil {
		t.Fatal(err)
	}
	if got, _ := cache.Allowed(ctx, "a"); len(got) != 0 {
		t.Fatalf("Allowed after a removal = %v", got)
	}
}

func TestCachedImageOriginsReportAFailedReadOncePerWindow(t *testing.T) {
	ctx := context.Background()
	inner := &countingImageOrigins{origins: map[string][]string{"a": {"https://media.example.com"}}, err: errors.New("database unavailable")}
	cache := newCachedImageOrigins(inner, time.Hour)
	if got, err := cache.Allowed(ctx, "a"); err == nil || len(got) != 0 {
		t.Fatalf("first failed read = %v, %v", got, err)
	}
	if got, err := cache.Allowed(ctx, "a"); err != nil || len(got) != 0 || inner.reads != 1 {
		t.Fatalf("cached failure = %v, %v after %d reads", got, err, inner.reads)
	}
}

// blockingImageOrigins holds a read until the test releases it, so a change
// can land while the read is in flight.
type blockingImageOrigins struct {
	countingImageOrigins
	started, release chan struct{}
}

func (b *blockingImageOrigins) Allowed(ctx context.Context, tenantID string) ([]string, error) {
	origins, err := b.countingImageOrigins.Allowed(ctx, tenantID)
	if b.started != nil {
		b.started <- struct{}{}
		<-b.release
	}
	return origins, err
}

func TestCachedImageOriginsKeepNoReadAChangeOvertook(t *testing.T) {
	ctx := context.Background()
	inner := &blockingImageOrigins{countingImageOrigins: countingImageOrigins{origins: map[string][]string{"a": {"https://media.example.com"}}},
		started: make(chan struct{}), release: make(chan struct{})}
	cache := newCachedImageOrigins(inner, time.Hour)
	stale := make(chan []string)
	go func() {
		origins, _ := cache.Allowed(ctx, "a")
		stale <- origins
	}()
	<-inner.started
	// The removal commits and clears the cache while the read is in flight.
	if _, err := cache.Remove(ctx, tenantdomain.Actor{TenantID: "a"}, "https://media.example.com"); err != nil {
		t.Fatal(err)
	}
	inner.started = nil
	close(inner.release)
	if got := <-stale; !slices.Equal(got, []string{"https://media.example.com"}) {
		t.Fatalf("the overtaken read returned %v", got)
	}
	if got, err := cache.Allowed(ctx, "a"); err != nil || len(got) != 0 {
		t.Fatalf("Allowed after the removal = %v, %v: the overtaken read was cached", got, err)
	}
}
