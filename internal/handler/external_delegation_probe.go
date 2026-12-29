package handler

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/netguard"
)

// Do not infer delegation from recursive NS answers. Follow live DNS
// referrals from IANA's root hints (https://www.iana.org/domains/root/servers),
// then directly interrogate each listed parent and child nameserver.
var delegationRoots = []netip.Addr{
	netip.MustParseAddr("198.41.0.4"), netip.MustParseAddr("192.33.4.12"),
	netip.MustParseAddr("170.247.170.2"), netip.MustParseAddr("2001:503:ba3e::2:30"),
}

const delegationMaxNS = 16
const delegationMaxQuestions = 144
const delegationBudget = 25 * time.Second

type delegationAsk func(context.Context, netip.Addr, string, dnsmessage.Type) (dnsmessage.Message, error)

var delegationBlocked = []netip.Prefix{
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("fec0::/10"), netip.MustParsePrefix("64:ff9b:1::/48"),
	// Reject translation/tunnelling prefixes that could hide an internal destination.
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16"),
}

func delegationPublic(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) || ip.Is4In6() || ip.Zone() != "" || !ip.IsGlobalUnicast() || netguard.BlockedIP(net.IP(ip.AsSlice())) {
		return false
	}
	for _, p := range delegationBlocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// TCP/53 only, connected numeric public address, no user-supplied endpoint,
// no arbitrary DNS message, no recursion, no AXFR. TCP also avoids accepting
// spoofed UDP replies. Enforce the original question and random transaction ID.
func delegationWireAsk(ctx context.Context, ip netip.Addr, name string, kind dnsmessage.Type) (dnsmessage.Message, error) {
	return delegationWireExchange(ctx, ip, name, kind, (&net.Dialer{}).DialContext)
}
func delegationWireExchange(ctx context.Context, ip netip.Addr, name string, kind dnsmessage.Type, dial func(context.Context, string, string) (net.Conn, error)) (dnsmessage.Message, error) {
	fail := errors.New("unconfirmed authoritative DNS")
	var out dnsmessage.Message
	if !delegationPublic(ip) || (kind != dnsmessage.TypeNS && kind != dnsmessage.TypeSOA && kind != extDS) {
		return out, fail
	}
	fq, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return out, fail
	}
	var entropy [2]byte
	if _, err = rand.Read(entropy[:]); err != nil {
		return out, err
	}
	q := dnsmessage.Question{Name: fq, Type: kind, Class: dnsmessage.ClassINET}
	request := dnsmessage.Message{Header: dnsmessage.Header{ID: binary.BigEndian.Uint16(entropy[:])}, Questions: []dnsmessage.Question{q}}
	raw, err := request.Pack()
	if err != nil {
		return out, err
	}
	// No hostname resolution occurs here. Neither mapped nor special-use IPs
	// can become socket targets, regardless of untrusted glue/address answers.
	ctx, cancel := context.WithTimeout(ctx, 2300*time.Millisecond)
	defer cancel()
	conn, err := dial(ctx, "tcp", net.JoinHostPort(ip.String(), "53"))
	if err != nil {
		return out, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	prefix := []byte{byte(len(raw) >> 8), byte(len(raw))}
	frame := append(prefix, raw...)
	if n, err := conn.Write(frame); err != nil || n != len(frame) {
		return out, fail
	}
	if _, err := io.ReadFull(conn, prefix); err != nil {
		return out, fail
	}
	size := int(binary.BigEndian.Uint16(prefix))
	if size < 12 {
		return out, fail
	}
	response := make([]byte, size)
	if _, err := io.ReadFull(conn, response); err != nil || out.Unpack(response) != nil {
		return dnsmessage.Message{}, fail
	}
	if !out.Response || out.Truncated || out.ID != request.ID || out.OpCode != 0 || len(out.Questions) != 1 ||
		!strings.EqualFold(out.Questions[0].Name.String(), q.Name.String()) || out.Questions[0].Type != kind || out.Questions[0].Class != dnsmessage.ClassINET ||
		(out.RCode != dnsmessage.RCodeSuccess && out.RCode != dnsmessage.RCodeNameError) {
		return dnsmessage.Message{}, fail
	}
	return out, nil
}

