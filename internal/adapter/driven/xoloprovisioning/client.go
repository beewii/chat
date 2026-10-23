package xoloprovisioning

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

const (
	// readTimeout bounds the reads of one organization, every page included.
	// No request waits that long: a read runs on its own, and a caller stops
	// waiting with its context.
	readTimeout = 15 * time.Second
	// retryDelay spaces the reads of an organization whose last read failed.
	retryDelay = 10 * time.Second
	pageLimit  = 100
	maxPages   = 50
	maxPage    = 4 << 20
	maxError   = 64 << 10
	maxEntries = 1024
)

var _ driven.ModelProfiles = (*Client)(nil)

type Client struct {
	baseURL    string
	httpClient *http.Client
	ttl        time.Duration
	// tenantSlug names the gateway tenant every tenant of the chat uses; when
	// empty, a tenant of the chat has the same ID at the gateway, as the
	// control plane provisions both.
	tenantSlug string
	now        func() time.Time

	// tenantMu guards tenantID and is held while the tenant is looked up, so
	// concurrent reads look it up once; reads run detached, bounded by
	// readTimeout.
	tenantMu sync.Mutex
	tenantID string

	mu      sync.Mutex
	entries map[entryKey]*entry
	// loads counts the reads running on their own, which tests await.
	loads sync.WaitGroup
}

// entryKey designates an organization of a tenant, or the personal models of
// a member of a tenant, never both: a member's personal models serve that
// member alone.
type entryKey struct{ tenant, organization, member string }

// entry holds the last snapshot of an organization or member, read at readAt, or the
// failure of its last read when it has none. loading is closed when the
// running read ends.
type entry struct {
	snapshot *snapshot
	readAt   time.Time
	err      error
	expires  time.Time
	loading  chan struct{}
}

// New returns a client of the provisioning API at baseURL. httpClient carries
// the client certificate; ttl is how long the configuration of an
// organization is used before it is read again.
func New(baseURL string, httpClient *http.Client, ttl time.Duration, tenantSlug string) *Client {
	return &Client{baseURL: strings.TrimSuffix(baseURL, "/"), httpClient: httpClient, ttl: ttl, tenantSlug: tenantSlug, now: time.Now, entries: map[entryKey]*entry{}}
}

func (c *Client) ModelProfile(ctx context.Context, owner domain.Owner, model string) (domain.ModelProfile, error) {
	org, rest, qualified := strings.Cut(model, "/")
	var key entryKey
	switch {
	case !qualified || org == "" || rest == "":
		// The gateway lists qualified names only.
		return domain.ModelProfile{}, nil
	case org == personalOrg:
		// A personal model is one of the member the request authenticates:
		// the owner in delegated mode, the token's owner, whom the chat does
		// not know, otherwise.
		if c.tenantSlug != "" || owner.UserID == "" {
			return domain.ModelProfile{}, nil
		}
		key = entryKey{tenant: owner.TenantID, member: owner.UserID}
	case c.tenantSlug != "":
		key = entryKey{organization: org}
	default:
		key = entryKey{tenant: owner.TenantID, organization: org}
	}
	s, readAt, err := c.snapshot(ctx, key)
	if err != nil {
		return domain.ModelProfile{}, err
	}
	var profile domain.ModelProfile
	if s.personal {
		profile = s.personalProfile(rest, func(slug string) *snapshot {
			// Only tells whether the organization has a virtual model of a
			// name; its failure leaves the name unknown.
			organization, _, err := c.snapshot(ctx, entryKey{tenant: owner.TenantID, organization: slug})
			if err != nil {
				return nil
			}
			return organization
		})
	} else {
		profile = s.profile(rest)
	}
	// A snapshot no read confirmed for twice its time to live, while the API
	// fails or after a long idle time, only hints at what the gateway does.
	if c.now().Sub(readAt) > 2*c.ttl {
		profile.Exact = false
	}
	return profile, nil
}

