package net

import (
	"golang.org/x/sys/unix"
)

type Protocol uint8

const (
	ProtocolTCP Protocol = unix.IPPROTO_TCP
	ProtocolUDP Protocol = unix.IPPROTO_UDP
)

// todo: register custom protocols

func (p Protocol) String() string {
	switch p {
	case ProtocolTCP:
		return "TCP"
	case ProtocolUDP:
		return "UDP"
	default:
		return ""
	}
}
