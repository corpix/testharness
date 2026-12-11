package net

import (
	"strconv"
	"strings"
	"syscall"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// FirewallSpec represents a structured firewall state.
type FirewallSpec struct {
	Rules  []*FirewallRuleSpec
	Family IPFamily
}

// FirewallRuleSpec represents a structured firewall rule.
type FirewallRuleSpec struct {
	Table         string
	Chain         string
	Action        FirewallAction
	Protocol      string
	Source        string
	Destination   string
	InInterface   string
	OutInterface  string
	Sport         string
	Dport         string
	Conntrack     FirewallConntrackStates
	Jump          string
	MatchSets     []FirewallIPSetMatch
	MapSet        FirewallIPSetMap
	Extra         []string
	TargetOptions []string
}

func (r *FirewallRuleSpec) IPSetNames() []string {
	var out []string
	for _, match := range r.MatchSets {
		out = append(out, match.Name)
	}
	if r.MapSet.Name != "" {
		out = append(out, r.MapSet.Name)
	}
	return out
}

type Firewall struct {
	ipv4            *FirewallIPTables
	ipv6            *FirewallIPTables
	teardownOnClose bool
}

type FirewallOption func(*Firewall)

func WithFirewallTeardownOnClose(v bool) FirewallOption {
	return func(f *Firewall) { f.teardownOnClose = v }
}

func (f *Firewall) TeardownOnClose() bool {
	return f.teardownOnClose
}

func FirewallChainName(name string) string {
	if FirewallChainNamePrefix == "" {
		return name
	}

	return FirewallChainNamePrefix + "-" + name
}

func (f *Firewall) ChainName(name string) string {
	return FirewallChainName(name)
}

func (f *Firewall) BaseChain(managed string) string {
	if FirewallChainNamePrefix == "" {
		return managed
	}
	return strings.TrimPrefix(managed, FirewallChainNamePrefix+"-")
}

func (f *Firewall) getClient(family IPFamily) (*FirewallIPTables, error) {
	switch family {
	case syscall.AF_INET:
		return f.ipv4, nil
	case syscall.AF_INET6:
		return f.ipv6, nil
	default:
		return nil, errors.Errorf("unsupported address family: %d", family)
	}
}

// FirewallChainRef identifies a managed chain hooked into a base chain.
type FirewallChainRef struct {
	Table     string
	BaseChain string
	Family    IPFamily
}

func (f *Firewall) EnsureChain(family IPFamily, table, baseChain string) error {
	if FirewallChainNamePrefix == "" {
		return nil
	}
	client, err := f.getClient(family)
	if err != nil {
		return err
	}
	managed := f.ChainName(baseChain)

	exists, err := client.ChainExists(table, managed)
	if err != nil {
		return errors.Wrapf(err, "failed to check %s table chain %s", table, managed)
	}
	if !exists {
		if err := client.NewChain(table, managed); err != nil {
			return errors.Wrapf(err, "failed to create %s table chain %s", table, managed)
		}
		exists, err = client.ChainExists(table, managed)
		if err != nil {
			return errors.Wrapf(err, "failed to verify %s table chain %s", table, managed)
		}
		if !exists {
			return errors.Errorf("%s table chain %s missing after create", table, managed)
		}
	}

	if err := client.InsertUnique(table, baseChain, 1, "-j", managed); err != nil {
		return errors.Wrapf(err, "failed to add %s table jump rule %s->%s", table, baseChain, managed)
	}
	hooked, err := client.Exists(table, baseChain, "-j", managed)
	if err != nil {
		return errors.Wrapf(err, "failed to verify %s table jump rule %s->%s", table, baseChain, managed)
	}
	if !hooked {
		return errors.Errorf("%s table jump rule %s->%s missing after insert", table, baseChain, managed)
	}
	return nil
}

func (f *Firewall) DeleteChain(family IPFamily, table, baseChain string) error {
	if FirewallChainNamePrefix == "" {
		return nil
	}
	client, err := f.getClient(family)
	if err != nil {
		return err
	}
	managed := f.ChainName(baseChain)

	if err := client.DeleteIfExists(table, baseChain, "-j", managed); err != nil {
		if e, ok := err.(*FirewallIPTablesError); !ok || !e.IsNotExist() {
			return errors.Wrapf(err, "failed to delete %s table jump rule %s->%s", table, baseChain, managed)
		}
	}
	if err := client.ClearAndDeleteChain(table, managed); err != nil {
		if e, ok := err.(*FirewallIPTablesError); !ok || !e.IsNotExist() {
			return errors.Wrapf(err, "failed to delete %s table chain %s", table, managed)
		}
	}
	return nil
}

func (f *Firewall) Teardown() error {
	if FirewallChainNamePrefix == "" {
		return nil
	}
	for _, family := range IPFamilies {
		for _, table := range FirewallTables {
			for _, baseChain := range FirewallTableChains[table] {
				if err := f.DeleteChain(family, table, baseChain); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (f *Firewall) ExportChains() ([]FirewallChainRef, error) {
	if FirewallChainNamePrefix == "" {
		return nil, nil
	}
	var refs []FirewallChainRef
	for client := range f.Clients() {
		if client == nil {
			continue
		}
		for _, table := range FirewallTables {
			for _, baseChain := range FirewallTableChains[table] {
				managed := f.ChainName(baseChain)
				exists, err := client.ChainExists(table, managed)
				if err != nil {
					return nil, errors.Wrapf(err, "failed to check %s table chain %s", table, managed)
				}
				if !exists {
					continue
				}
				refs = append(refs, FirewallChainRef{
					Table:     table,
					BaseChain: baseChain,
					Family:    client.Family(),
				})
			}
		}
	}
	return refs, nil
}

func (f *Firewall) Clients() func(yield func(client *FirewallIPTables) bool) {
	return func(yield func(client *FirewallIPTables) bool) {
		for _, client := range []*FirewallIPTables{f.ipv4, f.ipv6} {
			if !yield(client) {
				return
			}
		}
	}
}

func (f *Firewall) Export(actions ...FirewallAction) ([]*FirewallSpec, error) {
	var specs []*FirewallSpec
	for client := range f.Clients() {
		clientSpec := FirewallSpec{
			Family: client.Family(),
		}
		for _, table := range FirewallTables {
			for _, chain := range FirewallTableChains[table] {
				chainName := f.ChainName(chain)
				rawRules, err := client.List(table, chainName)
				if err != nil {
					if e, ok := err.(*FirewallIPTablesError); !ok || !e.IsNotExist() {
						return nil, errors.Wrapf(
							err, "failed to list table %q chain %q rules",
							table, chainName,
						)
					}

					continue
				}
				ruleSpecs, err := client.DecodeRules(rawRules)
				if err != nil {
					return nil, errors.Wrapf(
						err, "failed to parse table %q chain %q rules",
						table, chainName,
					)
				}
				for _, ruleSpec := range ruleSpecs {
					ruleSpec.Chain = chainName
					ruleSpec.Table = table

					found := len(actions) == 0
					for _, action := range actions {
						if ruleSpec.Action == action {
							found = true
							break
						}
					}
					if found {
						clientSpec.Rules = append(clientSpec.Rules, ruleSpec)
					}
				}
			}
		}

		if len(clientSpec.Rules) > 0 {
			specs = append(specs, &clientSpec)
		}
	}

	return specs, nil
}

func (f *Firewall) Apply(specs ...*FirewallSpec) error {
	for client := range f.Clients() {
		for _, clientSpec := range specs {
			if client.Family() != clientSpec.Family {
				continue
			}

			err := client.Apply(clientSpec.Rules)
			if err != nil {
				return errors.Wrapf(
					err, "failed to apply rules for client family %q",
					clientSpec.Family.String(),
				)
			}
		}
	}

	return nil
}

func (f *Firewall) OpenPort(port int, protocol Protocol, family IPFamily, dev string) error {
	client, err := f.getClient(family)
	if err != nil {
		return err
	}

	rulespec := []string{
		"-i", dev,
		"-p", protocol.String(),
		"--dport", strconv.Itoa(port),
		"-j", "ACCEPT",
	}

	chain := f.ChainName(FirewallChainNameInput)
	err = client.AppendUnique(FirewallTableNameFilter, chain, rulespec...)
	return errors.Wrapf(err, "failed to add firewall rule for %s port %d", protocol, port)
}

func (f *Firewall) ClosePort(port int, protocol Protocol, family IPFamily, dev string) error {
	client, err := f.getClient(family)
	if err != nil {
		return err
	}

	rulespec := []string{
		"-i", dev,
		"-p", protocol.String(),
		"--dport", strconv.Itoa(port),
		"-j", "ACCEPT",
	}

	chain := f.ChainName(FirewallChainNameInput)
	err = client.Delete(FirewallTableNameFilter, chain, rulespec...)
	return errors.Wrapf(err, "failed to delete firewall rule for %s port %d", protocol, port)
}

func (f *Firewall) HasPortOpen(port int, protocol Protocol, family IPFamily, dev string) (bool, error) {
	client, err := f.getClient(family)
	if err != nil {
		return false, err
	}

	rulespec := []string{
		"-i", dev,
		"-p", protocol.String(),
		"--dport", strconv.Itoa(port),
		"-j", "ACCEPT",
	}

	chain := f.ChainName(FirewallChainNameInput)
	exists, err := client.Exists(FirewallTableNameFilter, chain, rulespec...)
	if err != nil {
		return false, errors.Wrapf(err, "failed to check firewall rule for %s port %d", protocol, port)
	}
	return exists, nil
}

func (f *Firewall) EnableForwarding(ingres, egres string, family IPFamily) error {
	client, err := f.getClient(family)
	if err != nil {
		return err
	}

	rulespec := []string{
		"-i", ingres,
		"-o", egres,
		"-j", "ACCEPT",
	}

	chain := f.ChainName(FirewallChainNameForward)
	err = client.AppendUnique(FirewallTableNameFilter, chain, rulespec...)
	return errors.Wrapf(err, "failed to apply forwarding rule %s->%s", ingres, egres)
}

func (f *Firewall) DisableForwarding(ingres, egres string, family IPFamily) error {
	client, err := f.getClient(family)
	if err != nil {
		return err
	}

	rulespec := []string{
		"-i", ingres,
		"-o", egres,
		"-j", "ACCEPT",
	}

	chain := f.ChainName(FirewallChainNameForward)
	err = client.Delete(FirewallTableNameFilter, chain, rulespec...)
	return errors.Wrapf(err, "failed to delete forwarding rule %s->%s", ingres, egres)
}

func (f *Firewall) HasForwardingEnabled(ingres, egres string, family IPFamily) (bool, error) {
	client, err := f.getClient(family)
	if err != nil {
		return false, err
	}

	rulespec := []string{
		"-i", ingres,
		"-o", egres,
		"-j", "ACCEPT",
	}

	chain := f.ChainName(FirewallChainNameForward)
	exists, err := client.Exists(FirewallTableNameFilter, chain, rulespec...)
	if err != nil {
		return false, errors.Wrapf(err, "failed to check forwarding rule %s->%s", ingres, egres)
	}
	return exists, nil
}

func (f *Firewall) EnableMasquerade(egres string, family IPFamily) error {
	client, err := f.getClient(family)
	if err != nil {
		return err
	}

	rulespec := []string{
		"-o", egres,
		"-j", "MASQUERADE",
	}

	chain := f.ChainName(FirewallChainNamePostrouting)
	err = client.AppendUnique(FirewallTableNameNat, chain, rulespec...)
	return errors.Wrapf(err, "failed to apply masquerade rule for %s", egres)
}

func (f *Firewall) DisableMasquerade(egres string, family IPFamily) error {
	client, err := f.getClient(family)
	if err != nil {
		return err
	}

	rulespec := []string{
		"-o", egres,
		"-j", "MASQUERADE",
	}

	chain := f.ChainName(FirewallChainNamePostrouting)
	err = client.Delete(FirewallTableNameNat, chain, rulespec...)
	return errors.Wrapf(err, "failed to delete masquerade rule for %s", egres)
}

func (f *Firewall) HasMasqueradeEnabled(egres string, family IPFamily) (bool, error) {
	client, err := f.getClient(family)
	if err != nil {
		return false, err
	}

	rulespec := []string{
		"-o", egres,
		"-j", "MASQUERADE",
	}

	chain := f.ChainName(FirewallChainNamePostrouting)
	exists, err := client.Exists(FirewallTableNameNat, chain, rulespec...)
	if err != nil {
		return false, errors.Wrapf(err, "failed to check masquerade rule for %s", egres)
	}
	return exists, nil
}

func NewFirewall(opts ...FirewallOption) (*Firewall, error) {
	ipv4, err := NewFirewallIPTables(FirewallIPTablesIPFamily(IPv4Family))
	if err != nil {
		return nil, errors.Wrap(err, "failed to create ipv4 iptables client")
	}

	ipv6, err := NewFirewallIPTables(FirewallIPTablesIPFamily(IPv6Family))
	if err != nil {
		return nil, errors.Wrap(err, "failed to create ipv6 iptables client")
	}

	f := &Firewall{
		ipv4: ipv4,
		ipv6: ipv6,
	}
	for _, opt := range opts {
		opt(f)
	}

	return f, nil
}

func FormatFirewallMark(mark, mask uint32) string {
	return "0x" + strconv.FormatUint(uint64(mark), 16) + "/0x" + strconv.FormatUint(uint64(mask), 16)
}
