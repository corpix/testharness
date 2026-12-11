package net

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"git.tatikoma.dev/corpix/atlas/errors"
)

type (
	Link                = netlink.Link
	LinkAddr            = netlink.Addr
	LinkState           = netlink.LinkOperState
	LinkAttrs           = netlink.LinkAttrs
	LinkFlags           = net.Flags
	LinkTypeVeth        = netlink.Veth
	LinkTypeBridge      = netlink.Bridge
	LinkTypeIfb         = netlink.Ifb
	LinkTypeWireguard   = netlink.Wireguard
	LinkTypeIp6Tnl      = netlink.Ip6tnl
	Scope               = netlink.Scope
	Route               = netlink.Route
	LinkUpdate          = netlink.LinkUpdate
	RouteUpdate         = netlink.RouteUpdate
	RouteDestination    = netlink.Destination
	RouteDestinationVia = netlink.Via
	RouteOption         func(*Route)
	RouteType           int
	RouteProtocol       = netlink.RouteProtocol
)

const (
	LinkStateUnknown        = LinkState(netlink.OperUnknown)
	LinkStateNotPresent     = LinkState(netlink.OperNotPresent)
	LinkStateDown           = LinkState(netlink.OperDown)
	LinkStateLowerLayerDown = LinkState(netlink.OperLowerLayerDown)
	LinkStateTesting        = LinkState(netlink.OperTesting)
	LinkStateDormant        = LinkState(netlink.OperDormant)
	LinkStateUp             = LinkState(netlink.OperUp)

	LinkFlagUp           = LinkFlags(net.FlagUp)
	LinkFlagBroadcast    = LinkFlags(net.FlagBroadcast)
	LinkFlagLoopback     = LinkFlags(net.FlagLoopback)
	LinkFlagPointToPoint = LinkFlags(net.FlagPointToPoint)
	LinkFlagMulticast    = LinkFlags(net.FlagMulticast)
	LinkFlagRunning      = LinkFlags(net.FlagRunning)

	LinkMTUEthernet = 1500 // Standard Ethernet MTU (most common for LANs)
	LinkMTUIPv6Min  = 1280 // Minimum link MTU required by IPv6.

	HeaderIPv4 = 20
	HeaderIPv6 = 40
	HeaderUDP  = 8

	ScopeUniverse = netlink.SCOPE_UNIVERSE
	ScopeSite     = netlink.SCOPE_SITE
	ScopeLink     = netlink.SCOPE_LINK
	ScopeHost     = netlink.SCOPE_HOST
	ScopeNowhere  = netlink.SCOPE_NOWHERE

	RouteTypeUnicast     = RouteType(unix.RTN_UNICAST)
	RouteTypeUnreachable = RouteType(unix.RTN_UNREACHABLE)

	RouteTableMain = unix.RT_TABLE_MAIN

	routeMetricIPv6Default = 1024
)

//

// NormalizeRouteScope returns the scope the kernel reports, which is always universe for ipv6
func NormalizeRouteScope(family IPFamily, scope Scope) Scope {
	if family == IPv6Family {
		return ScopeUniverse
	}
	return scope
}

func NormalizeRouteScopeFromCIDR(cidr string, scope Scope) Scope {
	ip, _, err := ParseIPNet(cidr)
	if err != nil {
		return scope
	}
	return NormalizeRouteScope(IPFamilyFromIP(ip), scope)
}

// NormalizeRouteMetric returns the metric the kernel stores: 0 when unset, and 1024 for an ipv6 metric of 0
func NormalizeRouteMetric(family IPFamily, metric *uint32) uint32 {
	var out uint32
	if metric != nil {
		out = *metric
	}
	if out == 0 && family == IPv6Family {
		return routeMetricIPv6Default
	}
	return out
}

func RouteMetric(route Route) *uint32 {
	metric := uint32(route.Priority)
	return &metric
}

func NormalizeRouteMetricFromCIDR(cidr string, metric *uint32) uint32 {
	family, err := IPFamilyFromCIDR(cidr)
	if err != nil {
		return NormalizeRouteMetric(IPv4Family, metric)
	}
	return NormalizeRouteMetric(family, metric)
}

func RouteOptScope(s Scope) RouteOption {
	return func(r *Route) {
		r.Scope = s
	}
}