type delegationServer struct {
	name string
	glue []netip.Addr
}

type delegationProbe struct {
	ask    delegationAsk
	lookup extLookup // recursive resolver is used for NS *addresses only*
	roots  []netip.Addr
	count  atomic.Int32
}

type delegationFinding struct {
	State    string
	Reason   string
	Observed []string
}

func delegationUnknown(reason string) delegationFinding {
	return delegationFinding{State: "unknown", Reason: reason}
}
func delegationAttention(reason string) delegationFinding {
	return delegationFinding{State: "needs_attention", Reason: reason}
}

func delegationName(name dnsmessage.Name) string {
	return strings.ToLower(strings.TrimSuffix(name.String(), "."))
}
func delegationWithin(name, zone string) bool {
	return zone == "" || name == zone || strings.HasSuffix(name, "."+zone)
}

func delegationHosts(rows []dnsmessage.Resource, owner string) ([]string, bool) {
	hosts := []string{}
	for _, r := range rows {
		if r.Header.Type != dnsmessage.TypeNS || delegationName(r.Header.Name) != owner {
			continue
		}
		v, ok := r.Body.(*dnsmessage.NSResource)
		if !ok || r.Header.Class != dnsmessage.ClassINET {
			return nil, false
		}
		name := delegationName(v.NS)
		if _, ok := extHost(name, false); !ok {
			return nil, false
		}
		hosts = append(hosts, name)
	}
	slices.Sort(hosts)
	hosts = slices.Compact(hosts)
	return hosts, len(hosts) > 0 && len(hosts) <= delegationMaxNS
}

func delegationSOA(rows []dnsmessage.Resource, owner string) (uint32, bool) {
	var serial uint32
	count := 0
	for _, r := range rows {
		if r.Header.Type != dnsmessage.TypeSOA || delegationName(r.Header.Name) != owner {
			continue
		}
		v, ok := r.Body.(*dnsmessage.SOAResource)
		if !ok || r.Header.Class != dnsmessage.ClassINET {
			return 0, false
		}
		serial = v.Serial
		count++
	}
	return serial, count == 1
}

func delegationReferral(m dnsmessage.Message, target, parent string) (string, []delegationServer, bool) {
	if m.Authoritative || m.RCode != dnsmessage.RCodeSuccess || len(m.Answers) != 0 {
		return "", nil, false
	}
	owner := ""
	for _, r := range m.Authorities {
		if r.Header.Type != dnsmessage.TypeNS {
			continue
		}
		n := delegationName(r.Header.Name)
		if n == "" || !delegationWithin(target, n) || !delegationWithin(n, parent) || n == parent || (owner != "" && owner != n) {
			return "", nil, false
		}
		owner = n
	}
	hosts, ok := delegationHosts(m.Authorities, owner)
	if owner == "" || !ok {
		return "", nil, false
	}
	servers := make([]delegationServer, 0, len(hosts))
	for _, name := range hosts {
		s := delegationServer{name: name}
		// Trust only glue whose owner is in the referred zone. For other NS
		// hosts, resolve the host's address through the fixed recursive resolver.
		if delegationWithin(name, owner) {
			s.glue = delegationAddresses(m.Additionals, name)
		}
		servers = append(servers, s)
	}
	return owner, servers, true
}
func delegationAddresses(rows []dnsmessage.Resource, name string) []netip.Addr {
	var ips []netip.Addr
	for _, r := range rows {
		if delegationName(r.Header.Name) != name || r.Header.Class != dnsmessage.ClassINET {
			continue
		}
		var ip netip.Addr
		switch v := r.Body.(type) {
		case *dnsmessage.AResource:
			if r.Header.Type == dnsmessage.TypeA {
				ip = netip.AddrFrom4(v.A)
			}
		case *dnsmessage.AAAAResource:
			if r.Header.Type == dnsmessage.TypeAAAA {
				ip = netip.AddrFrom16(v.AAAA)
			}
		}
		if delegationPublic(ip) && !slices.Contains(ips, ip) {
			ips = append(ips, ip)
		}
	}
	return ips
}
func (p *delegationProbe) addresses(ctx context.Context, s delegationServer) []netip.Addr {
	ips := append([]netip.Addr(nil), s.glue...)
	if len(ips) == 0 && s.name != "" {
		for _, kind := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			if p.count.Add(1) > delegationMaxQuestions || ctx.Err() != nil {
				break
			}
			ans, err := p.lookup(ctx, s.name, kind)
			if err == nil {
				for _, ip := range delegationAddresses(ans, s.name) {
					if !slices.Contains(ips, ip) {
						ips = append(ips, ip)
					}
				}
			}
		}
	}
	// Prefer IPv4 where available but retain a bounded IPv6 retry.
	slices.SortFunc(ips, func(a, b netip.Addr) int {
		if a.Is4() != b.Is4() {
			if a.Is4() {
				return -1
			}
			return 1
		}
		return a.Compare(b)
	})
	if len(ips) > 3 {
		keep := append([]netip.Addr(nil), ips[:2]...)
		for _, ip := range ips[2:] {
			if ip.Is6() {
				return append(keep, ip)
			}
		}
		return ips[:3]
	}
	return ips
}
func (p *delegationProbe) query(ctx context.Context, ip netip.Addr, name string, t dnsmessage.Type) (dnsmessage.Message, error) {
	if p.count.Add(1) > delegationMaxQuestions || ctx.Err() != nil || !delegationPublic(ip) {
		return dnsmessage.Message{}, errors.New("DNS check budget")
	}
	return p.ask(ctx, ip, name, t)
}

