package net

import (
	"net"
	"strconv"
	"strings"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"

	"git.tatikoma.dev/corpix/atlas/errors"
)

type (
	IPSetType string

	IPSetEntry struct {
		CIDR      string
		Interface string
		Mark      uint32
		MarkMask  uint32
	}
	IPSetEntries []IPSetEntry
	IPSet        struct {
		Name    string
		Type    IPSetType
		Entries IPSetEntries
		Family  IPFamily
		Skbinfo bool
	}
)

const (
	IPSetTypeHashNet      = IPSetType("hash:net")
	IPSetTypeHashNetIface = IPSetType("hash:net,iface")

	// IPSetNameMax is the longest set name, the kernel needs one more byte for the terminator
	IPSetNameMax = nl.IPSET_MAXNAMELEN - 1

	// IPSetMaxElements is the kernel default size, the same as sets created by the ipset command
	IPSetMaxElements = 65536
)

var ErrIPSetNotFound = errors.New("ipset not found")

func (e IPSetEntry) markSpec() string {
	return "0x" + strconv.FormatUint(uint64(e.Mark), 16) + "/0x" + strconv.FormatUint(uint64(e.MarkMask), 16)
}

func (e IPSetEntry) String() string {
	out := NormalizeIPSetCIDR(e.CIDR)
	if e.Interface != "" {
		out += "," + e.Interface
	}
	if e.MarkMask != 0 {
		out += " skbmark " + e.markSpec()
	}
	return out
}

// key identifies an entry without its mark, so changing the mark updates the entry in place
func (e IPSetEntry) key() string {
	out := NormalizeIPSetCIDR(e.CIDR)
	if e.Interface != "" {
		out += "," + e.Interface
	}
	return out
}

func (e IPSetEntry) netlink() (*netlink.IPSetEntry, error) {
	_, ipnet, err := ParseIPNet(NormalizeIPSetCIDR(e.CIDR))
	if err != nil {
		return nil, errors.Wrapf(err, "failed to parse ipset entry %q", e.CIDR)
	}
	ones, _ := ipnet.Mask.Size()
	out := &netlink.IPSetEntry{
		IP:      ipnet.IP,
		CIDR:    uint8(ones),
		IFace:   e.Interface,
		Replace: true,
	}
	if e.MarkMask != 0 {
		mark, mask := e.Mark, e.MarkMask
		out.SkbMark, out.SkbMarkMask = &mark, &mask
	}
	return out, nil
}

func (s *IPSet) Equal(v *IPSet) bool {
	if !s.SameShape(v) || len(s.Entries) != len(v.Entries) {
		return false
	}
	seen := make(map[string]int, len(s.Entries))
	for _, entry := range s.Entries {
		seen[entry.String()]++
	}
	for _, entry := range v.Entries {
		key := entry.String()
		if seen[key] == 0 {
			return false
		}
		seen[key]--
	}
	return true
}

// SameShape reports whether the sets have the same type and family, which cannot change after creation
func (s *IPSet) SameShape(v *IPSet) bool {
	return s.Name == v.Name && s.Type == v.Type && s.Family == v.Family && s.Skbinfo == v.Skbinfo
}

// Diff returns the entries to add and to delete to turn observed into s, a changed mark is only an add
func (s *IPSet) Diff(observed *IPSet) (add, del []IPSetEntry) {
	if observed == nil {
		return s.Entries, nil
	}

	held := make(map[string]IPSetEntry, len(observed.Entries))
	for _, entry := range observed.Entries {
		held[entry.key()] = entry
	}
	desired := make(map[string]void, len(s.Entries))
	for _, entry := range s.Entries {
		key := entry.key()
		if _, ok := desired[key]; ok {
			continue
		}
		desired[key] = void{}
		if current, ok := held[key]; ok && current.String() == entry.String() {
			continue
		}
		add = append(add, entry)
	}
	for _, entry := range observed.Entries {
		if _, ok := desired[entry.key()]; !ok {
			del = append(del, entry)
		}
	}
	return add, del
}

// Uniq removes repeated entries, keeping the first one
func (e IPSetEntries) Uniq() IPSetEntries {
	var (
		seen = make(map[string]void, len(e))
		out  = make(IPSetEntries, 0, len(e))
	)
	for _, entry := range e {
		key := entry.key()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = void{}
		out = append(out, entry)
	}
	return out
}