func RouteOptGateway(s net.IP) RouteOption {
	return func(r *Route) {
		r.Gw = s
	}
}

func RouteOptMetric(m int) RouteOption {
	return func(r *Route) {
		r.Priority = m
	}
}

func RouteOptTable(table int) RouteOption {
	return func(r *Route) {
		r.Table = table
	}
}

func RouteOptType(t RouteType) RouteOption {
	return func(r *Route) {
		r.Type = int(t)
	}
}

func RouteOptProtocol(p RouteProtocol) RouteOption {
	return func(r *Route) {
		r.Protocol = p
	}
}

func RouteOptDst(ipnet *IPNet) RouteOption {
	return func(r *Route) {
		r.Dst = ipnet
	}
}

func RouteOptLink(link Link) RouteOption {
	return func(r *Route) {
		r.LinkIndex = link.Attrs().Index
	}
}

func NewRoute(family IPFamily, opts ...RouteOption) *Route {
	route := &netlink.Route{Family: int(family)}
	for _, opt := range opts {
		opt(route)
	}
	return route
}

func AddRoute(route *Route) error {
	if err := netlink.RouteAdd(route); err != nil {
		return errors.Wrap(err, "failed to add route")
	}
	return nil
}

func ReplaceRoute(route *Route) error {
	if err := netlink.RouteReplace(route); err != nil {
		return errors.Wrap(err, "failed to replace route")
	}
	return nil
}

func DelRoute(route *Route) error {
	if err := netlink.RouteDel(route); err != nil {
		return errors.Wrap(err, "failed to del route")
	}
	return nil
}

//

func AddLink(link Link) error {
	return netlink.LinkAdd(link)
}

func EnsureLink(link Link) error {
	err := netlink.LinkAdd(link)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrExist) && !errors.Is(err, unix.EEXIST) {
		return err
	}

	name := link.Attrs().Name
	existing, err := GetLinkByName(name)
	if err != nil {
		return err
	}
	if existing.Type() != link.Type() {
		return &ErrLinkKindConflict{
			Name: name,
			Want: link.Type(),
			Got:  existing.Type(),
		}
	}
	return nil
}

func GetLinkList() ([]Link, error) {
	return netlink.LinkList()
}

func GetLink(linkName string) (Link, error) {
	return GetLinkByName(linkName)
}

func SetLinkMasterByName(linkName, masterName string) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	master, err := GetLinkByName(masterName)
	if err != nil {
		return err
	}
	return SetLinkMaster(link, master)
}

func SetLinkMaster(link, master Link) error {
	return netlink.LinkSetMaster(link, master)
}

func SetLinkNoMasterByName(linkName string) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	return SetLinkNoMaster(link)
}

func SetLinkNoMaster(link Link) error {
	return netlink.LinkSetNoMaster(link)
}

func GetLinkByName(linkName string) (Link, error) {
	link, err := netlink.LinkByName(linkName)
	if err != nil {
		return nil, errors.Wrapf(mapLinkError(err), "failed to get link by name %q", linkName)
	}
	return link, nil
}

// GetLinkMTUIn reports the kernel MTU of a device in namespace. The empty
// namespace is the caller's own.
func GetLinkMTUIn(namespace string, linkName string) (int, error) {
	var mtu int
	err := WithNamedNs(namespace, func() error {
		link, err := GetLinkByName(linkName)
		if err != nil {
			return err
		}
		mtu = link.Attrs().MTU
		return nil
	})
	return mtu, err
}

func GetLinkByIndex(linkIndex int) (Link, error) {
	link, err := netlink.LinkByIndex(linkIndex)
	if err != nil {
		return nil, errors.Wrapf(mapLinkError(err), "failed to get link by index #%d", linkIndex)
	}
	return link, nil
}

func DelLinkByName(linkName string) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}

	return mapLinkError(netlink.LinkDel(link))
}

func SetLinkStateByName(linkName string, state LinkState) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	switch state {
	case LinkStateUp:
		return netlink.LinkSetUp(link)
	case LinkStateDown:
		return netlink.LinkSetDown(link)
	default:
		return errors.Errorf("unsupported link state to set %q", state.String())
	}
}

func SetLinkMTUByName(linkName string, mtu int) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	return netlink.LinkSetMTU(link, mtu)
}

