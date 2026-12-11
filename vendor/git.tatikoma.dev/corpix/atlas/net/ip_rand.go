package net

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net/netip"
)

func IPRandomFromString(p string) (Address, error) {
	prefix, err := ParsePrefix(p)
	if err != nil {
		return Address{}, fmt.Errorf("invalid prefix format: %v", err)
	}
	return IPRandom(prefix)
}

func IPRandom(prefix IPPrefix) (Address, error) {
	if prefix.Addr().Is4() {
		return IPv4Random(prefix)
	}

	return IPv6Random(prefix)
}

func IPv4RandomFromString(p string) (Address, error) {
	prefix, err := ParsePrefix(p)
	if err != nil {
		return Address{}, fmt.Errorf("invalid prefix format: %v", err)
	}
	if !prefix.Addr().Is4() {
		return Address{}, fmt.Errorf("expected ipv4 prefix, got IPv6")
	}
	return IPv4Random(prefix)
}

func IPv6RandomFromString(p string) (Address, error) {
	prefix, err := ParsePrefix(p)
	if err != nil {
		return Address{}, fmt.Errorf("invalid prefix format: %v", err)
	}
	if prefix.Addr().Is4() {
		return Address{}, fmt.Errorf("expected ipv6 prefix, got IPv4")
	}
	return IPv6Random(prefix)
}

func IPv4Random(prefix IPPrefix) (Address, error) {
	ones := prefix.Bits()
	bits := 32
	networkAddr := prefix.Addr()
	var maxHost uint32
	if ones >= 31 {
		maxHost = 1 << (bits - ones)
	} else {
		maxHost = (1 << (bits - ones)) - 2
	}

	ipBytes := networkAddr.As4()
	ipInt := uint32(ipBytes[0])<<24 |
		uint32(ipBytes[1])<<16 |
		uint32(ipBytes[2])<<8 |
		uint32(ipBytes[3])
	mask := uint32(0xffffffff) << (bits - ones)
	networkInt := ipInt & mask
	var hostPart uint32
	if maxHost > 0 {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(maxHost)))
		if err != nil {
			return Address{}, err
		}
		hostPart = uint32(n.Uint64())
		if ones < 31 {
			hostPart++
		}
	}
	resultInt := networkInt | hostPart
	return AddressFrom4([4]byte{
		byte(resultInt >> 24),
		byte(resultInt >> 16),
		byte(resultInt >> 8),
		byte(resultInt),
	}), nil
}

func IPv6Random(prefix netip.Prefix) (Address, error) {
	ones := prefix.Bits()
	bits := 128
	networkAddr := prefix.Addr()

	ipBytes := networkAddr.As16()
	result := ipBytes

	fullRandomBytes := (bits - ones) / 8
	partialBits := ones % 8

	randomBytes := make([]byte, fullRandomBytes)
	_, err := rand.Read(randomBytes)
	if err != nil {
		return Address{}, err
	}

	for i := range fullRandomBytes {
		result[16-fullRandomBytes+i] = randomBytes[i]
	}

	if partialBits > 0 {
		boundaryBytePos := 16 - fullRandomBytes - 1
		mask := byte(0xFF >> partialBits)
		networkPart := result[boundaryBytePos] & ^mask
		randomByte := make([]byte, 1)
		_, err := rand.Read(randomByte)
		if err != nil {
			return Address{}, err
		}
		hostPart := randomByte[0] & mask
		result[boundaryBytePos] = networkPart | hostPart
	}

	return AddressFrom16(result), nil
}
