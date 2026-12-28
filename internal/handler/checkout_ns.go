package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

var errInitialNS = errors.New("Initial nameserver configuration changed or is unavailable. Confirm a new preview.")

// Do not change external registrar/parent adapter registration semantics.
// Only locally controlled parents can directly delegate to this snapshot.
func checkoutNSSupported(rd *models.RootDomain) bool {
	return rd != nil && rd.IsActive && !plugins.RemoteParent(rd) && rd.DNSPluginID == "" && rd.UseDefaultNameservers
}

func checkedInitialNS(tx *gorm.DB, cfg *config.Config, rd *models.RootDomain, uid uint, label string, s *models.InitialNSSelection, confirm bool) ([]string, error) {
	if s == nil || !checkoutNSSupported(rd) || len(s.Input) > wasmplugin.MaxConfigSize || !isValidSubdomain(label) {
		return nil, errInitialNS
	}
	domain := label + "." + rd.Domain
	if !wasmstore.ValidHost(domain) {
		return nil, errInitialNS
	}
	release, err := wasmstore.Acquire()
	if err != nil {
		return nil, errInitialNS
	}
	defer release()
	ns, err := wasmstore.PreviewCheckout(tx.Statement.Context, tx, cfg, s.ID, s.Digest, uid, domain, s.Input)
	if err != nil {
		return nil, errInitialNS
	}
	// No glue is provisioned. Do not accept circular in-bailiwick nameservers.
	for _, host := range ns {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return nil, errInitialNS
		}
	}
	// A site-managed zone must not be represented as an external NS snapshot.
	// If the plugin computes site defaults, the user should explicitly select
	// site-managed DNS (whose names may change as administrators rotate NS).
	if sameNameservers(ns, plugins.DefaultNS(cfg, rd)) {
		return nil, errInitialNS
	}
	if confirm && (len(s.Nameservers) != len(ns) || !sameNameservers(s.Nameservers, ns)) {
		return nil, errInitialNS
	}
	return ns, nil
}

func (h *OrderHandler) PreviewNameservers(c *gin.Context) {
	uid, ok := middleware.GetUserID(c)
	if !ok {
		c.Status(401)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, wasmplugin.MaxConfigSize+4096)
	var q struct {
		Root      uint                       `json:"root_domain_id"`
		Label     string                     `json:"subdomain"`
		Selection *models.InitialNSSelection `json:"initial_ns"`
	}
	if c.ShouldBindJSON(&q) != nil || !isValidSubdomain(q.Label) || q.Selection == nil || isBlacklisted(h.db, q.Label) {
		c.JSON(400, gin.H{"error": errInitialNS.Error()})
		return
	}
	var u models.User
	if h.db.First(&u, uid).Error != nil {
		c.Status(401)
		return
	}
	if !requireVerifiedEmail(c, &u) {
		return
	}
	var ns []string
	var domain string
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var rd models.RootDomain
		if tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&rd, q.Root).Error != nil || userLevelOrder(u.UserLevel) < userLevelOrder(rd.MinUserLevel) {
			return errInitialNS
		}
		domain = q.Label + "." + rd.Domain
		var n int64
		if err := tx.Model(&models.Domain{}).Where("full_domain=?", domain).Count(&n).Error; err != nil || n != 0 {
			return errInitialNS
		}
		var err error
		ns, err = checkedInitialNS(tx, h.cfg, &rd, uid, q.Label, q.Selection, false)
		return err
	})
	if err != nil {
		c.JSON(409, gin.H{"error": errInitialNS.Error()})
		return
	}
	c.JSON(200, gin.H{"domain": domain, "nameservers": ns})
}

// Recheck under the order-creation/registration transaction. Store only the
// resulting DNS choice, never plugin secrets or domain-field values.
func initialNSSnapshot(tx *gorm.DB, cfg *config.Config, rootID, uid uint, label string, s *models.InitialNSSelection) (string, error) {
	if s == nil {
		return "", nil
	}
	var rd models.RootDomain
	if tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&rd, rootID).Error != nil {
		return "", errInitialNS
	}
	ns, err := checkedInitialNS(tx, cfg, &rd, uid, label, s, true)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(ns)
	return string(raw), err
}

// A successful purchase is bound to the NS list confirmed before ordering.
// No plugin, grant, or user config is consulted in a payment callback.
func orderNS(order *models.Order, rd *models.RootDomain) (string, bool, error) {
	if order.InitialNameservers == "" {
		return rd.Nameservers, rd.UseDefaultNameservers, nil
	}
	if !checkoutNSSupported(rd) || order.FullDomain != order.Subdomain+"."+rd.Domain {
		return "", false, errInitialNS
	}
	var ns []string
	if json.Unmarshal([]byte(order.InitialNameservers), &ns) != nil || len(ns) < 2 || len(ns) > 8 {
		return "", false, errInitialNS
	}
	for _, host := range ns {
		if !wasmstore.ValidHost(host) || host == order.FullDomain || strings.HasSuffix(host, "."+order.FullDomain) {
			return "", false, errInitialNS
		}
	}
	return order.InitialNameservers, false, nil
}