func AddIp6TnlLink(name, local, remote string) error {
	localIP := ParseIP(local)
	if localIP == nil {
		return errors.Errorf("invalid local %q", local)
	}
	remoteIP := ParseIP(remote)
	if remoteIP == nil {
		return errors.Errorf("invalid remote %q", remote)
	}
	link := &LinkTypeIp6Tnl{
		LinkAttrs: LinkAttrs{Name: name},
		Local:     localIP,
		Remote:    remoteIP,
		Proto:     unix.IPPROTO_IPV6,
	}
	return EnsureLink(link)
}

func GetLinkStateByName(linkName string) (LinkState, error) {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return LinkStateUnknown, err
	}
	return link.Attrs().OperState, nil
}

func WaitLinkStateByName(ctx context.Context, linkName string, states ...LinkState) error {
	var (
		wait       time.Duration = 1
		waitFactor time.Duration = 10
		waitMax    time.Duration = 100
	)
	for {
		currentState, err := GetLinkStateByName(linkName)
		if err != nil {
			return err
		}
		for _, state := range states {
			if state == currentState {
				return nil
			}
		}
		if wait < waitMax {
			wait += waitFactor
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait * time.Millisecond):
		}
	}
}

func WaitLinkByName(ctx context.Context, linkName string) (Link, error) {
	var (
		wait       time.Duration = 1
		waitFactor time.Duration = 10
		waitMax    time.Duration = 100
	)
	for {
		link, err := GetLinkByName(linkName)
		if err == nil {
			return link, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			if wait < waitMax {
				wait += waitFactor
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait * time.Millisecond):
			}
		} else {
			return nil, err
		}
	}
}

func WaitLinkAddrByName(ctx context.Context, linkName string, cidr string) error {
	var (
		wait       time.Duration = 1
		waitFactor time.Duration = 10
		waitMax    time.Duration = 100
	)
	want, _, err := ParseIPNet(cidr)
	if err != nil {
		return errors.Wrapf(err, "failed to parse address %q", cidr)
	}
	for {
		link, err := GetLinkByName(linkName)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			for _, family := range IPFamilies {
				addrs, err := GetLinkAddrList(link, family)
				if err != nil {
					return err
				}
				for _, a := range addrs {
					if a.IP.Equal(want) {
						return nil
					}
				}
			}
		}
		if wait < waitMax {
			wait += waitFactor
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait * time.Millisecond):
		}
	}
}

func AddLinkAddr(link Link, addr string) error {
	a, err := netlink.ParseAddr(addr)
	if err != nil {
		return err
	}
	return netlink.AddrAdd(link, a)
}

func GetLinkAddrList(link Link, family IPFamily) ([]LinkAddr, error) {
	return netlink.AddrList(link, int(family))
}

func DelLinkAddr(link Link, addr string) error {
	a, err := netlink.ParseAddr(addr)
	if err != nil {
		return err
	}
	return netlink.AddrDel(link, a)
}

func GetGatewayForIP(ipAddr net.IP) (net.IP, string, error) {
	routes, err := netlink.RouteGet(ipAddr)
	if err != nil {
		return nil, "", errors.Wrap(err, "failed to get route to destination")
	}
	if len(routes) == 0 {
		return nil, "", errors.Errorf("no route found for the specified IP address")
	}

	route := routes[0]
	if route.Gw == nil {
		return nil, "", errors.Errorf("no gateway found for the specified IP address")
	}

	link, err := netlink.LinkByIndex(route.LinkIndex)
	if err != nil {
		return nil, "", errors.Wrap(err, "failed to get gateway interface")
	}

	return route.Gw, link.Attrs().Name, nil
}

func GetDefaultGatewayLinkName(family IPFamily) (string, error) {
	filter := &netlink.Route{Dst: nil}
	routes, err := netlink.RouteListFiltered(int(family), filter, netlink.RT_FILTER_DST)
	if err != nil {
		return "", errors.Wrap(err, "failed to find default gateway route")
	}
	if len(routes) == 0 {
		return "", errors.Errorf("no default gateway found among operating system routes")
	}
	route := routes[0]
	link, err := netlink.LinkByIndex(route.LinkIndex)
	if err != nil {
		return "", errors.Wrap(err, "failed to get default gateway interface")
	}

	return link.Attrs().Name, nil
}

