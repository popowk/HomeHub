package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

type probeRouteResult struct {
	Selection string `json:"selection"`
	Source string `json:"source,omitempty"`
	TargetRelation string `json:"target_relation,omitempty"`
}

func routeSourceClass(ip netip.Addr) string {
	switch {
	case !ip.IsValid() || ip.IsUnspecified(): return "unknown"
	case ip.IsLoopback(): return "loopback"
	case ip.IsLinkLocalUnicast(): return "link_local"
	case ip.IsPrivate(): return "private"
	default: return "other"
	}
}

func routeSubnetRelation(source,target netip.Addr, addrs []net.Addr) string {
	present:=false
	for _,addr:=range addrs {
		p,err:=netip.ParsePrefix(addr.String())
		if err!=nil || p.Addr().Unmap()!=source{continue}
		present=true
		if p.Contains(target){return "same_source_subnet"}
	}
	if present{return "outside_source_subnet"}
	return "unknown"
}

// A connected UDP socket only asks the kernel to select a source. No payload
// is written; this does not test UDP or TCP reachability at the device.
func probeRoute(parent context.Context, rawURL string) *probeRouteResult {
	u,err:=url.Parse(rawURL)
	if err!=nil || (u.Scheme!="http" && u.Scheme!="https"){return nil}
	target,err:=netip.ParseAddr(u.Hostname())
	if err!=nil || !target.IsPrivate() || target.Zone()!="" || target.Is4In6(){return nil}
	port:=u.Port()
	if port==""{port="80";if u.Scheme=="https"{port="443"}}
	ctx,cancel:=context.WithTimeout(parent,200*time.Millisecond)
	defer cancel()
	network:="udp4";if target.Is6(){network="udp6"}
	result:=&probeRouteResult{Selection:"unknown"}
	conn,err:=(&net.Dialer{}).DialContext(ctx,network,net.JoinHostPort(target.String(),port))
	if err!=nil{
		if errors.Is(err,syscall.ENETUNREACH)||errors.Is(err,syscall.EHOSTUNREACH){result.Selection="unreachable"}
		return result
	}
	local,ok:=conn.LocalAddr().(*net.UDPAddr)
	_ = conn.Close()
	if !ok{return result}
	ip:=local.AddrPort().Addr().Unmap()
	result.Selection="selected"
	result.Source=routeSourceClass(ip)
	result.TargetRelation="unknown"
	if addrs,err:=net.InterfaceAddrs();err==nil{result.TargetRelation=routeSubnetRelation(ip,target,addrs)}
	return result
}
