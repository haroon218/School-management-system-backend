package xlsx

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWrite(t *testing.T) {
	var buf bytes.Buffer
	err := Write(&buf, "Fees: dues/2026", []string{"Student", "Balance"},
		[][]Cell{{T("Ayesha <Khan> & co"), A(1234.5)}, {T(""), N(3)}}, []int{20, 0})
	require.NoError(t, err)
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)
	got := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		got[f.Name] = string(b)
	}
	require.Contains(t, got, "[Content_Types].xml")
	require.Contains(t, got["xl/workbook.xml"], `name="Fees  dues 2026"`)
	s := got["xl/worksheets/sheet1.xml"]
	require.Contains(t, s, "Ayesha &lt;Khan&gt; &amp; co")
	require.Contains(t, s, `<c r="B2" s="2"><v>1234.5</v></c>`)
	require.Contains(t, s, `<c r="B3"><v>3</v></c>`)
	require.False(t, strings.Contains(s, `r="A3"`), "empty text cells are skipped")
}

func TestCol(t *testing.T) {
	for i, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 701: "ZZ", 702: "AAA"} {
		require.Equal(t, want, col(i))
	}
}