// snapshot returns the configuration of an organization and when it was
// read, read again once its time to live passed. A read runs on its own,
// detached from the request that starts it and bounded by readTimeout, so a
// caller who stops waiting never cuts it short and its result serves the
// next requests. While it runs, the previous snapshot serves at once;
// without one, the caller waits for it as long as its context allows. A
// failed read keeps the previous snapshot, or its failure when there is
// none, and is retried after retryDelay.
func (c *Client) snapshot(ctx context.Context, key entryKey) (*snapshot, time.Time, error) {
	c.mu.Lock()
	e, ok := c.entry(key)
	if !ok {
		c.mu.Unlock()
		return nil, time.Time{}, errCacheFull
	}
	if c.now().Before(e.expires) || (e.loading != nil && e.snapshot != nil) {
		defer c.mu.Unlock()
		if e.snapshot != nil {
			return e.snapshot, e.readAt, nil
		}
		return nil, time.Time{}, e.err
	}
	loading := e.loading
	if loading == nil {
		loading = make(chan struct{})
		e.loading = loading
		c.loads.Add(1)
		go c.load(context.WithoutCancel(ctx), key, e)
		if e.snapshot != nil {
			defer c.mu.Unlock()
			return e.snapshot, e.readAt, nil
		}
	}
	c.mu.Unlock()
	select {
	case <-loading:
	case <-ctx.Done():
		return nil, time.Time{}, fmt.Errorf("%w: %w", domain.ErrProfileUnavailable, ctx.Err())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.snapshot, e.readAt, e.err
}

var errCacheFull = fmt.Errorf("%w: every cached organization is being read", domain.ErrProfileUnavailable)

// entry returns the entry of key, adding it. A full cache is emptied first,
// except for the entries being read; ok is false when they fill it.
func (c *Client) entry(key entryKey) (e *entry, ok bool) {
	if e := c.entries[key]; e != nil {
		return e, true
	}
	if len(c.entries) >= maxEntries {
		for k, old := range c.entries {
			if old.loading == nil {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxEntries {
			return nil, false
		}
	}
	e = &entry{}
	c.entries[key] = e
	return e, true
}

// load reads the organization of key into e, then wakes the callers awaiting
// it.
func (c *Client) load(ctx context.Context, key entryKey, e *entry) {
	defer c.loads.Done()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	s, err := c.read(ctx, key)

	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case err == nil:
		e.snapshot, e.readAt, e.err, e.expires = s, c.now(), nil, c.now().Add(c.ttl)
	case e.snapshot != nil:
		e.expires = c.now().Add(min(retryDelay, c.ttl))
	default:
		e.err, e.expires = err, c.now().Add(min(retryDelay, c.ttl))
	}
	close(e.loading)
	e.loading = nil
}

type collection[T any] struct {
	Items []T `json:"items"`
}

// identified is an item of a /v1/xolo collection.
type identified struct {
	ID string `json:"id"`
}

// item is an item of a collection of the common contract.
type item struct {
	Key struct {
		// TeamID keys a team; ResourceID a resource of a business family.
		TeamID     string `json:"team_id"`
		ResourceID string `json:"resource_id"`
	} `json:"key"`
	Representation json.RawMessage `json:"representation"`
}

// page is a page of a collection of the common contract. Items is a pointer
// so that a body without it reads as malformed, never as an empty
// collection.
type page struct {
	Items      *[]item `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// decode reads a representation into v once it holds every one of keys, none
// null. The API's representations are complete: a missing key would read as
// an empty value and hide what the gateway applies.
func decode(representation json.RawMessage, v any, keys ...string) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(representation, &fields) != nil {
		return errMalformed
	}
	for _, key := range keys {
		if value, ok := fields[key]; !ok || string(value) == "null" {
			return errMalformed
		}
	}
	if json.Unmarshal(representation, v) != nil {
		return errMalformed
	}
	return nil
}

func (c *Client) read(ctx context.Context, key entryKey) (*snapshot, error) {
	tenant, err := c.tenant(ctx, key.tenant)
	if err != nil {
		return nil, err
	}
	if key.member != "" {
		return c.readPersonal(ctx, tenant, key.member)
	}
	var orgs collection[identified]
	if err := c.get(ctx, "/v1/xolo/tenants/"+url.PathEscape(tenant)+"/organizations?slug="+url.QueryEscape(key.organization), &orgs); err != nil {
		return nil, fmt.Errorf("read organization: %w", err)
	}
	if len(orgs.Items) != 1 || orgs.Items[0].ID == "" {
		return nil, fmt.Errorf("%w: organization not provisioned at the gateway", domain.ErrProfileUnavailable)
	}
	// Teams follow the common contract; the rest are Xolo's business
	// resources.
	organization := "/tenants/" + url.PathEscape(tenant) + "/organizations/" + url.PathEscape(orgs.Items[0].ID)
	common, business := "/v1"+organization, "/v1/xolo"+organization
	s := &snapshot{slug: key.organization, teams: map[string]string{}, teamMiddlewares: map[string][]string{}, virtualModels: map[string]virtualModel{}, llmModels: map[string]llmModel{}}

	err = c.list(ctx, common+"/teams", func(i item) error {
		var team struct {
			Slug string `json:"slug"`
		}
		if err := decode(i.Representation, &team, "slug"); err != nil {
			return err
		}
		if team.Slug == "" || i.Key.TeamID == "" {
			return errMalformed
		}
		s.teams[team.Slug] = i.Key.TeamID
		return nil
	})
	if err == nil {
		err = c.list(ctx, business+"/team-settings", func(i item) error {
			var settings struct {
				MiddlewareIDs []string `json:"middleware_ids"`
			}
			if err := decode(i.Representation, &settings, "middleware_ids"); err != nil {
				return err
			}
			// A business family keys its items by resource_id, which is the
			// team's ID for team settings.
			if i.Key.ResourceID == "" {
				return errMalformed
			}
			s.teamMiddlewares[i.Key.ResourceID] = settings.MiddlewareIDs
			return nil
		})
	}
	if err == nil {
		err = c.list(ctx, business+"/middlewares", func(i item) error {
			var mw middleware
			if err := decode(i.Representation, &mw, "name", "enabled", "priority", "applies_to_all", "targets", "graph"); err != nil {
				return err
			}
			if i.Key.ResourceID == "" {
				return errMalformed
			}
			mw.ID = i.Key.ResourceID
			s.middlewares = append(s.middlewares, mw)
			return nil
		})
	}
	if err == nil {
		err = c.list(ctx, business+"/llm-models", func(i item) error {
			var llm struct {
				ProxyName string `json:"proxy_name"`
				Kind      string `json:"kind"`
				Enabled   bool   `json:"enabled"`
			}
			if err := decode(i.Representation, &llm, "proxy_name", "kind", "enabled"); err != nil {
				return err
			}
			if i.Key.ResourceID == "" || llm.ProxyName == "" {
				return errMalformed
			}
			// The gateway resolves a requested name among the enabled models
			// only.
			if llm.Enabled {
				s.llmModels[llm.ProxyName] = llmModel{ID: i.Key.ResourceID, Kind: llm.Kind}
			}
			return nil
		})
	}
	if err == nil {
		err = c.list(ctx, business+"/virtual-models", func(i item) error {
			var vm virtualModel
			if err := decode(i.Representation, &vm, "name", "graph"); err != nil {
				return err
			}
			if i.Key.ResourceID == "" {
				return errMalformed
			}
			vm.ID = i.Key.ResourceID
			s.virtualModels[vm.Name] = vm
			return nil
		})
	}
	if err != nil {
		return nil, fmt.Errorf("read organization configuration: %w", err)
	}
	return s, nil
}

// readPersonal reads the personal models of a member of tenant.
func (c *Client) readPersonal(ctx context.Context, tenant, member string) (*snapshot, error) {
	s := &snapshot{slug: personalOrg, personal: true, virtualModels: map[string]virtualModel{}}
	err := c.list(ctx, "/v1/xolo/tenants/"+url.PathEscape(tenant)+"/members/"+url.PathEscape(member)+"/personal-models", func(i item) error {
		var vm virtualModel
		if err := decode(i.Representation, &vm, "name", "graph"); err != nil {
			return err
		}
		if i.Key.ResourceID == "" {
			return errMalformed
		}
		vm.ID = i.Key.ResourceID
		s.virtualModels[vm.Name] = vm
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read personal models: %w", err)
	}
	return s, nil
}

// tenant returns the gateway's ID of the chat's tenantID, or of the
// configured tenant, read once.
func (c *Client) tenant(ctx context.Context, tenantID string) (string, error) {
	if c.tenantSlug == "" {
		return tenantID, nil
	}
	c.tenantMu.Lock()
	defer c.tenantMu.Unlock()
	if c.tenantID != "" {
		return c.tenantID, nil
	}
	var tenants collection[identified]
	if err := c.get(ctx, "/v1/xolo/tenants?slug="+url.QueryEscape(c.tenantSlug), &tenants); err != nil {
		return "", fmt.Errorf("read tenant: %w", err)
	}
	if len(tenants.Items) != 1 || tenants.Items[0].ID == "" {
		return "", fmt.Errorf("%w: tenant not provisioned at the gateway", domain.ErrProfileUnavailable)
	}
	c.tenantID = tenants.Items[0].ID
	return c.tenantID, nil
}

var errMalformed = fmt.Errorf("%w: malformed configuration", domain.ErrProfileUnavailable)

// list reads every page of a collection of the common contract; its errors
// name the collection.
func (c *Client) list(ctx context.Context, path string, visit func(item) error) error {
	if err := c.pages(ctx, path, visit); err != nil {
		// The collection's name, such as middlewares, carries no identifier.
		return fmt.Errorf("read %s: %w", path[strings.LastIndex(path, "/")+1:], err)
	}
	return nil
}

func (c *Client) pages(ctx context.Context, path string, visit func(item) error) error {
	cursor := ""
	for range maxPages {
		query := url.Values{"limit": {strconv.Itoa(pageLimit)}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var p page
		if err := c.get(ctx, path+"?"+query.Encode(), &p); err != nil {
			return err
		}
		if p.Items == nil {
			return errMalformed
		}
		for _, i := range *p.Items {
			if err := visit(i); err != nil {
				return err
			}
		}
		if p.NextCursor == nil {
			return nil
		}
		if *p.NextCursor == "" {
			return errMalformed
		}
		cursor = *p.NextCursor
	}
	return fmt.Errorf("%w: more than %d pages", domain.ErrProfileUnavailable, maxPages)
}

// get is the only request the client sends: the client certificate may
// write to the whole gateway, and the chat only reads.
func (c *Client) get(ctx context.Context, path string, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %w", domain.ErrProfileUnavailable, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Request-ID", requestID())
	response, err := c.httpClient.Do(request)
	if err != nil {
		// The transport error names the URL only, never a credential.
		return fmt.Errorf("%w: %w", domain.ErrProfileUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, maxError)).Decode(&body)
		return fmt.Errorf("%w: status %d: %s", domain.ErrProfileUnavailable, response.StatusCode, errorCode(body.Error.Code))
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPage+1))
	if err != nil {
		return fmt.Errorf("%w: read response: %w", domain.ErrProfileUnavailable, err)
	}
	if len(data) > maxPage {
		return fmt.Errorf("%w: response larger than %d bytes", domain.ErrProfileUnavailable, maxPage)
	}
	if json.Unmarshal(data, into) != nil {
		return errMalformed
	}
	return nil
}

var errorCodePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func errorCode(code string) string {
	if errorCodePattern.MatchString(code) {
		return code
	}
	return "unknown"
}

func requestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
