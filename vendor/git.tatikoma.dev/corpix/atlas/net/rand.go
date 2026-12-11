package net

import (
	"crypto/rand"
	"encoding/binary"
)

func RandomPort(start uint16) (uint16, error) {
	var n uint16
	for {
		buf := make([]byte, 2)
		_, err := rand.Read(buf)
		if err != nil {
			return 0, err
		}
		n = binary.BigEndian.Uint16(buf)
		if n > start {
			return n, nil
		}
	}
}
