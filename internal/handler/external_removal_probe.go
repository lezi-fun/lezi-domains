package handler

import (
	"context"
	"slices"

	"golang.org/x/net/dns/dnsmessage"
)

// Removal is a separate, uncached proof. A healthy delegation is explicitly
// UNSAFE to remove. Require each listed immediate parent nameserver to report
// the same detached state, and no DS, directly over TCP; recursive answers are
// only used for nameserver addresses, never as detachment evidence.
type removalParent struct {
	finding     delegationFinding
	replacement []delegationServer
	negative    bool
	rcode       dnsmessage.RCode
}

func (p *delegationProbe) removalParentCheck(ctx context.Context, s delegationServer, parent, target string, local []string) removalParent {
	for _, ip := range p.addresses(ctx, s) {
		soa, e := p.query(ctx, ip, parent, dnsmessage.TypeSOA)
		if e != nil || !soa.Authoritative || soa.RCode != dnsmessage.RCodeSuccess {
			continue
		}
		if _, ok := delegationSOA(soa.Answers, parent); !ok {
			continue
		}
		ns, e := p.query(ctx, ip, target, dnsmessage.TypeNS)
		if e != nil {
			continue
		}
		negative := delegationNegative(ns, parent)
		// Reject contradictory authority data instead of mistaking an NS
		// referral accompanied by a SOA for a negative response.
		if negative {
			for _, rr := range ns.Authorities {
				if delegationName(rr.Header.Name) == target && (rr.Header.Type == dnsmessage.TypeNS || rr.Header.Type == extDS) {
					return removalParent{finding: delegationUnknown("parent_unconfirmed")}
				}
			}
		}
		var replacement []delegationServer
		if !negative {
			o, servers, ok := delegationReferral(ns, target, parent)
			if !ok || o != target {
				return removalParent{finding: delegationUnknown("parent_unconfirmed")}
			}
			for _, n := range delegationServerNames(servers) {
				if slices.Contains(local, n) {
					return removalParent{finding: delegationAttention("still_delegated")}
				}
			}
			replacement = servers
		}
		ds, e := p.query(ctx, ip, target, extDS)
		if e != nil {
			continue
		}
		for _, rr := range append(append([]dnsmessage.Resource(nil), ds.Answers...), ds.Authorities...) {
			if rr.Header.Type == extDS && delegationName(rr.Header.Name) == target {
				return removalParent{finding: delegationAttention("parent_ds")}
			}
		}
		if !delegationNegative(ds, parent) || ds.RCode != ns.RCode {
			return removalParent{finding: delegationUnknown("ds_unconfirmed")}
		}
		return removalParent{finding: delegationFinding{State: "detached"}, replacement: replacement, negative: negative, rcode: ns.RCode}
	}
	return removalParent{finding: delegationUnknown("parent_unreachable")}
}

func (p *delegationProbe) detached(ctx context.Context, target string, local []string) delegationFinding {
	ctx, cancel := context.WithTimeout(ctx, delegationBudget)
	defer cancel()
	parent := ""
	servers := []delegationServer{{glue: p.roots}}
	for step := 0; step < 12; step++ {
		m, ok := p.first(ctx, servers, parent, target)
		if !ok {
			return delegationUnknown("parent_unreachable")
		}
		owner, child, referral := delegationReferral(m, target, parent)
		if referral && owner != target {
			parent = owner
			servers = child
			continue
		}
		if parent == "" || !referral && !delegationNegative(m, parent) {
			return delegationUnknown("parent_unconfirmed")
		}
		// At the actual zone cut (or authoritative negative), do not use
		// the first answer as a substitute for all parent authorities.
		answers := delegationParallel(ctx, servers, func(s delegationServer) removalParent {
			return p.removalParentCheck(ctx, s, parent, target, local)
		})
		if len(answers) == 0 {
			return delegationUnknown("parent_unconfirmed")
		}
		for _, a := range answers {
			if a.finding.State == "needs_attention" {
				return a.finding
			}
		}
		for _, a := range answers {
			if a.finding.State != "detached" {
				if a.finding.Reason == "" {
					return delegationUnknown("parent_unreachable")
				}
				return a.finding
			}
		}
		first := answers[0]
		expected := delegationServerNames(first.replacement)
		for _, a := range answers {
			if a.negative != first.negative || a.rcode != first.rcode || !slices.Equal(delegationServerNames(a.replacement), expected) {
				return delegationUnknown("parent_disagrees")
			}
		}
		if first.negative {
			return delegationFinding{State: "detached"}
		}
		// Replacement NS can have new names pointing back to the same
		// authority. Require it to actually serve the replacement zone's
		// SOA and exact apex NS, rather than assuming distinct names are
		// sufficient. A broken replacement also blocks removal.
		children := delegationParallel(ctx, first.replacement, func(s delegationServer) delegationChildCheck {
			return p.childCheck(ctx, s, target, expected)
		})
		for _, c := range children {
			if c.finding.State != "healthy" || c.serial != children[0].serial {
				return delegationUnknown("replacement_unconfirmed")
			}
		}
		return delegationFinding{State: "detached", Observed: expected}
	}
	return delegationUnknown("parent_unconfirmed")
}
