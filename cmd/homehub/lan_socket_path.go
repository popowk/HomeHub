package main

import (
	"net"
	"net/http"
	"net/netip"
)

// Only fixed classifications leave this package. These observations describe
// the process's network namespace; none is an authorization signal or proof
// that NAT occurred. Never infer the gateway from the first IP in a subnet.
type lanSocketPath struct {
	LocalAddr       string `json:"socket_local"`
	EntryRelation   string `json:"entry_vs_socket_local"`
	InterfaceKind   string `json:"local_interface"`
	PeerRelation    string `json:"peer_vs_interface"`
	GatewayRelation string `json:"peer_vs_default_gateway"`
}

type lanInterfaceAddress struct {
	name   string
	flags  net.Flags
	ip     netip.Addr
	prefix netip.Prefix
}

type lanDefaultRoute struct {
	iface string
	ip    netip.Addr
}

func captureLANSocketPath(r *http.Request) *lanSocketPath {
	hostIP := requestHostIP(r.Host)
	peer := lanRemoteIP(r.RemoteAddr)
	var local netip.Addr
	if tcp, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && tcp != nil {
		if addr, ok := netip.AddrFromSlice(tcp.IP); ok {
			local = addr.Unmap()
		}
	}
	// HTTP LAN setup is IPv4-only. If we cannot associate the accepted
	// socket with an IPv4 address, do not guess from ingress headers.
	if !local.Is4() || !peer.Is4() {
		return classifyLANSocketPath(hostIP, peer, local, nil, nil, false)
	}
	ifaces := lanInterfaceAddresses()
	routes, valid := readLANDefaultRoutes()
	return classifyLANSocketPath(hostIP, peer, local, ifaces, routes, valid)
}

func lanInterfaceAddresses() []lanInterfaceAddress {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var result []lanInterfaceAddress
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			// Partial inventory cannot establish "outside known prefixes".
			return nil
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipNet.IP)
			bits, size := ipNet.Mask.Size()
			if !ok || !ip.Unmap().Is4() || size != 32 {
				continue
			}
			ip = ip.Unmap()
			result = append(result, lanInterfaceAddress{
				name: iface.Name, flags: iface.Flags, ip: ip, prefix: netip.PrefixFrom(ip, bits).Masked(),
			})
		}
	}
	return result
}

func classifyLANSocketPath(entry, peer, local netip.Addr, ifaces []lanInterfaceAddress, routes []lanDefaultRoute, routesOK bool) *lanSocketPath {
	d := &lanSocketPath{
		LocalAddr: "unknown", EntryRelation: "unknown", InterfaceKind: "unknown",
		PeerRelation: "unknown", GatewayRelation: "unknown",
	}
	if local.IsValid() {
		d.LocalAddr = lanIPKind(local)
	}
	if entry.Is4() && local.Is4() {
		d.EntryRelation = "different_address"
		if entry == local {
			d.EntryRelation = "same_address"
		}
	}
	if !local.Is4() || !peer.Is4() {
		return d
	}
	if peer == local {
		d.PeerRelation = "local_socket_address"
	}
	localName := ""
	localFlags := net.Flags(0)
	for _, addr := range ifaces {
		if addr.ip != local {
			continue
		}
		if localName != "" && localName != addr.name {
			d.InterfaceKind = "ambiguous"
			return d
		}
		localName, localFlags = addr.name, addr.flags
	}
	if localName != "" {
		switch {
		case localFlags&net.FlagLoopback != 0:
			d.InterfaceKind = "loopback"
		case localFlags&net.FlagPointToPoint != 0:
			d.InterfaceKind = "point_to_point"
		default:
			d.InterfaceKind = "network_interface"
		}

		// Multiple addresses on the accepting interface are possible. Only
		// the prefix attached to the exact local socket address counts as
		// the socket prefix; other configured prefixes are separate facts.
		if d.PeerRelation != "local_socket_address" {
			d.PeerRelation = "outside_known_prefixes"
			for _, addr := range ifaces {
				switch {
				case addr.ip == peer:
					d.PeerRelation = "namespace_local_address"
				case d.PeerRelation != "namespace_local_address" && addr.ip == local && addr.prefix.Contains(peer):
					d.PeerRelation = "same_socket_prefix"
				case d.PeerRelation == "outside_known_prefixes" && addr.prefix.Contains(peer):
					d.PeerRelation = "other_known_prefix"
				}
			}
		}
	}
	if routesOK {
		if len(routes) == 0 {
			d.GatewayRelation = "no_default_gateway_reported"
		} else {
			d.GatewayRelation = "not_a_reported_default_gateway"
		}
		for _, route := range routes {
			if route.ip != peer {
				continue
			}
			if localName == "" {
				d.GatewayRelation = "matches_gateway_interface_unknown"
				break
			}
			if route.iface == localName {
				d.GatewayRelation = "matches_socket_interface_gateway"
				break
			}
			d.GatewayRelation = "matches_other_interface_gateway"
		}
	}
	return d
}
