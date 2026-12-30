package compiler

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"time"
)

const functionCacheLimit = 4096

type functionCacheEntry struct {
	Generated string
	Result    string
	Imports   map[string]string
	Helpers   map[string]bool
	Wrap      bool
	lastUsed  time.Time
}

func functionContextDigest(prog program, c *compiler, pathName, depsKey string) string {
	if depsKey == "" || c == nil || c.resolver == nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "gofa-function-cache-v1\x00%s\x00%s\x00%s\x00%s\x00", pathName, prog.name, prog.embeddedStdlib, depsKey)
	for _, d := range prog.declDigests {
		fmt.Fprintf(h, "decl\x00%s\x00", d)
	}
	for _, spec := range prog.imports {
		fmt.Fprintf(h, "import\x00%s\x00%s\x00%t\x00%t\x00%t\x00", spec.path, spec.alias, spec.local, spec.stdlib, spec.aliasPos.IsValid())
	}
	keys := make([]string, 0, len(prog.funcs))
	for _, f := range prog.funcs {
		var result Type
		if f.explicit {
			result = f.result
		} else if c.results != nil {
			result = c.results[f]
		}
		keys = append(keys, fmt.Sprintf("%s\x00%s\x00%t\x00%t", f.key(), result.String(), f.public, f.explicit))
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "fn\x00%s\x00", k)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (r *resolver) cachedFunction(key string) *functionCacheEntry {
	if r == nil || r.functionCache == nil {
		return nil
	}
	entry := r.functionCache[key]
	if entry != nil {
		entry.lastUsed = time.Now()
		r.functionCacheHits++
	}
	return entry
}

func (r *resolver) rememberFunction(key string, entry *functionCacheEntry) {
	if r == nil || !r.editor || key == "" || entry == nil {
		return
	}
	if r.functionCache == nil {
		r.functionCache = map[string]*functionCacheEntry{}
	}
	if len(r.functionCache) >= functionCacheLimit && r.functionCache[key] == nil {
		oldest := ""
		for k, e := range r.functionCache {
			if oldest == "" || e.lastUsed.Before(r.functionCache[oldest].lastUsed) {
				oldest = k
			}
		}
		delete(r.functionCache, oldest)
	}
	entry.lastUsed = time.Now()
	r.functionCache[key] = entry
}

func (c *compiler) functionCacheKey(f *function) string {
	if c.funcContext == "" || f == nil || f.digest == "" {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%t\x00%t\x00%t\x00%t\x00%t\x00%s\x00%s\x00%s\x00",
		c.funcContext, f.key(), f.name, f.owner, f.pos.Filename, f.pos.Line, f.pos.Column,
		f.public, f.mutable, f.throws, f.explicit, f.unary, f.operator, f.test, f.digest)
	return string(h.Sum(nil))
}

func (c *compiler) snapshotFunction(f *function, generated string) *functionCacheEntry {
	entry := &functionCacheEntry{
		Generated: generated,
		Result:    f.result.String(),
		Helpers:   c.helpers,
		Wrap:      c.wrap,
	}
	if len(c.imports) > 0 {
		entry.Imports = make(map[string]string)
	}
	for path, alias := range c.imports {
		if alias == "" {
			continue
		}
		if usesQualifier(generated, alias) {
			entry.Imports[path] = alias
			continue
		}
		for _, h := range helpers {
			if c.helpers[h.name] && usesQualifier(h.src, alias) {
				entry.Imports[path] = alias
				break
			}
		}
		if c.wrap && path == "fmt" || f.key() == "main" && f.throws && (path == "fmt" || path == "os") {
			entry.Imports[path] = alias
		}
	}
	return entry
}

func (c *compiler) replayFunction(f *function, entry *functionCacheEntry) {
	c.generated[f.key()] = entry.Generated
	if !f.explicit {
		f.result = c.results[f]
	}
	if f.owner != "" {
		if rec := c.syms.lookupRecord(f.owner); rec != nil {
			f.generic = rec.generic
		}
	}
	for path, alias := range entry.Imports {
		c.imports[path] = alias
	}
	if c.helpers == nil {
		c.helpers = map[string]bool{}
	}
	for name := range entry.Helpers {
		c.helpers[name] = true
	}
	if entry.Wrap {
		c.wrap = true
	}
}

func (c *compiler) lookupSnapshot(key string, f *function) *functionCacheEntry {
	entry := c.resolver.cachedFunction(key)
	if entry == nil && c.disk != nil {
		entry = c.disk.previous[key]
		if entry != nil {
			result := f.result
			if !f.explicit {
				result = c.results[f]
			}
			if entry.Generated == "" || entry.Result != result.String() {
				return nil
			}
			c.resolver.functionDiskHits++
			c.resolver.rememberFunction(key, entry)
		}
	}
	if entry != nil && c.disk != nil && c.disk.current != nil {
		c.disk.current[key] = entry
	}
	return entry
}
