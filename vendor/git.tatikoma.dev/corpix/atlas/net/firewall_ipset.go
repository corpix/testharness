package net

type FirewallIPSetDimension string

const (
	FirewallIPSetDimensionSource       FirewallIPSetDimension = "src"
	FirewallIPSetDimensionDestination  FirewallIPSetDimension = "dst"
	FirewallIPSetDimensionSourceSource FirewallIPSetDimension = "src,src"
)

type FirewallIPSetMatch struct {
	Name      string
	Dimension FirewallIPSetDimension
}

type FirewallIPSetMap struct {
	Name      string
	Dimension FirewallIPSetDimension
	Mark      bool
}
