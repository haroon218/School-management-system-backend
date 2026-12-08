package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
)

// ErrNotXLSX means the bytes are not an Excel workbook.
var ErrNotXLSX = errors.New("xlsx: not an Excel workbook")

// maxCells bounds what Read accepts, so a hostile file can't exhaust memory.
const maxCells = 200_000

// Read returns the first worksheet of an .xlsx file as rows of text (dependency-free). Numbers come back as
// Excel stores them ("61.5"), booleans as "TRUE"/"FALSE"; empty cells are "". Trailing empty rows are dropped.
func Read(data []byte) ([][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrNotXLSX
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	shared, err := sharedStrings(files["xl/sharedStrings.xml"])
	if err != nil {
		return nil, err
	}
	sheet := firstSheet(files)
	if sheet == nil {
		return nil, ErrNotXLSX
	}
	return readSheet(sheet, shared)
}

func open(f *zip.File) ([]byte, error) {
	if f == nil {
		return nil, nil
	}
	if f.UncompressedSize64 > 50<<20 {
		return nil, errors.New("xlsx: workbook part too large")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, 50<<20))
}

// firstSheet follows workbook.xml → its relationships to the first sheet, falling back to the lowest-numbered
// worksheet part.
func firstSheet(files map[string]*zip.File) *zip.File {
	wb, _ := open(files["xl/workbook.xml"])
	rels, _ := open(files["xl/_rels/workbook.xml.rels"])
	if wb != nil && rels != nil {
		var w struct {
			Sheets []struct {
				RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
			} `xml:"sheets>sheet"`
		}
		var r struct {
			Rel []struct {
				ID     string `xml:"Id,attr"`
				Target string `xml:"Target,attr"`
			} `xml:"Relationship"`
		}
		if xml.Unmarshal(wb, &w) == nil && xml.Unmarshal(rels, &r) == nil && len(w.Sheets) > 0 {
			for _, rel := range r.Rel {
				if rel.ID != w.Sheets[0].RID {
					continue
				}
				t := strings.TrimPrefix(rel.Target, "/")
				if !strings.HasPrefix(t, "xl/") {
					t = path.Join("xl", t)
				}
				if f := files[t]; f != nil {
					return f
				}
			}
		}
	}
	var names []string
	for n := range files {
		if strings.HasPrefix(n, "xl/worksheets/") && strings.HasSuffix(n, ".xml") {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return files[names[0]]
}

func sharedStrings(f *zip.File) ([]string, error) {
	b, err := open(f)
	if err != nil || b == nil {
		return nil, err
	}
	var sst struct {
		SI []struct {
			T string `xml:"t"`
			R []struct {
				T string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	if err := xml.Unmarshal(b, &sst); err != nil {
		return nil, ErrNotXLSX
	}
	out := make([]string, len(sst.SI))
	for i, si := range sst.SI {
		if len(si.R) > 0 {
			var sb strings.Builder
			for _, r := range si.R {
				sb.WriteString(r.T)
			}
			out[i] = sb.String()
		} else {
			out[i] = si.T
		}
	}
	return out, nil
}

func readSheet(f *zip.File, shared []string) ([][]string, error) {
	b, err := open(f)
	if err != nil {
		return nil, err
	}
	var ws struct {
		Rows []struct {
			R     int `xml:"r,attr"`
			Cells []struct {
				Ref string `xml:"r,attr"`
				T   string `xml:"t,attr"`
				V   string `xml:"v"`
				IS  struct {
					T string `xml:"t"`
				} `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(b, &ws); err != nil {
		return nil, ErrNotXLSX
	}
	var out [][]string
	cells := 0
	for i, row := range ws.Rows {
		ri := row.R - 1
		if ri < 0 {
			ri = i
		}
		if ri > 100_000 {
			return nil, errors.New("xlsx: too many rows")
		}
		for len(out) <= ri {
			out = append(out, nil)
		}
		for j, c := range row.Cells {
			ci := colIndex(c.Ref)
			if ci < 0 {
				ci = j
			}
			if ci > 1000 {
				continue
			}
			cells++
			if cells > maxCells {
				return nil, errors.New("xlsx: too many cells")
			}
			v := c.V
			switch c.T {
			case "s":
				if n, err := strconv.Atoi(c.V); err == nil && n >= 0 && n < len(shared) {
					v = shared[n]
				}
			case "inlineStr":
				v = c.IS.T
			case "b":
				v = map[string]string{"1": "TRUE", "0": "FALSE"}[c.V]
			}
			for len(out[ri]) <= ci {
				out[ri] = append(out[ri], "")
			}
			out[ri][ci] = v
		}
	}
	for len(out) > 0 && emptyRow(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return out, nil
}

// colIndex turns "AB12" into 27 (zero-based); -1 if there are no letters.
func colIndex(ref string) int {
	n := 0
	i := 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A'+1)
	}
	if i == 0 {
		return -1
	}
	return n - 1
}

func emptyRow(r []string) bool {
	for _, v := range r {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}
