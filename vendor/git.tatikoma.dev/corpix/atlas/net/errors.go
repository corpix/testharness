package net

import (
	"fmt"
)

var ErrInvalidIP = fmt.Errorf("invalid IP address")

type ErrLinkKindConflict struct {
	Name string
	Want string
	Got  string
}

func (e *ErrLinkKindConflict) Error() string {
	return fmt.Sprintf("link %q already exists as kind %q, wanted %q", e.Name, e.Got, e.Want)
}

func (e *ErrLinkKindConflict) Is(target error) bool {
	_, ok := target.(*ErrLinkKindConflict)
	return ok
}
