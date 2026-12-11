package net

type FwmarkField struct {
	Name  string
	Mask  uint32
	Shift uint32
}

func (f FwmarkField) Max() uint32 {
	return f.Mask >> f.Shift
}

func (f FwmarkField) Mark(value uint32) uint32 {
	return (value << f.Shift) & f.Mask
}

func (f FwmarkField) Value(mark uint32) uint32 {
	return (mark & f.Mask) >> f.Shift
}

func (f FwmarkField) Holds(value uint32) bool {
	return value <= f.Max()
}

const (
	// FwmarkRoutingMask is the mark bits used by routing rules. fixme: the layout is shared by master and agent, see readme.md
	FwmarkRoutingMask  = 0x001fffff
	FwmarkRoutingShift = 0
	FwmarkShapingMask  = 0xffe00000
	FwmarkShapingShift = 21
)

var Fwmarks = []FwmarkField{
	{Name: "routing", Mask: FwmarkRoutingMask, Shift: FwmarkRoutingShift},
	{Name: "shaping", Mask: FwmarkShapingMask, Shift: FwmarkShapingShift},
}
