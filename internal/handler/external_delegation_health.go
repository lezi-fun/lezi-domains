package handler

import (
	"context"
	"encoding/json"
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
	FromCache   bool       `json:"from_cache,omitempty"`
}

// The UI probes delegation at most once a month per zone: the first check
// runs, the result is persisted, and reopening the page within the month
// returns the stored result. A manual force recheck bypasses this.
func delegationNextCheck(checkedAt time.Time) time.Time {
	return checkedAt.AddDate(0, 1, 0)
}

func storedDelegationHealth(z models.ExternalDomain, now time.Time) (delegationHealth, bool) {
	if z.DelegationCheckedAt == nil || z.DelegationState == "" {
		return delegationHealth{}, false
	}
	next := delegationNextCheck(*z.DelegationCheckedAt)
	if !now.Before(next) {
		return delegationHealth{}, false
	}
	var expected, observed []string
	if z.DelegationExpected != "" {
		if json.Unmarshal([]byte(z.DelegationExpected), &expected) != nil {
			return delegationHealth{}, false
		}
	}
	if z.DelegationObserved != "" {
		_ = json.Unmarshal([]byte(z.DelegationObserved), &observed)
	}
	checked := *z.DelegationCheckedAt
	return delegationHealth{
		State: z.DelegationState, Reason: z.DelegationReason,
		Expected: expected, Observed: observed,
		CheckedAt: &checked, NextCheckAt: next, FromCache: true,
	}, true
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

func (c *delegationHealthCache) run(ctx context.Context, key string, uid uint, force bool, fn func() delegationHealth) delegationHealth {
	now := c.now().UTC()
	c.mu.Lock()
	old, exists := c.entries[key]
	if exists && old.running {
		c.mu.Unlock()
		return delegationHealth{State: "checking", Reason: "running", NextCheckAt: now.Add(15 * time.Second)}
	}
	if exists && !force && now.Before(old.value.NextCheckAt) {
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
	if c.active >= 2 || !force && (now.Before(c.nextStart) || now.Before(c.owners[uid])) || !exists && len(c.entries) >= delegationCacheSize || len(c.owners) >= delegationCacheSize || ctx.Err() != nil {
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
	case "healthy", "needs_attention":
	default:
		result.State = "unknown"
		failures = min(old.failures+1, 4)
	}
	result.NextCheckAt = delegationNextCheck(finished)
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
	if err := h.db.WithContext(c.Request.Context()).Select("id", "user_id", "name", "marker", "state",
		"delegation_checked_at", "delegation_state", "delegation_reason", "delegation_expected", "delegation_observed").
		Where("id=? AND user_id=? AND state=?", id, uid, "ready").First(&z).Error; err != nil {
		c.JSON(404, gin.H{"error": "未找到可操作的本人托管域名。"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	force := c.Query("force") == "1"
	// Monthly throttle: a result checked within the last month is returned
	// as stored; the page does not re-probe until the next month, unless
	// the user explicitly forces a recheck. If the zone's expected NS set
	// changed since the stored check, probe again instead of serving stale.
	if !force {
		if stored, ok := storedDelegationHealth(z, time.Now().UTC()); ok {
			if zone, err := h.pdns.GetZone(z.Name); err == nil && extCheckZone(zone, z) {
				current := extZoneNS(z.Name, zone)
				slices.Sort(current)
				storedExpected := slices.Clone(stored.Expected)
				slices.Sort(storedExpected)
				if slices.Equal(current, storedExpected) {
					c.JSON(200, stored)
					return
				}
			} else if len(stored.Expected) == 0 {
				c.JSON(200, stored)
				return
			}
		}
	}
	if h.delegationCache == nil {
		c.JSON(503, gin.H{"error": "暂时无法检查委派状态。"})
		return
	}
	key := fmt.Sprintf("%d/%d/%s/%s", uid, z.ID, z.Name, z.Marker)
	ctx := c.Request.Context()
	status := h.delegationCache.run(ctx, key, uid, force, func() delegationHealth {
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
	// Persist completed probes so the monthly throttle survives restarts
	// and is shared across nodes. Busy/checking placeholders are not stored.
	if status.CheckedAt != nil && status.Reason != "busy" && status.Reason != "running" {
		expectedJSON, _ := json.Marshal(status.Expected)
		observedJSON, _ := json.Marshal(status.Observed)
		_ = h.db.WithContext(ctx).Model(&models.ExternalDomain{}).
			Where("id=? AND user_id=?", z.ID, uid).
			Updates(map[string]any{
				"delegation_checked_at": status.CheckedAt,
				"delegation_state":      status.State,
				"delegation_reason":     status.Reason,
				"delegation_expected":   string(expectedJSON),
				"delegation_observed":   string(observedJSON),
			}).Error
	}
	c.JSON(200, status)
}
