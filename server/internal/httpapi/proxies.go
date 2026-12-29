package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"slices"

	"github.com/labstack/echo/v5"
)

/*
addressBehind says where a request came from.

X-Forwarded-For is read only on a connection from a trusted address, from the
right, up to the first address that is not trusted. One that is present on any
other connection is not used, and ignored is called.
*/
func addressBehind(trusted []netip.Prefix, ignored func()) echo.IPExtractor {
	options := []echo.TrustOption{
		echo.TrustLoopback(false), echo.TrustLinkLocal(false), echo.TrustPrivateNet(false),
	}
	for _, within := range trusted {
		options = append(options, echo.TrustIPRange(&net.IPNet{
			IP:   within.Addr().AsSlice(),
			Mask: net.CIDRMask(within.Bits(), within.Addr().BitLen()),
		}))
	}
	direct, forwarded := echo.ExtractIPDirect(), echo.ExtractIPFromXFFHeader(options...)
	return func(request *http.Request) string {
		if request.Header.Get(echo.HeaderXForwardedFor) != "" {
			peer, _ := netip.ParseAddr(direct(request))
			if !slices.ContainsFunc(trusted, func(within netip.Prefix) bool { return within.Contains(peer.Unmap()) }) {
				ignored()
				return direct(request)
			}
		}
		return forwarded(request)
	}
}

// noteIgnoredHeader tells whoever runs the server, once, that a header saying
// where a request came from is not used. It does not say who sent it.
func (s *Server) noteIgnoredHeader() {
	s.ignoredHeader.Do(func() {
		s.log.Warn("X-Forwarded-For was not used, as the request did not come from a trusted proxy. " +
			"If a reverse proxy stands in front of this server, name its address in BARAZA_TRUSTED_PROXIES")
	})
}
