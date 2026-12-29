package handler

import (
	"encoding/json"
	"errors"
	"strings"

	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
)

var errInitialNS = errors.New("The nameserver snapshot for this order is no longer available. Contact support before paying.")

// Refuse stale custom checkout requests before creating an order or a domain.
const checkoutDefaultNSOnly = "New registrations use default nameservers. Refresh checkout and change NS from your dashboard after registration."

// Do not change external registrar/parent adapter registration semantics.
// Only locally controlled parents can directly delegate to this snapshot.
func checkoutNSSupported(rd *models.RootDomain) bool {
	return rd != nil && rd.IsActive && !plugins.RemoteParent(rd) && rd.DNSPluginID == "" && rd.UseDefaultNameservers
}

// New registrations always inherit the suffix defaults. Keep previously
// confirmed orders payable without running a plugin in a payment callback.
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
