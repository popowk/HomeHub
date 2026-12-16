package main

import ("context";"net";"net/netip";"testing")

func TestProbeRouteRedactedClassifications(t *testing.T){
 IP:=netip.MustParseAddr
 addrs:=[]net.Addr{&net.IPNet{IP:net.ParseIP("192.168.2.10").To4(),Mask:net.CIDRMask(24,32)}}
 if routeSourceClass(IP("192.168.2.10"))!="private"||routeSubnetRelation(IP("192.168.2.10"),IP("192.168.2.5"),addrs)!="same_source_subnet"||routeSubnetRelation(IP("192.168.2.10"),IP("192.168.3.5"),addrs)!="outside_source_subnet"||routeSubnetRelation(IP("192.168.2.11"),IP("192.168.2.5"),addrs)!="unknown"{t.Fatal("unexpected source classification")}
 for _,raw:=range []string{"http://127.0.0.1:5000","https://example.org","http://1.1.1.1","http://[::ffff:192.168.2.5]","ftp://192.168.2.5"}{if probeRoute(context.Background(),raw)!=nil{t.Fatalf("probed unsupported target %s",raw)}}
}
