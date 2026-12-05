package sharedpaths

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"strconv"
)

type indexEntry struct {
	path string
	mode uint32
}

// parseIndex deliberately supports only SHA1 DIRCv2, stage zero, ordinary
// entries, and the understood TREE cache extension. It runs BEFORE Git can
// follow any split-index reference. The checksum is integrity, not authority.
func parseIndex(raw []byte) ([]indexEntry, error) {
	if len(raw) < 32 || len(raw) > maxIndex || string(raw[:4]) != "DIRC" || binary.BigEndian.Uint32(raw[4:8]) != 2 {
		return nil, errUnavailable
	}
	sum := sha1.Sum(raw[:len(raw)-20])
	if !bytes.Equal(sum[:], raw[len(raw)-20:]) {
		return nil, errUnavailable
	}
	n := int(binary.BigEndian.Uint32(raw[8:12]))
	end := len(raw) - 20
	if n > (end-12)/64 {
		return nil, errUnavailable
	}
	out := make([]indexEntry, 0, n)
	pos := 12
	last := ""
	for i := 0; i < n; i++ {
		start := pos
		if end-pos < 63 {
			return nil, errUnavailable
		}
		flags := binary.BigEndian.Uint16(raw[pos+60 : pos+62])
		m := binary.BigEndian.Uint32(raw[pos+24 : pos+28])
		if flags&0xf000 != 0 || (m != 0100644 && m != 0100755 && m != 0120000 && m != 0160000) {
			return nil, errUnavailable
		}
		pos += 62
		j := bytes.IndexByte(raw[pos:end], 0)
		if j < 0 || j > maxPathBytes {
			return nil, errUnavailable
		}
		p := string(raw[pos : pos+j])
		plen := j
		if plen > 4095 {
			plen = 4095
		}
		if int(flags&0xfff) != plen || !validPath(p) || i > 0 && p <= last || attributePath(p) {
			return nil, errUnavailable
		}
		last = p
		out = append(out, indexEntry{p, m})
		pos += j + 1
		for (pos-start)%8 != 0 {
			if pos >= end || raw[pos] != 0 {
				return nil, errUnavailable
			}
			pos++
		}
	}
	seenTree := false
	for pos < end {
		if end-pos < 8 || string(raw[pos:pos+4]) != "TREE" || seenTree {
			return nil, errUnavailable
		}
		size := int(binary.BigEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if size > end-pos || !validCacheTree(raw[pos:pos+size]) {
			return nil, errUnavailable
		}
		seenTree = true
		pos += size
	}
	return out, nil
}

// TREE is a preorder tree: name NUL entry-count SP child-count LF [20-byte oid].
// Negative entry count is exactly -1 (invalid cache); child counts still bind.
func validCacheTree(raw []byte) bool {
	pos := 0
	remaining := 1
	first := true
	for remaining > 0 {
		if pos >= len(raw) {
			return false
		}
		j := bytes.IndexByte(raw[pos:], 0)
		if j < 0 {
			return false
		}
		name := string(raw[pos : pos+j])
		if first {
			if name != "" {
				return false
			}
			first = false
		} else if !validPath(name) || bytes.ContainsRune([]byte(name), '/') {
			return false
		}
		pos += j + 1
		j = bytes.IndexByte(raw[pos:], '\n')
		if j < 0 {
			return false
		}
		f := bytes.Split(raw[pos:pos+j], []byte{' '})
		if len(f) != 2 {
			return false
		}
		count := int64(-1)
		if string(f[0]) != "-1" {
			v, e := canonicalUint(f[0])
			if e != nil || v > maxIndex {
				return false
			}
			count = int64(v)
		}
		sub, e := canonicalUint(f[1])
		if e != nil || sub > maxIndex/4 {
			return false
		}
		remaining--
		remaining += int(sub)
		if remaining > len(raw)/4 {
			return false
		}
		pos += j + 1
		if count >= 0 {
			if len(raw)-pos < 20 {
				return false
			}
			pos += 20
		}
	}
	return pos == len(raw)
}
func indexMode(m uint32) string { return strconv.FormatUint(uint64(m), 8) }
