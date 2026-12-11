package net

import (
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
)

func (r *FirewallRuleSpec) appendUnencoded(tokens ...string) {
	if r.Jump != "" {
		r.TargetOptions = append(r.TargetOptions, tokens...)
		return
	}
	r.Extra = append(r.Extra, tokens...)
}

func firewallIPTablesRulePop(rawRule []string, i int) (string, int) {
	next := i + 1
	if next < len(rawRule) {
		return rawRule[next], next
	}
	return "", i
}

// DecodeRule decodes a string slice rule into a structured FirewallRuleSpec.
func (ipt *FirewallIPTables) DecodeRule(rawRule []string) (*FirewallRuleSpec, error) {
	var (
		ruleSpec      = &FirewallRuleSpec{}
		protocolMatch string
	)
	for i := 0; i < len(rawRule); i++ {
		switch rawRule[i] {
		case "-I", "--insert":
			ruleSpec.Action = FirewallActionInsert
			ruleSpec.Chain, i = firewallIPTablesRulePop(rawRule, i)
			// todo: support rulenum
		case "-A", "--append":
			ruleSpec.Action = FirewallActionAppend
			ruleSpec.Chain, i = firewallIPTablesRulePop(rawRule, i)
		case "-P", "--policy":
			ruleSpec.Action = FirewallActionPolicy
			ruleSpec.Chain, i = firewallIPTablesRulePop(rawRule, i)
			ruleSpec.Jump, i = firewallIPTablesRulePop(rawRule, i)
		case "-N", "--new-chain":
			ruleSpec.Action = FirewallActionNewChain
			ruleSpec.Chain, i = firewallIPTablesRulePop(rawRule, i)

		case "-p", "--protocol":
			ruleSpec.Protocol, i = firewallIPTablesRulePop(rawRule, i)
		case "--sport", "--source-port":
			ruleSpec.Sport, i = firewallIPTablesRulePop(rawRule, i)
		case "--dport", "--destination-port":
			ruleSpec.Dport, i = firewallIPTablesRulePop(rawRule, i)
		case "--ctstate":
			var states string
			states, i = firewallIPTablesRulePop(rawRule, i)
			ruleSpec.Conntrack = DecodeFirewallConntrackStates(states)
		case "-m", "--match":
			var match string
			match, i = firewallIPTablesRulePop(rawRule, i)
			if match == FirewallMatchSet && i+3 < len(rawRule) && rawRule[i+1] == "--match-set" {
				ruleSpec.MatchSets = append(ruleSpec.MatchSets, FirewallIPSetMatch{
					Name:      rawRule[i+2],
					Dimension: FirewallIPSetDimension(rawRule[i+3]),
				})
				i += 3
				continue
			}
			switch match {
			case "tcp", "udp":
				protocolMatch = match
			case FirewallMatchConntrack:
				// EncodeRule adds the conntrack match back, keeping it here would add it twice
			default:
				ruleSpec.Extra = append(ruleSpec.Extra, "-m", match)
			}
		case "-s", "--source":
			ruleSpec.Source, i = firewallIPTablesRulePop(rawRule, i)
		case "-d", "--destination":
			ruleSpec.Destination, i = firewallIPTablesRulePop(rawRule, i)
		case "-i", "--in-interface":
			ruleSpec.InInterface, i = firewallIPTablesRulePop(rawRule, i)
		case "-o", "--out-interface":
			ruleSpec.OutInterface, i = firewallIPTablesRulePop(rawRule, i)
		case "-j", "--jump":
			ruleSpec.Jump, i = firewallIPTablesRulePop(rawRule, i)
		case "--map-set":
			if ruleSpec.Jump == FirewallJumpSet && i+2 < len(rawRule) {
				ruleSpec.MapSet = FirewallIPSetMap{
					Name:      rawRule[i+1],
					Dimension: FirewallIPSetDimension(rawRule[i+2]),
				}
				i += 2
				continue
			}
			ruleSpec.appendUnencoded(rawRule[i])
		case "--map-mark":
			if ruleSpec.MapSet.Name != "" {
				ruleSpec.MapSet.Mark = true
				continue
			}
			ruleSpec.appendUnencoded(rawRule[i])
		case "-c", "--set-counters":
			_, i = firewallIPTablesRulePop(rawRule, i)
			_, i = firewallIPTablesRulePop(rawRule, i)
		default:
			ruleSpec.appendUnencoded(rawRule[i])
		}
	}
	if protocolMatch != "" && ruleSpec.Sport == "" && ruleSpec.Dport == "" {
		ruleSpec.Extra = append([]string{"-m", protocolMatch}, ruleSpec.Extra...)
	}
	return ruleSpec, nil
}

