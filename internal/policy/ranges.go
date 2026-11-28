package policy

import (
	"net/netip"
	"slices"
)

// nat64 is the well-known NAT64 prefix of RFC 6052, whose addresses embed
// an IPv4 address in their last 32 bits.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// Embedded returns the address that classification and address matching
// read: an IPv4-mapped address is unmapped, and an address in the NAT64
// prefix 64:ff9b::/96 yields its embedded IPv4 address (design 0003 D11,
// 0010 D4). Any other address is returned without its zone.
func Embedded(a netip.Addr) netip.Addr {
	a = a.WithZone("").Unmap()
	if nat64.Contains(a) {
		b := a.As16()
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	}
	return a
}

// Ranges is a set of prefixes compiled for matching (design 0010 D2): the
// outermost prefixes of each address family, sorted and disjoint, since
// two prefixes either nest or do not overlap. A prefix inside another one
// adds nothing, so it is merged into the one that holds it. Matching one
// address is a binary search.
type Ranges struct {
	v4, v6 []netip.Prefix
	// given holds the prefixes as compiled, in their order, for displays
	// and for the running configuration's model.
	given []netip.Prefix
}

// CompileRanges compiles prefixes, which must be masked, into Ranges.
func CompileRanges(ps []netip.Prefix) Ranges {
	r := Ranges{given: slices.Clone(ps)}
	for _, p := range ps {
		p = p.Masked()
		if p.Addr().Is4() {
			r.v4 = append(r.v4, p)
		} else {
			r.v6 = append(r.v6, p)
		}
	}
	r.v4, r.v6 = outermost(r.v4), outermost(r.v6)
	return r
}

// outermost sorts one family's prefixes by start address, wider first,
// and keeps only those that no earlier kept prefix contains.
func outermost(ps []netip.Prefix) []netip.Prefix {
	slices.SortFunc(ps, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	out := ps[:0]
	for _, p := range ps {
		if n := len(out); n > 0 && out[n-1].Bits() <= p.Bits() && out[n-1].Contains(p.Addr()) {
			continue
		}
		out = append(out, p)
	}
	return slices.Clip(out)
}

// Len returns the number of prefixes compiled, as given.
func (r Ranges) Len() int { return len(r.given) }

// Prefixes returns the prefixes as given to CompileRanges, in their order.
func (r Ranges) Prefixes() []netip.Prefix { return slices.Clone(r.given) }

// Contains reports whether the address, or the IPv4 address it embeds as
// an IPv4-mapped or NAT64 address, is inside one of the prefixes, and
// returns the outermost prefix that holds it (design 0010 D4).
func (r Ranges) Contains(a netip.Addr) (netip.Prefix, bool) {
	a = a.WithZone("").Unmap()
	if p, ok := r.search(a); ok {
		return p, true
	}
	if e := Embedded(a); e != a {
		return r.search(e)
	}
	return netip.Prefix{}, false
}

// search finds the prefix that holds a by binary search over the sorted,
// disjoint prefixes of a's family.
func (r Ranges) search(a netip.Addr) (netip.Prefix, bool) {
	list := r.v6
	if a.Is4() {
		list = r.v4
	}
	// The last prefix that starts at or before a is the only one that can
	// hold it.
	i, found := slices.BinarySearchFunc(list, a, func(p netip.Prefix, a netip.Addr) int { return p.Addr().Compare(a) })
	if !found {
		i--
	}
	if i >= 0 && i < len(list) && list[i].Contains(a) {
		return list[i], true
	}
	return netip.Prefix{}, false
}