func NormalizeIPSetCIDR(value string) string {
	if !strings.Contains(value, "/") {
		ip := ParseIP(value)
		if ip == nil {
			return value
		}
		return UnicastIPNetFromIP(ip).String()
	}
	_, ipnet, err := ParseIPNet(value)
	if err != nil {
		return value
	}
	return ipnet.String()
}

func newIPSetEntry(entry netlink.IPSetEntry) (IPSetEntry, error) {
	if entry.IP == nil {
		return IPSetEntry{}, errors.New("ipset entry carries no address")
	}
	bits := IPv6MaxPrefix
	if entry.IP.To4() != nil {
		bits = IPv4MaxPrefix
	}
	// a missing prefix length means a single address, the kernel rejects an explicit zero
	ones := int(entry.CIDR)
	if ones == 0 {
		ones = bits
	}
	mask := net.CIDRMask(ones, bits)
	out := IPSetEntry{
		CIDR:      (&IPNet{IP: entry.IP.Mask(mask), Mask: mask}).String(),
		Interface: entry.IFace,
	}
	if entry.SkbMark != nil {
		out.Mark = *entry.SkbMark
		out.MarkMask = ^uint32(0)
		if entry.SkbMarkMask != nil {
			out.MarkMask = *entry.SkbMarkMask
		}
	}
	return out, nil
}

func newIPSet(result *netlink.IPSetResult) (*IPSet, error) {
	out := &IPSet{
		Name:    result.SetName,
		Type:    IPSetType(result.TypeName),
		Family:  IPFamily(result.Family),
		Skbinfo: result.CadtFlags&nl.IPSET_FLAG_WITH_SKBINFO != 0,
	}
	for _, entry := range result.Entries {
		converted, err := newIPSetEntry(entry)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to read an entry of ipset %q", result.SetName)
		}
		out.Entries = append(out.Entries, converted)
	}
	return out, nil
}

func ipsetError(err error, name string) error {
	if errors.Is(err, unix.ENOENT) {
		return ErrIPSetNotFound
	}
	return errors.Wrapf(err, "ipset %q", name)
}

func CreateIPSet(set *IPSet) error {
	err := netlink.IpsetCreate(set.Name, string(set.Type), netlink.IpsetCreateOptions{
		Replace:     true,
		Skbinfo:     set.Skbinfo,
		Family:      uint8(set.Family),
		MaxElements: IPSetMaxElements,
	})
	return errors.Wrapf(err, "failed to create ipset %q of type %q", set.Name, set.Type)
}

func DestroyIPSet(name string) error {
	err := netlink.IpsetDestroy(name)
	if err != nil {
		return errors.Wrapf(ipsetError(err, name), "failed to destroy ipset %q", name)
	}
	return nil
}

func AddIPSetEntry(name string, entry IPSetEntry) error {
	converted, err := entry.netlink()
	if err != nil {
		return err
	}
	err = netlink.IpsetAdd(name, converted)
	if err != nil {
		return errors.Wrapf(ipsetError(err, name), "failed to add %q to ipset %q", entry.String(), name)
	}
	return nil
}

func DelIPSetEntry(name string, entry IPSetEntry) error {
	converted, err := entry.netlink()
	if err != nil {
		return err
	}
	err = netlink.IpsetDel(name, converted)
	if err != nil {
		return errors.Wrapf(ipsetError(err, name), "failed to delete %q from ipset %q", entry.String(), name)
	}
	return nil
}

func GetIPSet(name string) (*IPSet, error) {
	result, err := netlink.IpsetList(name)
	if err != nil {
		return nil, errors.Wrapf(ipsetError(err, name), "failed to read ipset %q", name)
	}
	return newIPSet(result)
}

// ListIPSets reads all sets, merging sets the kernel split into several messages
func ListIPSets() ([]*IPSet, error) {
	results, err := netlink.IpsetListAll()
	if err != nil {
		return nil, errors.Wrap(err, "failed to list ipsets")
	}
	return mergeIPSets(results)
}

func mergeIPSets(results []netlink.IPSetResult) ([]*IPSet, error) {
	var (
		out    []*IPSet
		byName = map[string]*IPSet{}
	)
	for _, result := range results {
		if result.SetName == "" {
			continue
		}
		set, err := newIPSet(&result)
		if err != nil {
			return nil, err
		}
		held, ok := byName[set.Name]
		if !ok {
			byName[set.Name] = set
			out = append(out, set)
			continue
		}
		if set.Type != "" {
			held.Type = set.Type
			held.Family = set.Family
			held.Skbinfo = set.Skbinfo
		}
		held.Entries = append(held.Entries, set.Entries...)
	}
	return out, nil
}