func (p *delegationProbe) first(ctx context.Context, servers []delegationServer, parent, target string) (dnsmessage.Message, bool) {
	for _, server := range servers {
		for _, ip := range p.addresses(ctx, server) {
			proof, err := p.query(ctx, ip, parent, dnsmessage.TypeSOA)
			if err != nil || !proof.Authoritative || proof.RCode != dnsmessage.RCodeSuccess {
				continue
			}
			if _, ok := delegationSOA(proof.Answers, parent); !ok {
				continue
			}
			if ans, err := p.query(ctx, ip, target, dnsmessage.TypeNS); err == nil {
				return ans, true
			}
		}
		if ctx.Err() != nil || p.count.Load() > delegationMaxQuestions {
			break
		}
	}
	return dnsmessage.Message{}, false
}

func delegationServerNames(servers []delegationServer) []string {
	names := make([]string, 0, len(servers))
	for _, s := range servers {
		names = append(names, s.name)
	}
	slices.Sort(names)
	return names
}
func delegationNegative(m dnsmessage.Message, owner string) bool {
	_, ok := delegationSOA(m.Authorities, owner)
	return m.Authoritative && len(m.Answers) == 0 && ok && (m.RCode == dnsmessage.RCodeSuccess || m.RCode == dnsmessage.RCodeNameError)
}

func (p *delegationProbe) parentCheck(ctx context.Context, s delegationServer, parent, target string, expected []string) delegationFinding {
	for _, ip := range p.addresses(ctx, s) {
		auth, err := p.query(ctx, ip, parent, dnsmessage.TypeSOA)
		if err != nil || !auth.Authoritative || auth.RCode != dnsmessage.RCodeSuccess {
			continue
		}
		if _, ok := delegationSOA(auth.Answers, parent); !ok {
			continue
		}
		m, err := p.query(ctx, ip, target, dnsmessage.TypeNS)
		if err != nil {
			continue
		}
		if delegationNegative(m, parent) {
			return delegationAttention("parent_missing")
		}
		owner, ns, ok := delegationReferral(m, target, parent)
		if !ok || owner != target {
			// An AA answer from a server co-hosting parent and child is
			// not proof that the parent publishes an NS delegation.
			return delegationUnknown("parent_unconfirmed")
		}
		actual := delegationServerNames(ns)
		if !slices.Equal(actual, expected) {
			return delegationFinding{State: "needs_attention", Reason: "parent_mismatch", Observed: actual}
		}
		ds, err := p.query(ctx, ip, target, extDS)
		if err != nil || !ds.Authoritative || ds.RCode != dnsmessage.RCodeSuccess {
			continue
		}
		for _, rr := range append(append([]dnsmessage.Resource(nil), ds.Answers...), ds.Authorities...) {
			if rr.Header.Class == dnsmessage.ClassINET && rr.Header.Type == extDS && delegationName(rr.Header.Name) == target {
				// External hosting does not manage parent DS. Without a
				// validated signing chain, do not mark a present DS healthy.
				return delegationAttention("parent_ds")
			}
		}
		if !delegationNegative(ds, parent) {
			continue
		}
		return delegationFinding{State: "healthy"}
	}
	return delegationUnknown("parent_unreachable")
}