func GetLinkForwardingState(linkName string, family IPFamily) (bool, error) {
	var procPathTpl string
	switch family {
	case unix.AF_INET:
		procPathTpl = "/proc/sys/net/ipv4/conf/%s/forwarding"
	case unix.AF_INET6:
		procPathTpl = "/proc/sys/net/ipv6/conf/%s/forwarding"
	default:
		return false, errors.Errorf("unsupported address family: %d", family)
	}

	procPath := fmt.Sprintf(procPathTpl, linkName)
	content, err := os.ReadFile(procPath)
	if err != nil {
		return false, errors.Wrapf(err, "failed to read %s", procPath)
	}

	value := bytes.TrimSpace(content)
	return bytes.Equal(value, []byte("1")), nil
}

func AddDefaultRouteByName(family IPFamily, linkName string, opts ...RouteOption) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	route := &netlink.Route{
		LinkIndex: link.Attrs().Index,
		Scope:     netlink.SCOPE_UNIVERSE,
		Family:    int(family),
	}
	for _, opt := range opts {
		opt(route)
	}
	return netlink.RouteAdd(route)
}

func AddLinkIPRouteByName(ip net.IP, linkName string, opts ...RouteOption) error {
	return AddLinkIPNetRouteByName(UnicastIPNetFromIP(ip), linkName, opts...)
}

func AddLinkIPNetRoute(ipnet *IPNet, link Link, opts ...RouteOption) error {
	route := &netlink.Route{
		LinkIndex: link.Attrs().Index,
		Dst:       ipnet,
	}
	for _, opt := range opts {
		opt(route)
	}
	err := netlink.RouteAdd(route)
	if err != nil {
		return errors.Wrap(err, "failed to add route")
	}
	return nil
}

func AddLinkIPNetRouteByName(ipnet *IPNet, linkName string, opts ...RouteOption) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	return AddLinkIPNetRoute(ipnet, link, opts...)
}

func AddLinkRoute(subnet string, link Link, opts ...RouteOption) error {
	_, ipnet, err := ParseIPNet(subnet)
	if err != nil {
		return errors.Wrap(err, "failed to parse CIDR")
	}

	return AddLinkIPNetRoute(ipnet, link, opts...)
}

func AddLinkRouteByName(subnet string, linkName string, opts ...RouteOption) error {
	_, ipnet, err := ParseIPNet(subnet)
	if err != nil {
		return errors.Wrap(err, "failed to parse CIDR")
	}

	return AddLinkIPNetRouteByName(ipnet, linkName, opts...)
}

func ReplaceLinkIPNetRoute(ipnet *IPNet, link Link, opts ...RouteOption) error {
	route := &netlink.Route{
		LinkIndex: link.Attrs().Index,
		Dst:       ipnet,
	}
	for _, opt := range opts {
		opt(route)
	}
	return ReplaceRoute(route)
}

func ReplaceLinkIPNetRouteByName(ipnet *IPNet, linkName string, opts ...RouteOption) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	return ReplaceLinkIPNetRoute(ipnet, link, opts...)
}

func ReplaceLinkRouteByName(subnet string, linkName string, opts ...RouteOption) error {
	_, ipnet, err := ParseIPNet(subnet)
	if err != nil {
		return errors.Wrap(err, "failed to parse CIDR")
	}

	return ReplaceLinkIPNetRouteByName(ipnet, linkName, opts...)
}

func GetLinkRoutes(link Link, family IPFamily) ([]Route, error) {
	return netlink.RouteList(link, int(family))
}

func GetLinkRoutesByName(linkName string, family IPFamily) ([]Route, error) {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return nil, err
	}
	return GetLinkRoutes(link, family)
}

// SubscribeLinkUpdates reports link changes in ns until done is closed. The
// subscription is namespace scoped, so the caller does not switch namespaces.
func SubscribeLinkUpdates(ch chan<- LinkUpdate, done <-chan void, ns NsHandle) error {
	err := netlink.LinkSubscribeWithOptions(ch, done, netlink.LinkSubscribeOptions{
		Namespace: &ns,
	})
	return errors.Wrap(err, "failed to subscribe to link updates")
}

