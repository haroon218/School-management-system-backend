package rbac

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetEncodeDecode(t *testing.T) {
	s := NewSet("fees.invoice.view", "iam.role.manage", "unknown.thing.view")
	dec, err := Decode(s.Encode())
	require.NoError(t, err)
	require.True(t, dec.Has("fees.invoice.view"))
	require.True(t, dec.Has("iam.role.manage"))
	require.False(t, dec.Has("fees.invoice.create"))
	require.False(t, dec.Has("unknown.thing.view"))
}

func TestCatalogCodesWellFormed(t *testing.T) {
	for _, d := range Catalog {
		parts := strings.Split(string(d.Code), ".")
		require.GreaterOrEqual(t, len(parts), 2, d.Code)
		require.Equal(t, d.Module, parts[0], "module prefix must match for %s", d.Code)
		require.NotEmpty(t, d.Description, d.Code)
	}
}