type delegationChildCheck struct {
	finding delegationFinding
	serial  uint32
}

func (p *delegationProbe) childCheck(ctx context.Context, s delegationServer, target string, expected []string) delegationChildCheck {
	for _, ip := range p.addresses(ctx, s) {
		soa, err := p.query(ctx, ip, target, dnsmessage.TypeSOA)
		if err != nil || !soa.Authoritative || soa.RCode != dnsmessage.RCodeSuccess {
			continue
		}
		serial, ok := delegationSOA(soa.Answers, target)
		if !ok {
			continue
		}
		m, err := p.query(ctx, ip, target, dnsmessage.TypeNS)
		if err != nil || !m.Authoritative || m.RCode != dnsmessage.RCodeSuccess {
			continue
		}
		ns, ok := delegationHosts(m.Answers, target)
		if !ok || !slices.Equal(ns, expected) {
			return delegationChildCheck{finding: delegationAttention("child_mismatch")}
		}
		return delegationChildCheck{finding: delegationFinding{State: "healthy"}, serial: serial}
	}
	return delegationChildCheck{finding: delegationUnknown("child_unreachable")}
}

// Max four workers per probe. The outer cache admits only two probes at once.
func delegationParallel[T any](ctx context.Context, servers []delegationServer, fn func(delegationServer) T) []T {
	results := make([]T, len(servers))
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, s := range servers {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return results
		}
		wg.Add(1)
		go func(i int, s delegationServer) { defer wg.Done(); defer func() { <-slots }(); results[i] = fn(s) }(i, s)
	}
	wg.Wait()
	return results
}

func (p *delegationProbe) check(ctx context.Context, target string, expected []string) delegationFinding {
	ctx, cancel := context.WithTimeout(ctx, delegationBudget)
	defer cancel()
	expected = append([]string(nil), expected...)
	slices.Sort(expected)
	parent := ""
	servers := []delegationServer{{glue: p.roots}}
	for step := 0; step < 12; step++ {
		m, ok := p.first(ctx, servers, parent, target)
		if !ok {
			return delegationUnknown("parent_unreachable")
		}
		owner, child, ok := delegationReferral(m, target, parent)
		if !ok {
			if parent != "" && delegationNegative(m, parent) {
				return delegationAttention("parent_missing")
			}
			return delegationUnknown("parent_unconfirmed")
		}
		if owner != target {
			parent = owner
			servers = child
			continue
		}
		if parent == "" {
			return delegationUnknown("parent_unconfirmed")
		}
		actual := delegationServerNames(child)
		parents := delegationParallel(ctx, servers, func(s delegationServer) delegationFinding { return p.parentCheck(ctx, s, parent, target, expected) })
		for _, f := range parents {
			if f.State == "needs_attention" {
				return f
			}
		}
		for _, f := range parents {
			if f.State != "healthy" {
				if f.Reason == "" {
					return delegationUnknown("parent_unreachable")
				}
				return f
			}
		}
		if !slices.Equal(actual, expected) {
			return delegationUnknown("parent_unconfirmed")
		}
		children := delegationParallel(ctx, child, func(s delegationServer) delegationChildCheck { return p.childCheck(ctx, s, target, expected) })
		for _, c := range children {
			if c.finding.State == "needs_attention" {
				return c.finding
			}
		}
		for _, c := range children {
			if c.finding.State != "healthy" {
				if c.finding.Reason == "" {
					return delegationUnknown("child_unreachable")
				}
				return c.finding
			}
		}
		for _, c := range children {
			if c.serial != children[0].serial {
				return delegationAttention("child_serial_mismatch")
			}
		}
		return delegationFinding{State: "healthy"}
	}
	return delegationUnknown("parent_unconfirmed")
}
