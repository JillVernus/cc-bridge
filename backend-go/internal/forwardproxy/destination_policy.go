package forwardproxy

import (
	"context"
	"fmt"
	"net"
	"strings"
	"syscall"
	"time"
)

// The forward proxy relays to whatever destination a client names, which makes it a pivot into
// everything the server itself can reach: the database on loopback, any RFC1918 address on the
// host's networks, and — the one that turns a proxy into a credential leak — the cloud metadata
// service on 169.254.169.254, which hands out IAM credentials to anything that asks.
//
// So destinations are screened before either the CONNECT tunnel or the absolute-URL forward dials
// anything. The screen is a denylist of network ranges rather than a destination allowlist,
// because the proxy's whole job is reaching arbitrary public API hosts; naming them all in advance
// is not possible.
var blockedDestinationNetworks = func() []*net.IPNet {
	cidrs := []string{
		"127.0.0.0/8",    // loopback: this host's own services
		"::1/128",        //
		"10.0.0.0/8",     // RFC1918 private
		"172.16.0.0/12",  //
		"192.168.0.0/16", //
		"fc00::/7",       // IPv6 unique local
		"169.254.0.0/16", // link-local, and with it cloud metadata (169.254.169.254)
		"fe80::/10",      //
		"100.64.0.0/10",  // CGNAT, which is also where Tailscale lives
		"0.0.0.0/8",      // "this network", including the unspecified address
		"::/128",         //
		"224.0.0.0/4",    // multicast
		"ff00::/8",       //
		"255.255.255.255/32",
	}

	networks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		if _, network, err := net.ParseCIDR(cidr); err == nil {
			networks = append(networks, network)
		}
	}
	return networks
}()

// destinationResolveTimeout caps the name lookup the screen performs. The dial that follows
// resolves the same name again, from the OS cache, so this is paid once per connection.
const destinationResolveTimeout = 3 * time.Second

func isBlockedDestinationIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	for _, network := range blockedDestinationNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// checkDestinationAllowed reports why a destination is refused, or nil when it may be dialled.
//
// A literal IP is decided directly. A hostname is resolved first, because otherwise the screen is
// trivially bypassed: any name an attacker controls can point at 127.0.0.1 or at the metadata
// address, and public resolvers already host such names. Every address a name resolves to must be
// acceptable — one private answer is enough to refuse, since the dialer may pick it.
func (s *Server) checkDestinationAllowed(ctx context.Context, hostOnly string) error {
	host := strings.TrimSpace(strings.Trim(hostOnly, "[]"))
	if host == "" {
		return fmt.Errorf("destination host is empty")
	}
	if s != nil && s.allowsPrivateDestinations() {
		return nil
	}

	if ip := net.ParseIP(host); ip != nil {
		if isBlockedDestinationIP(ip) {
			return fmt.Errorf("destination %s is in a blocked network", ip)
		}
		return nil
	}

	resolveCtx, cancel := context.WithTimeout(ctx, destinationResolveTimeout)
	defer cancel()

	addrs, err := net.DefaultResolver.LookupIPAddr(resolveCtx, host)
	if err != nil {
		// A name that cannot be resolved cannot be screened here. Let it through: the dial that
		// follows fails on its own or screens the address it finds, and refusing here would turn every transient DNS
		// hiccup into a policy error that looks like a misconfiguration.
		return nil
	}
	for _, addr := range addrs {
		if isBlockedDestinationIP(addr.IP) {
			return fmt.Errorf("destination %s resolves to %s, which is in a blocked network", host, addr.IP)
		}
	}
	return nil
}

// destinationDialer returns the dialer for every upstream connection. It applies the screen again to
// the address actually being connected to, because the name can resolve differently by then, its
// first lookup may have failed, and a redirect leads to a host that was never screened.
func (s *Server) destinationDialer() *net.Dialer {
	return &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if s.allowsPrivateDestinations() {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("parse destination address %q: %w", address, err)
			}
			host, _, _ = strings.Cut(host, "%") // IPv6 zone
			if ip := net.ParseIP(host); isBlockedDestinationIP(ip) {
				return fmt.Errorf("destination address %s is in a blocked network", host)
			}
			return nil
		},
	}
}

// allowsPrivateDestinations reports whether the screen has been switched off for this deployment,
// which is what an operator who genuinely proxies to an internal host needs.
func (s *Server) allowsPrivateDestinations() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.allowPrivateDestinations
}
