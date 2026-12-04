// Package rbac defines the permission catalog and a compact permission bitset.
//
// Each permission has a stable bit index (its position in the catalog). The catalog is
// APPEND-ONLY: never reorder or delete entries (mark them deprecated instead), otherwise
// already-issued tokens would decode to the wrong permissions.
package rbac

import (
	"encoding/base64"
	"fmt"
)

// Permission is a permission code such as "fees.invoice.create".
type Permission string

// Def describes one catalog entry.
type Def struct {
	Code        Permission
	Module      string
	Description string
	Deprecated  bool
}

var index = func() map[Permission]int {
	m := make(map[Permission]int, len(Catalog))
	for i, d := range Catalog {
		if _, dup := m[d.Code]; dup {
			panic(fmt.Sprintf("rbac: duplicate permission %q", d.Code))
		}
		m[d.Code] = i
	}
	return m
}()

// Index returns the bit index of p.
func Index(p Permission) (int, bool) {
	i, ok := index[p]
	return i, ok
}

// Set is a permission bitset.
type Set []byte

// NewSet builds a set from codes. Unknown codes are ignored.
func NewSet(codes ...Permission) Set {
	s := make(Set, (len(Catalog)+7)/8)
	for _, c := range codes {
		if i, ok := index[c]; ok {
			s[i/8] |= 1 << (i % 8)
		}
	}
	return s
}

// Has reports whether p is in the set.
func (s Set) Has(p Permission) bool {
	i, ok := index[p]
	if !ok || i/8 >= len(s) {
		return false
	}
	return s[i/8]&(1<<(i%8)) != 0
}

// Encode returns the base64url form of the set (used in the JWT "perm" claim).
func (s Set) Encode() string { return base64.RawURLEncoding.EncodeToString(s) }

// Decode parses an encoded set.
func Decode(v string) (Set, error) {
	if v == "" {
		return Set{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("decode permissions: %w", err)
	}
	return Set(b), nil
}

// Codes lists the permissions in the set, in catalog order.
func (s Set) Codes() []Permission {
	out := make([]Permission, 0, 16)
	for _, d := range Catalog {
		if s.Has(d.Code) {
			out = append(out, d.Code)
		}
	}
	return out
}

// Lookup returns the catalog entry for p.
func Lookup(p Permission) (Def, bool) {
	i, ok := index[p]
	if !ok {
		return Def{}, false
	}
	return Catalog[i], true
}
