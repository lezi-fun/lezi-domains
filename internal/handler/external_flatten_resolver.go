package handler

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/netguard"
)

// Resolver identity is fixed by the host. Neither the owner nor the alias
// target can select an endpoint, port, HTTP proxy, or transport.
type flatLookup func(context.Context, dnsmessage.Message) (dnsmessage.Message, error)

func tlsFlatLookup(ctx context.Context, q dnsmessage.Message) (dnsmessage.Message, error) {
	var result dnsmessage.Message
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 3 * time.Second}, Config: &tls.Config{ServerName: "one.one.one.one", MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", "1.1.1.1:853")
	if err != nil {
		return result, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	packet, err := q.Pack()
	if err != nil {
		return result, err
	}
	frame := binary.BigEndian.AppendUint16(nil, uint16(len(packet)))
	frame = append(frame, packet...)
	if written, e := conn.Write(frame); e != nil || written != len(frame) {
		if e == nil {
			e = io.ErrShortWrite
		}
		err = e
		return result, err
	}
	var size [2]byte
	if _, err = io.ReadFull(conn, size[:]); err != nil {
		return result, err
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n < 12 {
		return result, extInvalid
	}
	response := make([]byte, n)
	if _, err = io.ReadFull(conn, response); err != nil {
		return result, err
	}
	err = result.Unpack(response)
	return result, err
}

var flatBlocked = []netip.Prefix{
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func flatPublic(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Is4In6() || !addr.IsGlobalUnicast() || netguard.BlockedIP(net.IP(addr.AsSlice())) {
		return false
	}
	if addr.Is6() && !netip.MustParsePrefix("2000::/3").Contains(addr) {
		return false
	}
	for _, p := range flatBlocked {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

func minFlat32(a, b uint32) uint32 {
	if a < b {
		return a
	}
	return b
}

type flatAnswer struct {
	terminal      string
	chain         string
	addresses     []string
	ttl           uint32
	authenticated bool
}

func flatResolveFamily(ctx context.Context, lookup flatLookup, apex, target string, t dnsmessage.Type) (flatAnswer, error) {
	// The recursive resolver is DNSSEC-validating (CD=0). Request AD status
	// without requiring signatures on intentionally unsigned targets.
	targetName, err := dnsmessage.NewName(target)
	if err != nil {
		return flatAnswer{}, err
	}
	var id [2]byte
	if _, err = rand.Read(id[:]); err != nil {
		return flatAnswer{}, err
	}
	question := dnsmessage.Question{Name: targetName, Type: t, Class: dnsmessage.ClassINET}
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: binary.BigEndian.Uint16(id[:]), RecursionDesired: true, AuthenticData: true}, Questions: []dnsmessage.Question{question}}
	// Ask for the DO bit: DNSSEC records may appear in the answer but are never
	// interpreted as addresses. The validating recursor rejects bogus chains.
	var opt dnsmessage.ResourceHeader
	if err := opt.SetEDNS0(1232, 0, true); err != nil {
		return flatAnswer{}, err
	}
	q.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
	ans, err := lookup(ctx, q)
	if err != nil {
		return flatAnswer{}, err
	}
	if !ans.Response || ans.OpCode != 0 || ans.Truncated || !ans.RecursionAvailable || ans.CheckingDisabled ||
		ans.ID != q.ID || len(ans.Questions) != 1 || ans.Questions[0] != question || ans.RCode != dnsmessage.RCodeSuccess ||
		len(ans.Answers) > 128 || len(ans.Authorities) > 128 {
		return flatAnswer{}, extInvalid
	}
	// Extended RCODE or EDE (e.g. stale answer, filtered response, DNSSEC
	// bogus) is not a confirmed fresh resolution, irrespective of the
	// low four RCODE bits or contents of the answer section.
	for _, r := range ans.Additionals {
		if r.Header.Type != dnsmessage.TypeOPT {
			continue
		}
		opt, ok := r.Body.(*dnsmessage.OPTResource)
		if !ok || r.Header.TTL>>24 != 0 {
			return flatAnswer{}, extInvalid
		}
		for _, o := range opt.Options {
			if o.Code == 15 {
				return flatAnswer{}, extInvalid
			}
		}
	}
	// Follow only a complete, unambiguous chain rooted at our question.
	// Never use glue/additional addresses or unrelated answer owners. Reject
	// any chain returning to our apex (even if cached materialized data exists).
	x := flatAnswer{terminal: target, ttl: 300, authenticated: ans.AuthenticData}
	seen := map[string]bool{apex: true}
	for i := 0; i <= 12; i++ {
		current := x.terminal
		if seen[current] {
			return flatAnswer{}, extInvalid
		}
		seen[current] = true
		x.chain += current + "\x00"
		next := ""
		for _, r := range ans.Answers {
			if r.Header.Class != dnsmessage.ClassINET || !strings.EqualFold(current, r.Header.Name.String()) {
				continue
			}
			switch r.Header.Type {
			case dnsmessage.TypeCNAME:
				v, ok := r.Body.(*dnsmessage.CNAMEResource)
				if !ok || next != "" {
					return flatAnswer{}, extInvalid
				}
				next, ok = extAliasTarget(v.CNAME.String())
				if !ok || r.Header.TTL == 0 {
					return flatAnswer{}, extInvalid
				}
				x.ttl = minFlat32(x.ttl, r.Header.TTL)
			case t:
				var addr netip.Addr
				switch v := r.Body.(type) {
				case *dnsmessage.AResource:
					addr = netip.AddrFrom4(v.A)
				case *dnsmessage.AAAAResource:
					addr = netip.AddrFrom16(v.AAAA)
				default:
					return flatAnswer{}, extInvalid
				}
				if (t == dnsmessage.TypeA) != addr.Is4() || !flatPublic(addr) || r.Header.TTL == 0 || len(x.addresses) >= extMaxValues {
					return flatAnswer{}, extInvalid
				}
				x.addresses = append(x.addresses, addr.String())
				x.ttl = minFlat32(x.ttl, r.Header.TTL)
			}
		}
		if next != "" {
			if len(x.addresses) > 0 {
				return flatAnswer{}, extInvalid
			}
			x.terminal = next
			continue
		}
		if len(x.addresses) > 0 {
			return x, nil
		}
		// Empty must be a genuine negative answer, not a partial/incomplete
		// CNAME reply, filtered referral, or timeout. Its SOA drives refresh.
		for _, r := range ans.Authorities {
			n := strings.ToLower(r.Header.Name.String())
			v, ok := r.Body.(*dnsmessage.SOAResource)
			if !ok || r.Header.Class != dnsmessage.ClassINET || r.Header.Type != dnsmessage.TypeSOA ||
				(n != current && !strings.HasSuffix(current, "."+n)) {
				continue
			}
			ttl := minFlat32(r.Header.TTL, v.MinTTL)
			if ttl == 0 {
				return flatAnswer{}, extInvalid
			}
			x.ttl = minFlat32(x.ttl, ttl)
			return x, nil
		}
		return flatAnswer{}, extInvalid
	}
	return flatAnswer{}, extInvalid
}

func resolveFlat(ctx context.Context, lookup flatLookup, zone string, req ExternalRRset) ([]ExternalRRset, int, bool, error) {
	return resolveFlatGuarded(ctx, lookup, zone, req, nil)
}
func resolveFlatGuarded(ctx context.Context, lookup flatLookup, zone string, req ExternalRRset, guard func([]string) error) ([]ExternalRRset, int, bool, error) {
	if lookup == nil {
		lookup = tlsFlatLookup
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	type result struct {
		index int
		a     flatAnswer
		err   error
	}
	ch := make(chan result, 2)
	for i, t := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		go func(i int, t dnsmessage.Type) {
			a, e := flatResolveFamily(ctx, lookup, zone+".", req.Values[0], t)
			ch <- result{i, a, e}
		}(i, t)
	}
	var a [2]flatAnswer
	for range 2 {
		select {
		case <-ctx.Done():
			return nil, 0, false, ctx.Err()
		case r := <-ch:
			if r.err != nil {
				return nil, 0, false, r.err
			}
			a[r.index] = r.a
		}
	}
	// Both families must observe precisely the same alias path. Never blend
	// snapshots during a target's update or mistake a negative chain for a
	// valid positive result.
	if a[0].chain != a[1].chain {
		return nil, 0, false, extInvalid
	}
	if guard != nil {
		names := []string{}
		for _, name := range strings.Split(strings.TrimSuffix(a[0].chain, "\x00"), "\x00") {
			names = append(names, strings.TrimSuffix(name, "."))
		}
		if err := guard(names); err != nil {
			return nil, 0, false, err
		}
	}
	if len(a[0].addresses)+len(a[1].addresses) == 0 {
		return nil, 0, false, errors.New("target has no public addresses")
	}
	ttl := min(req.TTL, int(minFlat32(a[0].ttl, a[1].ttl)))
	sets := []ExternalRRset{}
	for i, t := range []string{"A", "AAAA"} {
		if len(a[i].addresses) == 0 {
			continue
		}
		x, ok := extNormalize(zone, ExternalRRset{Name: "@", Type: t, TTL: ttl, Values: a[i].addresses})
		if !ok {
			return nil, 0, false, extInvalid
		}
		sets = append(sets, x)
	}
	return sets, ttl, a[0].authenticated && a[1].authenticated, nil
}
