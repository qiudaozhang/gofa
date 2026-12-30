package compiler

import (
	"bytes"
	"crypto/sha256"
	"reflect"
	"strings"
	"testing"
)

func TestSnapshotCodec(t *testing.T) {
	key := strings.Repeat("\x00", sha256.Size)
	entries := map[string]*functionCacheEntry{key: {Generated: "// 中文\n" + strings.Repeat("a", 256) + "\x00", Result: "int", Wrap: true, Imports: map[string]string{"net/http": "http", "fmt": "fmt"}, Helpers: map[string]bool{"option": true, "sum": true}}}
	encoded := encodeSnapshot(entries)
	if !reflect.DeepEqual(decodeSnapshot(encoded), entries) || !bytes.Equal(encodeSnapshot(entries), encoded) {
		t.Fatal("non-deterministic or lossy encoding")
	}
	for i := 0; i < len(encoded); i++ {
		if decodeSnapshot(encoded[:i]) != nil {
			t.Fatalf("accepted prefix %d", i)
		}
	}
	for _, bad := range [][]byte{append(bytes.Clone(encoded), encoded...), append(bytes.Clone(encoded), 0), append([]byte(key), bytes.Repeat([]byte{255}, 11)...), append([]byte(key), 1, 'x', 0, 2, 0, 0)} {
		if decodeSnapshot(bad) != nil {
			t.Fatal("accepted invalid record")
		}
	}
}

func BenchmarkSnapshotCodec(b *testing.B) {
	entries := make(map[string]*functionCacheEntry)
	for i := 0; i < 128; i++ {
		hash := sha256.Sum256([]byte{byte(i)})
		entries[string(hash[:])] = &functionCacheEntry{Generated: strings.Repeat("x", 600), Result: "int"}
	}
	data := encodeSnapshot(entries)
	b.Run("encode", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(data)))
		for i := 0; i < b.N; i++ {
			if len(encodeSnapshot(entries)) != len(data) {
				b.Fatal("size")
			}
		}
	})
	b.Run("decode", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(data)))
		for i := 0; i < b.N; i++ {
			if len(decodeSnapshot(data)) != 128 {
				b.Fatal("count")
			}
		}
	})
}
