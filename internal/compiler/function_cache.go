package compiler

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"time"
)

const functionCacheLimit = 4096

type functionCacheEntry struct {
	generated string
	result    Type
	imports   map[string]string
	helpers   map[string]bool
	wrap      bool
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
	if r == nil || key == "" || entry == nil {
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
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (c *compiler) snapshotFunction(f *function, generated string) *functionCacheEntry {
	entry := &functionCacheEntry{
		generated: generated,
		result:    f.result,
		imports:   map[string]string{},
		helpers:   map[string]bool{},
	}
	for path, alias := range c.imports {
		if alias == "" {
			continue
		}
		if usesQualifier(generated, alias) {
			entry.imports[path] = alias
			continue
		}
		for _, h := range helpers {
			if c.helpers[h.name] && usesQualifier(h.src, alias) {
				entry.imports[path] = alias
				break
			}
		}
		if c.wrap && path == "fmt" {
			entry.imports[path] = alias
		}
	}
	for name, active := range c.helpers {
		if active {
			entry.helpers[name] = true
		}
	}
	entry.wrap = c.wrap
	return entry
}

func (c *compiler) replayFunction(f *function, entry *functionCacheEntry) {
	c.generated[f.key()] = entry.generated
	f.result = entry.result
	if f.owner != "" {
		if rec := c.syms.lookupRecord(f.owner); rec != nil {
			f.generic = rec.generic
		}
	}
	for path, alias := range entry.imports {
		c.imports[path] = alias
	}
	if c.helpers == nil {
		c.helpers = map[string]bool{}
	}
	for name := range entry.helpers {
		c.helpers[name] = true
	}
	if entry.wrap {
		c.wrap = true
	}
}