// SubscribeRouteUpdates reports route changes in ns until done is closed.
func SubscribeRouteUpdates(ch chan<- RouteUpdate, done <-chan void, ns NsHandle) error {
	err := netlink.RouteSubscribeWithOptions(ch, done, netlink.RouteSubscribeOptions{
		Namespace: &ns,
	})
	return errors.Wrap(err, "failed to subscribe to route updates")
}

// RouteEgress describes one usable egress a route resolves to. RouteMTU is 0
// when the route carries no MTU attribute.
type RouteEgress struct {
	Namespace string
	Device    string
	LinkIndex int
	DeviceMTU int
	RouteMTU  int
}

// GetRouteEgressTo resolves the egresses the kernel would use to reach ip in the
// current namespace, one entry per usable nexthop. A nexthop whose device cannot
// be resolved is an error rather than an omission, so callers never aggregate
// over a subset of the paths a packet may take.
func GetRouteEgressTo(ip IP) ([]RouteEgress, error) {
	routes, err := netlink.RouteGet(ip)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get route to %q", ip)
	}

	var out []RouteEgress
	for _, route := range routes {
		indexes := []int{route.LinkIndex}
		if len(route.MultiPath) > 0 {
			indexes = indexes[:0]
			for _, hop := range route.MultiPath {
				indexes = append(indexes, hop.LinkIndex)
			}
		}
		for _, index := range indexes {
			if index <= 0 {
				return nil, errors.Errorf("route to %q has no egress link index", ip)
			}
			link, err := GetLinkByIndex(index)
			if err != nil {
				return nil, errors.Wrapf(err, "failed to resolve egress of route to %q", ip)
			}
			out = append(out, RouteEgress{
				Device:    link.Attrs().Name,
				LinkIndex: index,
				DeviceMTU: link.Attrs().MTU,
				RouteMTU:  route.MTU,
			})
		}
	}
	return out, nil
}

func GetRoutes(family IPFamily) ([]Route, error) {
	filter := &netlink.Route{Table: unix.RT_TABLE_UNSPEC}
	return netlink.RouteListFiltered(int(family), filter, netlink.RT_FILTER_TABLE)
}

func DelDefaultRoute(family IPFamily, opts ...RouteOption) error {
	filter := &netlink.Route{Dst: nil}
	for _, opt := range opts {
		opt(filter)
	}
	routes, err := netlink.RouteListFiltered(int(family), filter, netlink.RT_FILTER_DST)
	if err != nil {
		return errors.Wrap(err, "failed to list routes")
	}
	if len(routes) == 0 {
		return nil
	}
	return netlink.RouteDel(&routes[0])
}

func DelLinkIPRouteByName(ip net.IP, linkName string) error {
	return DelLinkIPNetRouteByName(UnicastIPNetFromIP(ip), linkName)
}

func DelLinkIPNetRoute(ipnet *IPNet, link Link, opts ...RouteOption) error {
	filter := &netlink.Route{
		LinkIndex: link.Attrs().Index,
		Dst:       ipnet,
	}
	for _, opt := range opts {
		opt(filter)
	}
	err := netlink.RouteDel(filter)
	if err != nil {
		return errors.Wrap(err, "failed to del route")
	}
	return nil
}

func DelLinkIPNetRouteByName(ipnet *IPNet, linkName string, opts ...RouteOption) error {
	link, err := GetLinkByName(linkName)
	if err != nil {
		return err
	}
	return DelLinkIPNetRoute(ipnet, link, opts...)
}

func DelLinkRouteByName(subnet string, linkName string, opts ...RouteOption) error {
	_, ipnet, err := ParseIPNet(subnet)
	if err != nil {
		return errors.Wrap(err, "failed to parse CIDR")
	}

	return DelLinkIPNetRouteByName(ipnet, linkName, opts...)
}

func DelLinkRoute(subnet string, link Link, opts ...RouteOption) error {
	_, ipnet, err := ParseIPNet(subnet)
	if err != nil {
		return errors.Wrap(err, "failed to parse CIDR")
	}

	return DelLinkIPNetRoute(ipnet, link, opts...)
}

func mapLinkError(err error) error {
	if err != nil {
		if _, ok := err.(netlink.LinkNotFoundError); ok {
			// fixme: for some reason authors of netlink library decided
			// to make separate type for error and not chained os error wtf
			return errors.Chain(err, os.ErrNotExist)
		}
		return err
	}
	return nil
}
