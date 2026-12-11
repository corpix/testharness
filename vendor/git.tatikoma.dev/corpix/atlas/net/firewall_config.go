package net

import "strings"

type (
	FirewallAction          string
	FirewallConntrackState  string
	FirewallConntrackStates []FirewallConntrackState
)

const (
	FirewallTableNameMangle = "mangle"
	FirewallTableNameFilter = "filter"
	FirewallTableNameNat    = "nat"

	FirewallChainNamePrerouting  = "PREROUTING"
	FirewallChainNameInput       = "INPUT"
	FirewallChainNameForward     = "FORWARD"
	FirewallChainNameOutput      = "OUTPUT"
	FirewallChainNamePostrouting = "POSTROUTING"

	FirewallActionAppend   FirewallAction = "APPEND"
	FirewallActionInsert   FirewallAction = "INSERT"
	FirewallActionDelete   FirewallAction = "DELETE"
	FirewallActionPolicy   FirewallAction = "POLICY"
	FirewallActionNewChain FirewallAction = "NEW-CHAIN"

	FirewallJumpAccept     = "ACCEPT"
	FirewallJumpReject     = "REJECT"
	FirewallJumpDrop       = "DROP"
	FirewallJumpMasquerade = "MASQUERADE"
	FirewallJumpSet        = "SET"

	FirewallMatchConntrack = "conntrack"
	FirewallMatchSet       = "set"

	FirewallConntrackStateInvalid     FirewallConntrackState = "INVALID"
	FirewallConntrackStateNew         FirewallConntrackState = "NEW"
	FirewallConntrackStateRelated     FirewallConntrackState = "RELATED"
	FirewallConntrackStateEstablished FirewallConntrackState = "ESTABLISHED"
	FirewallConntrackStateUntracked   FirewallConntrackState = "UNTRACKED"
)

var firewallConntrackStateOrder = []FirewallConntrackState{
	FirewallConntrackStateInvalid,
	FirewallConntrackStateNew,
	FirewallConntrackStateRelated,
	FirewallConntrackStateEstablished,
	FirewallConntrackStateUntracked,
}

var (
	// fixme: should have this per instance
	FirewallChainNamePrefix string

	FirewallTables = []string{
		FirewallTableNameFilter,
		FirewallTableNameNat,
		FirewallTableNameMangle,
	}
	FirewallChains = []string{
		FirewallChainNamePrerouting,
		FirewallChainNameInput,
		FirewallChainNameForward,
		FirewallChainNameOutput,
		FirewallChainNamePostrouting,
	}
	FirewallTableChains = map[string][]string{
		FirewallTableNameMangle: {
			FirewallChainNamePrerouting,
			FirewallChainNameInput,
			FirewallChainNameForward,
			FirewallChainNameOutput,
			FirewallChainNamePostrouting,
		},
		FirewallTableNameFilter: {
			FirewallChainNameInput,
			FirewallChainNameForward,
			FirewallChainNameOutput,
		},
		FirewallTableNameNat: {
			FirewallChainNamePrerouting,
			FirewallChainNameInput,
			FirewallChainNameOutput,
			FirewallChainNamePostrouting,
		},
	}
)

func (s FirewallConntrackStates) Canonical() FirewallConntrackStates {
	if len(s) == 0 {
		return nil
	}
	seen := make(map[FirewallConntrackState]bool, len(s))
	for _, v := range s {
		seen[v] = true
	}
	out := make(FirewallConntrackStates, 0, len(seen))
	for _, v := range firewallConntrackStateOrder {
		if seen[v] {
			out = append(out, v)
		}
	}
	return out
}

func (s FirewallConntrackStates) String() string {
	canonical := s.Canonical()
	parts := make([]string, len(canonical))
	for n, v := range canonical {
		parts[n] = string(v)
	}
	return strings.Join(parts, ",")
}

func DecodeFirewallConntrackStates(s string) FirewallConntrackStates {
	if s == "" {
		return nil
	}
	fields := strings.Split(s, ",")
	states := make(FirewallConntrackStates, 0, len(fields))
	for _, f := range fields {
		states = append(states, FirewallConntrackState(strings.TrimSpace(f)))
	}
	return states.Canonical()
}
