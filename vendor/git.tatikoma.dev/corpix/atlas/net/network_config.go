package net

type NetworkConfig struct {
	LocalAddress Address
	Namespace    string
	Interface    string
	Resolvers    []string
}
