package net

import (
	"fmt"
	"net"
	"net/netip"
	"time"

	"golang.org/x/sys/unix"

	"git.tatikoma.dev/corpix/atlas/errors"
)

type (
	Addr     = net.Addr
	Conn     = net.Conn
	Listener = net.Listener

	Address     = netip.Addr
	AddressPort = netip.AddrPort
	IP          = net.IP
	IP4         = [4]byte
	IP16        = [16]byte
	IPNet       = net.IPNet
	IPNets      []IPNet
	IPMask      = net.IPMask
	IPPrefix    = netip.Prefix
	IPFamily    uint8

	Resolver     = net.Resolver
	DNSError     = net.DNSError
	Error        = net.Error
	Dialer       = net.Dialer
	ListenConfig = net.ListenConfig

	TCPAddr = net.TCPAddr
	UDPAddr = net.UDPAddr
	IPAddr  = net.IPAddr

	void = struct{}
)

var (
	IPFamilies = []IPFamily{
		IPv4Family,
		IPv6Family,
	}

	DefaultResolver = net.DefaultResolver

	ErrStopIteration = fmt.Errorf("stop iteration")
)

// WildcardListenIP returns an IPv6 wildcard when the host can bind one, or IPv4 otherwise.
func WildcardListenIP() netip.Addr {
	listener, err := net.Listen("tcp", "[::]:0")
	if err != nil {
		return netip.IPv4Unspecified()
	}
	_ = listener.Close()
	return netip.IPv6Unspecified()
}

const (
	IPv4Family = IPFamily(unix.AF_INET)
	IPv6Family = IPFamily(unix.AF_INET6)

	IPv4Len = net.IPv4len
	IPv6Len = net.IPv6len

	IPv4MaxPrefix = IPv4Len * 8
	IPv6MaxPrefix = IPv6Len * 8
)

func (f IPFamily) String() string {
	switch f {
	case IPv4Family:
		return "ipv4"
	case IPv6Family:
		return "ipv6"
	default:
		return ""
	}
}

func (f IPFamily) ShortString() string {
	switch f {
	case IPv4Family:
		return "4"
	case IPv6Family:
		return "6"
	default:
		return ""
	}
}

func (ns IPNets) String() string {
	result := "["
	for n, v := range ns {
		result += v.String()
		if len(ns) != n+1 {
			result += ","
		}
	}
	result += "]"
	return result
}

func (ns IPNets) Equal(other IPNets) bool {
	if len(ns) != len(other) {
		return false
	}
	seen := make(map[string]int, len(ns))
	for _, v := range ns {
		seen[v.String()]++
	}
	for _, v := range other {
		key := v.String()
		seen[key]--
		if seen[key] < 0 {
			return false
		}
	}
	return true
}

func ParseIP(s string) net.IP                        { return net.ParseIP(s) }
func ParseIPNet(s string) (IP, *IPNet, error)        { return net.ParseCIDR(s) }
func ParseAddress(s string) (Address, error)         { return netip.ParseAddr(s) }
func ParseAddressPort(s string) (AddressPort, error) { return netip.ParseAddrPort(s) }
func ParsePrefix(s string) (IPPrefix, error)         { return netip.ParsePrefix(s) }
func NewIPMask(ones, bits int) IPMask                { return net.CIDRMask(ones, bits) }
func LookupIP(host string) ([]IP, error)             { return net.LookupIP(host) }
func AddressFrom4(b IP4) netip.Addr                  { return netip.AddrFrom4(b) }
func AddressFromSlice(b []byte) (Address, bool)      { return netip.AddrFromSlice(b) }
func AddressFrom16(b IP16) netip.Addr                { return netip.AddrFrom16(b) }
func AddressPortFrom(a Address, port uint16) AddressPort {
	return netip.AddrPortFrom(a, port)
}
func PrefixFrom(a Address, bits int) IPPrefix    { return netip.PrefixFrom(a, bits) }
func Dial(network, address string) (Conn, error) { return net.Dial(network, address) }
func Pipe() (Conn, Conn)                         { return net.Pipe() }
func Listen(network, address string) (Listener, error) {
	return net.Listen(network, address)
}

func DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout(network, address, timeout)
}

func ResolveUDPAddr(network, address string) (*UDPAddr, error) {
	return net.ResolveUDPAddr(network, address)
}

func SplitHostPort(hostport string) (host, port string, err error) {
	return net.SplitHostPort(hostport)
}
func JoinHostPort(host, port string) string { return net.JoinHostPort(host, port) }

func IPNetFromIPString(ipStr string) *IPNet {
	ip := ParseIP(ipStr)
	if ip == nil {
		return nil
	}
	return UnicastIPNetFromIP(ip)
}

func IsIPv4(ip net.IP) bool { return ip.To4() != nil }
func IsIPv6(ip net.IP) bool { return !IsIPv4(ip) }

