package config

import (
	"fmt"
	"net/netip"
	"strings"
)

// proxyWords are names for the ranges operators mean most often.
var proxyWords = map[string][]netip.Prefix{
	"loopback": {netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")},
	"private": {
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"),
	},
}

// ProxyRanges reads what trusted_proxies names: addresses, ranges, and the
// words loopback and private. Nothing, or none on its own, is nobody.
func ProxyRanges(names []string) ([]netip.Prefix, error) {
	if len(names) == 1 && strings.EqualFold(names[0], "none") {
		return nil, nil
	}
	var ranges []netip.Prefix
	for _, name := range names {
		if known, ok := proxyWords[strings.ToLower(name)]; ok {
			ranges = append(ranges, known...)
			continue
		}
		within, err := netip.ParsePrefix(name)
		if address, single := netip.ParseAddr(name); single == nil && address.Zone() == "" {
			within, err = address.Prefix(address.BitLen())
		}
		switch {
		case err != nil || within.Addr().Is4In6():
			return nil, fmt.Errorf("%q is not an address (203.0.113.7), a range (10.0.0.0/8), loopback or private; none stands alone", name)
		case within.Bits() == 0:
			return nil, fmt.Errorf("%q is every address there is; name only your own proxies", name)
		}
		ranges = append(ranges, within.Masked())
	}
	return ranges, nil
}
