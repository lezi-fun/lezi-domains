package plugins

import (
	"context"
	"errors"
	"net/http"
	"time"

	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/internal/netguard"
	"opendomain/pkg/noxc"
	"opendomain/pkg/zerexa"
)

// The driver supplies all upstream operations. A manifest can select a
// compiled driver, but cannot introduce executable code or request templates.
type driver interface {
	check(context.Context, string, string) (availability, error)
	register(context.Context, uint, string, string, []string) error
	updateNS(context.Context, *models.Domain, []string) error
	remove(context.Context, *models.Domain, []string, bool) error
}

type availability struct {
	available   bool
	restriction error
}

var (
	ErrTaken = errors.New("Domain already registered")
	ErrCheck = errors.New("upstream check failed")
)

var publicTransport = &http.Transport{
	DialContext:         netguard.DialContext("", 5*time.Second),
	TLSHandshakeTimeout: 5 * time.Second,
	IdleConnTimeout:     60 * time.Second,
	MaxIdleConns:        32,
}

func (p Plugin) driver(db *gorm.DB) (driver, error) {
	if !p.Configured {
		return nil, ErrDisabled
	}
	// An environment origin is a trusted deployment setting (it can be a
	// private gateway). Admin-configured origins must dial public addresses.
	secure := func(c *http.Client) {
		if p.Source == "database" {
			c.Transport = publicTransport
		}
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	switch p.Manifest.Driver {
	case wasmRegistrar:
		if !p.Enabled {
			return nil, ErrDisabled
		}
		pkg, e := LoadBackend(db, p.Manifest.ID, p.Manifest.BackendDigest, p.Manifest.BackendKind())
		if e != nil {
			return nil, e
		}
		return &backendRegistrar{plugin: p, pkg: pkg, ledger: db}, nil
	case ZerexaV1:
		client := zerexa.New(p.BaseURL, p.PartnerID, p.apiKey)
		secure(client.HTTP)
		return zerexaDriver{client, db}, nil
	case NoxcV2:
		client := noxc.New(p.BaseURL, p.apiKey)
		secure(client.HTTP)
		return noxcDriver{client}, nil
	default:
		return nil, ErrMissing
	}
}

type zerexaDriver struct {
	client *zerexa.Client
	db     *gorm.DB
}

func (d zerexaDriver) email(userID uint) (string, error) {
	var owner models.User
	if err := d.db.Select("email").First(&owner, userID).Error; err != nil {
		return "", err
	}
	return owner.Email, nil
}

func (d zerexaDriver) check(ctx context.Context, label, root string) (availability, error) {
	ok, err := d.client.CheckAvailable(ctx, label, root)
	return availability{available: ok}, err
}
func (d zerexaDriver) register(ctx context.Context, userID uint, label, root string, ns []string) error {
	email, err := d.email(userID)
	if err != nil {
		return err
	}
	return d.client.Register(ctx, email, label, root, ns)
}
func (d zerexaDriver) updateNS(ctx context.Context, domain *models.Domain, ns []string) error {
	email, err := d.email(domain.UserID)
	if err != nil {
		return err
	}
	return d.client.UpdateNameservers(ctx, email, domain.FullDomain, ns)
}
func (d zerexaDriver) remove(ctx context.Context, domain *models.Domain, _ []string, _ bool) error {
	email, err := d.email(domain.UserID)
	if err != nil {
		return err
	}
	return d.client.Delete(ctx, email, domain.FullDomain)
}

type noxcDriver struct{ client *noxc.Client }

func (d noxcDriver) check(ctx context.Context, label, root string) (availability, error) {
	c, err := d.client.Check(ctx, label, root)
	if err != nil {
		return availability{}, err
	}
	if c.NLOnly {
		return availability{restriction: errors.New("this name is NL-only upstream and cannot be registered here")}, nil
	}
	result := availability{available: c.Available}
	if c.Available && !c.Enough {
		result.restriction = errors.New("partner points insufficient, please try later")
	}
	return result, nil
}
func (d noxcDriver) register(ctx context.Context, _ uint, label, root string, ns []string) error {
	return d.client.Register(ctx, label, root, ns)
}
func (d noxcDriver) updateNS(ctx context.Context, domain *models.Domain, ns []string) error {
	return d.client.UpdateNameservers(ctx, domain.FullDomain, ns)
}
func (d noxcDriver) remove(ctx context.Context, domain *models.Domain, defaultNS []string, scanner bool) error {
	// Preserve the scanner's non-release policy. Partner keys have no delete
	// endpoint. An explicit user deletion may release names via the open API.
	if !scanner {
		err := d.client.Delete(ctx, domain.FullDomain)
		if !errors.Is(err, noxc.ErrNoReleaseEndpoint) {
			// Do not turn an ambiguous release result into a second operation.
			return err
		}
	}
	return d.updateNS(ctx, domain, defaultNS)
}

// A gateway may echo request data in its error body. Only stable error
// identifiers may reach payment callbacks, logs or customer-facing errors.
func upstreamError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrBackendUnknown, ErrBackendInput, ErrFreeDNSRelease, noxc.ErrPending, noxc.ErrRejected, noxc.ErrInsufficientPoints, noxc.ErrNLOnly} {
		if errors.Is(err, known) {
			return known
		}
	}
	return errors.New("registration provider request failed")
}

func ReviewStatus(err error) (pending, rejected bool) {
	return errors.Is(err, noxc.ErrPending), errors.Is(err, noxc.ErrRejected)
}

// Never fall back to a locally owned zone for an unknown provider ID.
func External(rd *models.RootDomain) bool {
	return rd != nil && rd.Provider != "" && rd.Provider != "local"
}

// Resolve enforces the switch on new business. Previously accepted orders,
// abuse handling and lifecycle operations must still reach the same provider.
func resolve(db *gorm.DB, cfg *config.Config, rd *models.RootDomain, newBusiness bool) (driver, error) {
	if !External(rd) {
		return nil, ErrMissing
	}
	p, err := Get(db, cfg, rd.Provider)
	if err != nil {
		return nil, err
	}
	if newBusiness && !p.Enabled {
		return nil, ErrDisabled
	}
	return p.driver(db)
}

func Check(ctx context.Context, db *gorm.DB, cfg *config.Config, rd *models.RootDomain, label string, order bool) (bool, error) {
	d, err := resolve(db, cfg, rd, true)
	if err != nil {
		return false, ErrDisabled
	}
	r, err := d.check(ctx, label, rd.Domain)
	if err != nil {
		return false, ErrCheck
	}
	if order {
		if r.restriction != nil {
			return false, r.restriction
		}
		if !r.available {
			return false, ErrTaken
		}
	}
	return r.available, nil
}

func Register(db *gorm.DB, cfg *config.Config, rd *models.RootDomain, userID uint, label string, newBusiness bool) error {
	return RegisterWithIntent(db, cfg, rd, userID, label, newBusiness, "", nil)
}

func UpdateNameservers(db *gorm.DB, cfg *config.Config, domain *models.Domain, ns []string) error {
	d, err := resolve(db, cfg, domain.RootDomain, false)
	if err != nil {
		return err
	}
	return upstreamError(d.updateNS(db.Statement.Context, domain, ns))
}

func Delete(db *gorm.DB, cfg *config.Config, domain *models.Domain, scanner bool) error {
	d, err := resolve(db, cfg, domain.RootDomain, false)
	if err != nil {
		return err
	}
	return upstreamError(d.remove(db.Statement.Context, domain, DefaultNS(cfg, domain.RootDomain), scanner))
}