func IPFamilyFromString(addr string) (IPFamily, error) {
	ip := net.ParseIP(addr)
	if ip == nil {
		return 0, fmt.Errorf("invalid IP address: %s", addr)
	}
	return IPFamilyFromIP(ip), nil
}

func IPFamilyFromIP(ip net.IP) IPFamily {
	if IsIPv4(ip) {
		return IPv4Family
	}
	return IPv6Family
}

func IPFamilyFromIPNet(ipnet *IPNet) (IPFamily, error) {
	return IPFamilyFromIP(ipnet.IP), nil
}

func IPFamilyFromIPNetString(ipnetStr string) (IPFamily, error) {
	ipnet := IPNetFromIPString(ipnetStr)
	if ipnet == nil {
		return 0, fmt.Errorf("invalid IPNet address: %s", ipnetStr)
	}
	return IPFamilyFromIPNet(ipnet)
}

func IPFamilyFromCIDR(cidr string) (IPFamily, error) {
	_, ipnet, err := ParseIPNet(cidr)
	if err != nil {
		return 0, errors.Wrapf(err, "failed to parse cidr %q", cidr)
	}
	return IPFamilyFromIPNet(ipnet)
}

func IPFamiliesFromCIDRs(cidrs []string) (map[IPFamily]void, error) {
	out := map[IPFamily]void{}
	for _, cidr := range cidrs {
		family, err := IPFamilyFromCIDR(cidr)
		if err != nil {
			return nil, err
		}
		out[family] = void{}
	}
	return out, nil
}

func ParsePrefixes(cidrs []string) ([]IPPrefix, error) {
	out := make([]IPPrefix, 0, len(cidrs))
	for _, cidr := range cidrs {
		prefix, err := ParsePrefix(cidr)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to parse prefix %q", cidr)
		}
		out = append(out, prefix)
	}
	return out, nil
}

func UnicastIPNet(ipnet *net.IPNet) *net.IPNet {
	var mask IPMask

	if IsIPv4(ipnet.IP) {
		mask = NewIPMask(IPv4MaxPrefix, IPv4MaxPrefix)
	} else {
		mask = NewIPMask(IPv6MaxPrefix, IPv6MaxPrefix)
	}

	res := *ipnet
	res.Mask = mask
	return &res
}

func UnicastIPNetFromIP(ip net.IP) *net.IPNet {
	return UnicastIPNet(&net.IPNet{
		IP: ip,
	})
}

func IPInIPNetString(ipStr, ipnetStr string) (bool, error) {
	ip := ParseIP(ipStr)
	if ip == nil {
		return false, ErrInvalidIP
	}

	_, ipnet, err := ParseIPNet(ipnetStr)
	if err != nil {
		return false, fmt.Errorf("invalid ipnet: %v", err)
	}

	return ipnet.Contains(ip), nil
}

// InterfaceAddress returns the first unicast address of the named interface,
// preferring IPv4 the way a dual stack host picks its source address.
func InterfaceAddress(name string) (Address, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return Address{}, errors.Wrapf(err, "failed to lookup interface %q", name)
	}

	addrs, err := iface.Addrs()
	if err != nil {
		return Address{}, errors.Wrapf(err, "failed to list addresses of interface %q", name)
	}

	var fallback Address
	for _, addr := range addrs {
		ipnet, ok := addr.(*IPNet)
		if !ok {
			continue
		}

		if ip4 := ipnet.IP.To4(); ip4 != nil {
			return AddressFrom4(IP4(ip4)), nil
		}
		if !fallback.IsValid() {
			var ip6 IP16
			copy(ip6[:], ipnet.IP.To16())
			fallback = AddressFrom16(ip6)
		}
	}

	if fallback.IsValid() {
		return fallback, nil
	}
	return Address{}, errors.Errorf("no unicast address found on interface %q", name)
}

func ResolveToIP(hostnameOrIP string) (IP, error) {
	ip := ParseIP(hostnameOrIP)
	if ip != nil {
		return ip, nil
	}

	ips, err := LookupIP(hostnameOrIP)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no IP addresses found for %s", hostnameOrIP)
	}

	return ips[0], nil
}

func AddressFromAddr(addr Addr) (Address, error) {
	var ip IP
	switch a := addr.(type) {
	case *TCPAddr:
		ip = a.IP
	case *UDPAddr:
		ip = a.IP
	default:
		return Address{}, fmt.Errorf("unsupported address type: %T", addr)
	}

	ip4 := ip.To4()
	if ip4 != nil {
		return netip.AddrFrom4(IP4{
			ip4[0],
			ip4[1],
			ip4[2],
			ip4[3],
		}), nil
	}

	var ip6 IP16
	copy(ip6[:], ip.To16())

	return netip.AddrFrom16(ip6), nil
}
