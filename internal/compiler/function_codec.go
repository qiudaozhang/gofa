package compiler

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"
)

// The namespace versions this format. Keys are raw SHA-256 digests.
// Each record contains a body, result type, wrap bit and two counted lists.
func encodeSnapshot(entries map[string]*functionCacheEntry) []byte {
	if len(entries) == 0 || len(entries) > functionCacheLimit {
		return nil
	}
	size := 0
	for key, e := range entries {
		if len(key) != sha256.Size || e == nil || e.Generated == "" || len(e.Generated) > maxFunctionFile {
			return nil
		}
		size += sha256.Size + len(e.Generated) + len(e.Result) + 8
		if size > maxFunctionFile {
			size = maxFunctionFile
		}
	}
	buf := make([]byte, 0, size)
	add := func(s string) {
		buf = binary.AppendUvarint(buf, uint64(len(s)))
		buf = append(buf, s...)
	}
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		e := entries[key]
		buf = append(buf, key...)
		add(e.Generated)
		add(e.Result)
		if e.Wrap {
			buf = append(buf, 1)
		} else {
			buf = append(buf, 0)
		}
		buf = binary.AppendUvarint(buf, uint64(len(e.Imports)))
		if len(e.Imports) > 0 {
			for _, path := range slices.Sorted(maps.Keys(e.Imports)) {
				add(path)
				add(e.Imports[path])
			}
		}
		buf = binary.AppendUvarint(buf, uint64(len(e.Helpers)))
		if len(e.Helpers) > 0 {
			for _, name := range slices.Sorted(maps.Keys(e.Helpers)) {
				add(name)
			}
		}
		if len(buf) > maxFunctionFile-sha256.Size {
			return nil
		}
	}
	return buf
}

type snapshotReader []byte

func (r *snapshotReader) count() (int, bool) {
	n, k := binary.Uvarint(*r)
	if k <= 0 || n > uint64(len(*r)-k) {
		return 0, false
	}
	*r = (*r)[k:]
	return int(n), true
}

func (r *snapshotReader) str() (string, bool) {
	n, ok := r.count()
	if !ok {
		return "", false
	}
	s := string((*r)[:n])
	*r = (*r)[n:]
	return s, true
}

func decodeSnapshot(r snapshotReader) map[string]*functionCacheEntry {
	if len(r) == 0 || len(r) > maxFunctionFile-sha256.Size {
		return nil
	}
	entries := make(map[string]*functionCacheEntry, min(len(r)/512, functionCacheLimit))
	for len(r) > 0 {
		if len(r) < sha256.Size || len(entries) >= functionCacheLimit {
			return nil
		}
		key := string(r[:sha256.Size])
		r = r[sha256.Size:]
		if entries[key] != nil {
			return nil
		}
		body, ok := r.str()
		if !ok || body == "" {
			return nil
		}
		result, ok := r.str()
		if !ok || len(r) == 0 || r[0] > 1 {
			return nil
		}
		e := &functionCacheEntry{Generated: body, Result: result, Wrap: r[0] == 1}
		r = r[1:]
		n, ok := r.count()
		if !ok {
			return nil
		}
		if n > 0 {
			e.Imports = make(map[string]string)
		}
		for range n {
			path, ok := r.str()
			if !ok || path == "" || e.Imports[path] != "" {
				return nil
			}
			alias, ok := r.str()
			if !ok || alias == "" {
				return nil
			}
			e.Imports[path] = alias
		}
		n, ok = r.count()
		if !ok {
			return nil
		}
		if n > 0 {
			e.Helpers = make(map[string]bool)
		}
		for range n {
			name, ok := r.str()
			if !ok || name == "" || e.Helpers[name] {
				return nil
			}
			e.Helpers[name] = true
		}
		entries[key] = e
	}
	return entries
}
