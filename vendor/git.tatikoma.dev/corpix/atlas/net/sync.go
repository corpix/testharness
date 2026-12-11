package net

type Unlocker interface {
	Unlock() error
}

type nopUnlocker struct{}

func (nopUnlocker) Unlock() error { return nil }
