package handler

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/models"
)

type delegationHealth struct {
	State       string     `json:"state"`
	Reason      string     `json:"reason,omitempty"`
	Expected    []string   `json:"expected_nameservers,omitempty"`
	Observed    []string   `json:"observed_nameservers,omitempty"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	NextCheckAt time.Time  `json:"next_check_at"`
}
type delegationHealthEntry struct {
	value    delegationHealth
	running  bool
	failures int
}
type delegationHealthCache struct {
	mu        sync.Mutex
	entries   map[string]delegationHealthEntry
	owners    map[uint]time.Time
	active    int
	nextStart time.Time
	now       func() time.Time
}

func newDelegationHealthCache() *delegationHealthCache {
	return &delegationHealthCache{entries: map[string]delegationHealthEntry{}, owners: map[uint]time.Time{}, now: time.Now}
}

const delegationCacheSize = 512

func (c *delegationHealthCache) run(ctx context.Context, key string, uid uint, fn func() delegationHealth) delegationHealth {
	now := c.now().UTC()
	c.mu.Lock()
	old, exists := c.entries[key]
	if exists && old.running {
		c.mu.Unlock()
		return delegationHealth{State: "checking", Reason: "running", NextCheckAt: now.Add(15 * time.Second)}
	}
	if exists && now.Before(old.value.NextCheckAt) {
		c.mu.Unlock()
		return old.value
	}
	// Bound new work globally, per account, per zone, and total cache size.
	// A rapid manual refresh or many open tabs cannot force new DNS walks.
	for id, t := range c.owners {
		if !now.Before(t) {
			delete(c.owners, id)
		}
	}
	if len(c.entries) >= delegationCacheSize && !exists {
		for k, e := range c.entries {
			if !e.running && !now.Before(e.value.NextCheckAt) {
				delete(c.entries, k)
				break
			}
		}
	}
	if c.active >= 2 || now.Before(c.nextStart) || now.Before(c.owners[uid]) || !exists && len(c.entries) >= delegationCacheSize || len(c.owners) >= delegationCacheSize || ctx.Err() != nil {
		c.mu.Unlock()
		return delegationHealth{State: "unknown", Reason: "busy", NextCheckAt: now.Add(30 * time.Second)}
	}
	c.entries[key] = delegationHealthEntry{running: true, failures: old.failures}
	c.owners[uid] = now.Add(20 * time.Second)
	c.nextStart = now.Add(3 * time.Second)
	c.active++
	c.mu.Unlock()
	result := fn()
	finished := c.now().UTC()
	result.CheckedAt = &finished
	failures := 0
	switch result.State {
	case "healthy":
		result.NextCheckAt = finished.Add(10 * time.Minute)
	case "needs_attention":
		result.NextCheckAt = finished.Add(2 * time.Minute)
	default:
		result.State = "unknown"
		failures = min(old.failures+1, 4)
		result.NextCheckAt = finished.Add(time.Duration(30*(1<<failures)) * time.Second)
	}
	c.mu.Lock()
	c.active--
	c.entries[key] = delegationHealthEntry{value: result, failures: failures}
	c.mu.Unlock()
	return result
}

// Ownership is checked on *each* request, even a cached result. The actual
// account-marked authority and expected NS are re-read at each fresh probe;
// cache entries are isolated by immutable owner/zone identity. The UI also
// compares the expected NS of the result with the current records snapshot.
func (h *ExternalDomainHandler) DelegationHealth(c *gin.Context) {
	h, cancel := h.forRequest(c)
	defer cancel()
	uid, ok := extActor(c)
	if !ok {
		return
	}
	id, ok := extID(c, "domainId")
	if !ok {
		return
	}
	var z models.ExternalDomain
	if err := h.db.WithContext(c.Request.Context()).Select("id", "user_id", "name", "marker", "state").Where("id=? AND user_id=? AND state=?", id, uid, "ready").First(&z).Error; err != nil {
		c.JSON(404, gin.H{"error": "未找到可操作的本人托管域名。"})
		return
	}
	if h.delegationCache == nil {
		c.JSON(503, gin.H{"error": "暂时无法检查委派状态。"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	key := fmt.Sprintf("%d/%d/%s/%s", uid, z.ID, z.Name, z.Marker)
	ctx := c.Request.Context()
	status := h.delegationCache.run(ctx, key, uid, func() delegationHealth {
		zone, err := h.pdns.GetZone(z.Name)
		if err != nil || !extCheckZone(zone, z) {
			return delegationHealth{State: "unknown", Reason: "local_zone_unconfirmed"}
		}
		expected := extZoneNS(z.Name, zone)
		if len(expected) < 2 || len(expected) > 8 || !extCheckAuthority(z.Name, zone, expected) {
			return delegationHealth{State: "unknown", Reason: "local_zone_unconfirmed", Expected: expected}
		}
		slices.Sort(expected)
		probe := delegationProbe{ask: h.delegationAsk, lookup: h.lookup, roots: delegationRoots}
		finding := probe.check(ctx, z.Name, expected)
		return delegationHealth{State: finding.State, Reason: finding.Reason, Expected: expected, Observed: finding.Observed}
	})
	c.JSON(200, status)
}
