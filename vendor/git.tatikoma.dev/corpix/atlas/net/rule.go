package net

import (
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"git.tatikoma.dev/corpix/atlas/errors"
)

type (
	Rule       = netlink.Rule
	RuleOption func(*Rule)
	RuleAction uint8
)

const (
	RuleActionLookup      = RuleAction(unix.RTN_UNICAST)
	RuleActionUnreachable = RuleAction(unix.RTN_UNREACHABLE)
)

func RuleOptPriority(priority int) RuleOption {
	return func(r *Rule) {
		r.Priority = priority
	}
}

func RuleOptTable(table int) RuleOption {
	return func(r *Rule) {
		r.Table = table
	}
}

func RuleOptSuppressPrefixlen(length int) RuleOption {
	return func(r *Rule) {
		r.SuppressPrefixlen = length
	}
}

func RuleOptMark(mark uint32) RuleOption {
	return func(r *Rule) {
		r.Mark = mark
	}
}

func RuleOptMask(mask uint32) RuleOption {
	return func(r *Rule) {
		r.Mask = &mask
	}
}

func RuleOptDst(ipnet *IPNet) RuleOption {
	return func(r *Rule) {
		r.Dst = ipnet
	}
}

func RuleOptAction(action RuleAction) RuleOption {
	return func(r *Rule) {
		r.Type = uint8(action)
	}
}

// netlink does not decode the rule action on list, so the table discriminates it.
func RuleActionOf(rule *Rule) RuleAction {
	if rule.Table == unix.RT_TABLE_UNSPEC {
		return RuleActionUnreachable
	}
	return RuleActionLookup
}

func NewRule(family IPFamily, opts ...RuleOption) *Rule {
	rule := netlink.NewRule()
	rule.Family = int(family)
	for _, opt := range opts {
		opt(rule)
	}
	return rule
}

func AddRule(rule *Rule) error {
	if err := netlink.RuleAdd(rule); err != nil {
		return errors.Wrap(err, "failed to add rule")
	}
	return nil
}

func DelRule(rule *Rule) error {
	if err := netlink.RuleDel(rule); err != nil {
		return errors.Wrap(err, "failed to del rule")
	}
	return nil
}

func GetRules(family IPFamily) ([]Rule, error) {
	rules, err := netlink.RuleList(int(family))
	if err != nil {
		return nil, errors.Wrap(err, "failed to list rules")
	}
	return rules, nil
}