// DecodeRules decodes raw rules into structured FirewallRuleSpec objects.
func (ipt *FirewallIPTables) DecodeRules(rawRules []string) ([]*FirewallRuleSpec, error) {
	var decodedRules []*FirewallRuleSpec
	for _, line := range rawRules {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, errors.Errorf("malformed rule: %s", line)
		}
		decoded, err := ipt.DecodeRule(fields)
		if err != nil {
			return nil, err
		}

		decodedRules = append(decodedRules, decoded)
	}
	return decodedRules, nil
}

// EncodeRule encodes a structured FirewallRuleSpec into a slice of arguments for iptables.
func (ipt *FirewallIPTables) EncodeRule(r *FirewallRuleSpec) []string {
	var spec []string
	if r.Source != "" {
		spec = append(spec, "-s", r.Source)
	}
	if r.Destination != "" {
		spec = append(spec, "-d", r.Destination)
	}
	if r.InInterface != "" {
		spec = append(spec, "-i", r.InInterface)
	}
	if r.OutInterface != "" {
		spec = append(spec, "-o", r.OutInterface)
	}
	if r.Protocol != "" {
		spec = append(spec, "-p", r.Protocol)
	}
	if (r.Protocol == "tcp" || r.Protocol == "udp") && (r.Sport != "" || r.Dport != "") {
		spec = append(spec, "-m", r.Protocol)
	}
	if r.Sport != "" {
		spec = append(spec, "--sport", r.Sport)
	}
	if r.Dport != "" {
		spec = append(spec, "--dport", r.Dport)
	}
	if len(r.Conntrack) > 0 {
		spec = append(spec, "-m", FirewallMatchConntrack, "--ctstate", r.Conntrack.String())
	}
	for _, match := range r.MatchSets {
		spec = append(spec, "-m", FirewallMatchSet, "--match-set", match.Name, string(match.Dimension))
	}
	spec = append(spec, r.Extra...)
	if r.Jump != "" {
		spec = append(spec, "-j", r.Jump)
		if r.MapSet.Name != "" {
			spec = append(spec, "--map-set", r.MapSet.Name, string(r.MapSet.Dimension))
			if r.MapSet.Mark {
				spec = append(spec, "--map-mark")
			}
		}
		spec = append(spec, r.TargetOptions...)
	}
	return spec
}

// ApplyRules applies structured rules to iptables.
func (ipt *FirewallIPTables) Apply(rules []*FirewallRuleSpec) error {
	for _, rule := range rules {
		spec := ipt.EncodeRule(rule)
		switch rule.Action {
		case "", FirewallActionInsert:
			if err := ipt.InsertUnique(rule.Table, rule.Chain, 1, spec...); err != nil {
				return errors.Errorf("failed to insert rule: %w", err)
			}
		case FirewallActionAppend:
			if err := ipt.AppendUnique(rule.Table, rule.Chain, spec...); err != nil {
				return errors.Errorf("failed to insert rule: %w", err)
			}
		case FirewallActionDelete:
			if err := ipt.DeleteIfExists(rule.Table, rule.Chain, spec...); err != nil {
				return errors.Errorf("failed to insert rule: %w", err)
			}
		case FirewallActionNewChain:
			switch {
			case rule.Protocol == "":
			case rule.Source == "":
			case rule.Destination == "":
			case rule.Jump == "":
			case len(rule.Extra) == 0:
			default:
				continue
			}

			exists, err := ipt.ChainExists(rule.Table, rule.Chain)
			if err != nil {
				return errors.Errorf("failed to check for chain '%s': %w", rule.Chain, err)
			}
			if !exists {
				if err := ipt.NewChain(rule.Table, rule.Chain); err != nil {
					return errors.Errorf("failed to create chain '%s': %w", rule.Chain, err)
				}
			}
		case FirewallActionPolicy:
			if rule.Jump == "" {
				continue
			}
			if err := ipt.ChangePolicy(rule.Table, rule.Chain, rule.Jump); err != nil {
				return errors.Errorf("failed to set policy for chain '%s': %w", rule.Chain, err)
			}
		default:
			return errors.Errorf("unsupported action %q", rule.Action)
		}
	}

	return nil
}
