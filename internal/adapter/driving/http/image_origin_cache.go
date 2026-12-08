package httpadapter

import (
	"context"
	"sync"
	"time"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

type imageOriginCacheEntry struct {
	origins []string
	expires time.Time
}

// cachedImageOrigins memoizes the origins every authenticated render reads,
// per tenant, for the tenant cache window. An addition or a removal clears
// the tenant's entry on this instance; another instance sees it once its
// window ends. A failed read is cached as no origin for the window, so a
// degraded database is asked, and the failure logged, once per window and
// tenant while every image stays out. A read that a change overtook is
// returned but not cached: the generation of the tenant, which every change
// bumps, must be the one the read started from.
type cachedImageOrigins struct {
	imageOriginManager
	ttl         time.Duration
	now         func() time.Time
	mutex       sync.Mutex
	entries     map[string]imageOriginCacheEntry
	generations map[string]uint64
}

func newCachedImageOrigins(inner imageOriginManager, ttl time.Duration) *cachedImageOrigins {
	return &cachedImageOrigins{imageOriginManager: inner, ttl: ttl, now: time.Now,
		entries: make(map[string]imageOriginCacheEntry), generations: make(map[string]uint64)}
}

func (c *cachedImageOrigins) Allowed(ctx context.Context, tenantID string) ([]string, error) {
	c.mutex.Lock()
	entry, ok := c.entries[tenantID]
	generation := c.generations[tenantID]
	c.mutex.Unlock()
	if ok && entry.expires.After(c.now()) {
		return entry.origins, nil
	}
	origins, err := c.imageOriginManager.Allowed(ctx, tenantID)
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.generations[tenantID] != generation {
		return origins, err
	}
	// Tenant IDs come from resolved tenants, so the map stays small; the
	// same cap as the tenant cache still bounds it. Generations are kept
	// only for tenants whose owner changed the list on this instance.
	if len(c.entries) >= tenantCacheMaxEntries {
		clear(c.entries)
	}
	c.entries[tenantID] = imageOriginCacheEntry{origins: origins, expires: c.now().Add(c.ttl)}
	return origins, err
}

func (c *cachedImageOrigins) Add(ctx context.Context, actor tenantdomain.Actor, origin string) (tenantdomain.ImageOrigin, bool, error) {
	item, added, err := c.imageOriginManager.Add(ctx, actor, origin)
	c.forget(actor.TenantID)
	return item, added, err
}

func (c *cachedImageOrigins) Remove(ctx context.Context, actor tenantdomain.Actor, origin string) (bool, error) {
	removed, err := c.imageOriginManager.Remove(ctx, actor, origin)
	c.forget(actor.TenantID)
	return removed, err
}

func (c *cachedImageOrigins) forget(tenantID string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	delete(c.entries, tenantID)
	c.generations[tenantID]++
}
