package net

import (
	"bytes"
	"slices"
)

// prefixBound is an address as a sortable key, a family byte followed by the address bytes
type prefixBound [1 + IPv6Len]byte

func (b prefixBound) compare(other prefixBound) int {
	return bytes.Compare(b[:], other[:])
}

// next returns the address after b, false when b is the last address of its family
func (b prefixBound) next() (prefixBound, bool) {
	for n := len(b) - 1; n >= 1; n-- {
		b[n]++
		if b[n] != 0 {
			return b, true
		}
	}
	return b, false
}

type prefixRange struct {
	lo prefixBound
	hi prefixBound
}

// PrefixSet finds whether a prefix overlaps any prefix of the set with one binary search
type PrefixSet struct {
	ranges []prefixRange
}

// Len returns the number of separate address ranges in the set
func (s *PrefixSet) Len() int {
	return len(s.ranges)
}

// Empty reports whether the set has no prefixes
func (s *PrefixSet) Empty() bool {
	return s.Len() == 0
}

// Overlaps reports whether prefix shares any address with the set
func (s *PrefixSet) Overlaps(prefix IPPrefix) bool {
	if len(s.ranges) == 0 || !prefix.IsValid() {
		return false
	}
	lo, hi := prefixBounds(prefix)
	n, j := 0, len(s.ranges)
	for n < j {
		mid := int(uint(n+j) >> 1)
		if s.ranges[mid].lo.compare(hi) <= 0 {
			n = mid + 1
		} else {
			j = mid
		}
	}
	if n == 0 {
		return false
	}
	return s.ranges[n-1].hi.compare(lo) >= 0
}

// OverlapsAny returns the first prefix that overlaps the set
func (s *PrefixSet) OverlapsAny(prefixes []IPPrefix) (IPPrefix, bool) {
	for _, prefix := range prefixes {
		if s.Overlaps(prefix) {
			return prefix, true
		}
	}
	var empty IPPrefix
	return empty, false
}

// NewPrefixSet merges the prefixes into separate address ranges, skipping invalid ones
func NewPrefixSet(prefixes []IPPrefix) *PrefixSet {
	ranges := make([]prefixRange, 0, len(prefixes))
	for _, prefix := range prefixes {
		if !prefix.IsValid() {
			continue
		}
		lo, hi := prefixBounds(prefix)
		ranges = append(ranges, prefixRange{lo: lo, hi: hi})
	}
	slices.SortFunc(ranges, func(a, b prefixRange) int {
		if c := a.lo.compare(b.lo); c != 0 {
			return c
		}
		return b.hi.compare(a.hi)
	})
	// ranges that touch are merged too, which keeps the set small
	merged := ranges[:0]
	for _, r := range ranges {
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			next, ok := last.hi.next()
			if last.hi[0] == r.lo[0] && (!ok || r.lo.compare(next) <= 0) {
				if r.hi.compare(last.hi) > 0 {
					last.hi = r.hi
				}
				continue
			}
		}
		merged = append(merged, r)
	}
	// free the unused capacity left after merging
	if len(merged)*2 <= cap(merged) {
		merged = slices.Clone(merged)
	}
	return &PrefixSet{ranges: merged}
}

func prefixBounds(prefix IPPrefix) (prefixBound, prefixBound) {
	masked := prefix.Masked()
	var lo prefixBound
	if masked.Addr().Is4() {
		addr := masked.Addr().As4()
		copy(lo[1:], addr[:])
	} else {
		lo[0] = 1
		addr := masked.Addr().As16()
		copy(lo[1:], addr[:])
	}
	hi := lo
	full := masked.Bits() / 8
	if rem := masked.Bits() % 8; rem != 0 {
		hi[1+full] |= 0xff >> rem
		full++
	}
	tail := hi[1+full:]
	for n := range tail {
		tail[n] = 0xff
	}
	return lo, hi
}
