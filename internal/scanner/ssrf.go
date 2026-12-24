package scanner

import (
	"crypto/tls"
	"fmt"
	"net"
	"time"

	"opendomain/internal/netguard"
)

// dialTLSGuarded opens a TLS connection to domain:443 (or to dialIP when set),
// after ensuring the destination is not a blocked address. SNI stays domain.
func dialTLSGuarded(domain, dialIP string) (*tls.Conn, error) {
	host := dialIP
	if host == "" {
		ips, err := net.LookupIP(domain)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !netguard.BlockedIP(ip) {
				host = ip.String()
				break
			}
		}
		if host == "" {
			return nil, fmt.Errorf("refusing to connect: %s resolves only to blocked addresses", domain)
		}
	} else if ip := net.ParseIP(host); ip == nil || netguard.BlockedIP(ip) {
		return nil, fmt.Errorf("refusing to connect to blocked address %s", host)
	}

	return tls.DialWithDialer(
		&net.Dialer{Timeout: 10 * time.Second},
		"tcp",
		net.JoinHostPort(host, "443"),
		&tls.Config{InsecureSkipVerify: true, ServerName: domain},
	)
}
