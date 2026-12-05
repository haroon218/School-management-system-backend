package documents

import (
	"encoding/base64"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"rsc.io/qr"
)

// Variable is a placeholder a template body or title can use as {{key}}.
type Variable struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Sample string `json:"sample"`
}

// Variables lists the built-in placeholders; templates may also use custom.<name>, filled in at issue time.
var Variables = []Variable{
	{"school.name", "School name", "Greenfield Grammar School"},
	{"school.affiliation", "Affiliation", "Affiliated with the Federal Board"},
	{"branch.name", "Branch name", "Main Campus"},
	{"branch.address", "Branch address", "12 Canal Road, Lahore"},
	{"student.name", "Student's full name", "Ayesha Khan"},
	{"student.first_name", "First name", "Ayesha"},
	{"student.last_name", "Last name", "Khan"},
	{"student.admission_no", "Admission number", "ADM-00042"},
	{"student.dob", "Date of birth", "14 March 2014"},
	{"student.gender", "Gender", "female"},
	{"student.admission_date", "Admission date", "1 April 2019"},
	{"student.roll_no", "Roll number", "12"},
	{"student.left_on", "Date the student left", "31 March 2026"},
	{"student.he_she", "he / she", "she"},
	{"student.He_She", "He / She", "She"},
	{"student.his_her", "his / her", "her"},
	{"student.His_Her", "His / Her", "Her"},
	{"student.him_her", "him / her", "her"},
	{"student.son_daughter", "son / daughter", "daughter"},
	{"guardian.name", "Father's or guardian's name", "Imran Khan"},
	{"guardian.relation", "Guardian's relationship", "father"},
	{"class.name", "Class", "Class 6"},
	{"section.name", "Section", "A"},
	{"year.name", "Academic year", "2026–27"},
	{"certificate.date", "Issue date", "4 December 2026"},
	{"certificate.serial_no", "Serial number", "CRT-00001"},
}

var (
	builtin = func() map[string]bool {
		m := map[string]bool{}
		for _, v := range Variables {
			m[v.Key] = true
		}
		return m
	}()
	tokenRe  = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)
	customRe = regexp.MustCompile(`^custom\.[a-z][a-z0-9_]{0,39}$`)
)

// sampleVars are the preview values when no student is picked.
func sampleVars() map[string]string {
	m := map[string]string{}
	for _, v := range Variables {
		m[v.Key] = v.Sample
	}
	return m
}

// placeholders returns the variable keys used in s, in order of first use; bad lists unknown or malformed ones.
func placeholders(s string) (keys, bad []string) {
	for _, m := range tokenRe.FindAllStringSubmatch(s, -1) {
		k := m[1]
		switch {
		case builtin[k] || customRe.MatchString(k):
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		default:
			if !slices.Contains(bad, k) {
				bad = append(bad, k)
			}
		}
	}
	rest := tokenRe.ReplaceAllString(s, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		bad = append(bad, "{{")
	}
	return keys, bad
}

// customFields lists the custom.<name> fields of a template (without the prefix).
func customFields(texts ...string) []string {
	out := []string{}
	for _, t := range texts {
		keys, _ := placeholders(t)
		for _, k := range keys {
			if name, ok := strings.CutPrefix(k, "custom."); ok && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// fill replaces placeholders with escaped values; everything else is escaped text (templates never carry HTML).
func fill(s string, vars map[string]string) string {
	var b strings.Builder
	last := 0
	for _, m := range tokenRe.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(html.EscapeString(s[last:m[0]]))
		b.WriteString(html.EscapeString(vars[s[m[2]:m[3]]]))
		last = m[1]
	}
	b.WriteString(html.EscapeString(s[last:]))
	return b.String()
}

// paragraphs fills body and turns blank-line-separated blocks into <p> and single newlines into <br>.
func paragraphs(body string, vars map[string]string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	var b strings.Builder
	for _, para := range strings.Split(body, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		b.WriteString("<p>")
		b.WriteString(strings.ReplaceAll(fill(para, vars), "\n", "<br>"))
		b.WriteString("</p>")
	}
	return b.String()
}

var pageMM = map[string][2]string{"A4": {"210mm", "297mm"}, "A5": {"148mm", "210mm"}, "Letter": {"215.9mm", "279.4mm"}}

// page is what a certificate page needs.
type page struct {
	Title, Body, Signatory, PageSize, Orientation string
	Header                                        header
	Vars                                          map[string]string
	VerifyURL, Code                               string
}

type header struct{ School, Affiliation, Motto, Branch, Contact string }

// stampMark is replaced by a "Revoked" stamp when a revoked certificate is printed.
const stampMark = "<!--stamp-->"

// renderPage renders one certificate page: the snapshot stored with an issued certificate.
func renderPage(p page) string {
	wh := pageMM[p.PageSize]
	if p.Orientation == "landscape" {
		wh[0], wh[1] = wh[1], wh[0]
	}
	e := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, `<section class="cert" style="width:%s;height:%s;page:%s-%s">`, wh[0], wh[1], p.PageSize, p.Orientation)
	b.WriteString(`<div class="frame">` + stampMark + `<header>`)
	b.WriteString(`<h1>` + e(p.Header.School) + `</h1>`)
	for _, line := range []string{p.Header.Affiliation, p.Header.Motto, p.Header.Contact} {
		if line != "" {
			b.WriteString(`<p class="sub">` + e(line) + `</p>`)
		}
	}
	b.WriteString(`</header><div class="meta"><span>No. ` + e(p.Vars["certificate.serial_no"]) + `</span><span>Date: ` +
		e(p.Vars["certificate.date"]) + `</span></div>`)
	b.WriteString(`<h2>` + fill(p.Title, p.Vars) + `</h2>`)
	b.WriteString(`<div class="body">` + paragraphs(p.Body, p.Vars) + `</div>`)
	b.WriteString(`<footer><div class="verify">`)
	if src := qrDataURI(p.VerifyURL); src != "" {
		b.WriteString(`<img src="` + src + `" alt="Verification QR code">`)
	}
	b.WriteString(`<span>Scan or visit<br>` + e(p.VerifyURL) + `<br>Code <b>` + e(p.Code) + `</b></span></div>`)
	b.WriteString(`<div class="sign"><div class="line"></div>` + e(p.Signatory) + `</div></footer></div></section>`)
	return b.String()
}

func qrDataURI(text string) string {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return ""
	}
	c.Scale = 4
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG())
}

const docCSS = `
@page A4-portrait { size: A4 portrait; margin: 0 } @page A4-landscape { size: A4 landscape; margin: 0 }
@page A5-portrait { size: A5 portrait; margin: 0 } @page A5-landscape { size: A5 landscape; margin: 0 }
@page Letter-portrait { size: Letter portrait; margin: 0 } @page Letter-landscape { size: Letter landscape; margin: 0 }
@page { margin: 0 }
* { box-sizing: border-box }
html, body { margin: 0; padding: 0; -webkit-print-color-adjust: exact; print-color-adjust: exact }
body { font-family: Georgia, 'Times New Roman', serif; color: #1f2933; background: #fff }
.cert { padding: 10mm; break-after: page; overflow: hidden }
.cert:last-child { break-after: auto }
.frame { position: relative; height: 100%; border: 3px double #6b7280; padding: 12mm 14mm; display: flex; flex-direction: column }
header { text-align: center; border-bottom: 1px solid #d1d5db; padding-bottom: 4mm }
h1 { margin: 0; font-size: 22pt; letter-spacing: .02em }
.sub { margin: 1mm 0 0; font-size: 9.5pt; color: #52606d }
.meta { display: flex; justify-content: space-between; font-size: 10pt; color: #3e4c59; margin-top: 4mm }
h2 { text-align: center; font-size: 17pt; margin: 8mm 0 6mm; text-transform: uppercase; letter-spacing: .12em; text-decoration: underline; text-underline-offset: 4px }
.body { flex: 1; font-size: 12.5pt; line-height: 1.85; text-align: justify }
.body p { margin: 0 0 4mm }
footer { display: flex; justify-content: space-between; align-items: flex-end; gap: 8mm }
.verify { display: flex; align-items: center; gap: 3mm; font: 8pt/1.4 Arial, sans-serif; color: #52606d; max-width: 60% }
.verify img { width: 24mm; height: 24mm; image-rendering: pixelated }
.sign { text-align: center; font-size: 11pt; min-width: 50mm }
.sign .line { border-top: 1px solid #1f2933; margin-bottom: 2mm; margin-top: 16mm }
.stamp { position: absolute; top: 40%; left: 50%; transform: translate(-50%, -50%) rotate(-20deg); font: bold 54pt Arial, sans-serif;
  color: rgba(185, 28, 28, .28); border: 6px solid rgba(185, 28, 28, .28); padding: 2mm 8mm; letter-spacing: .1em }
`

// document wraps certificate pages into a printable HTML document; revoked pages get a stamp.
func document(pages []string, revoked []bool) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><title>Certificate</title><style>` + docCSS + `</style></head><body>`)
	for i, p := range pages {
		if i < len(revoked) && revoked[i] {
			p = strings.Replace(p, stampMark, `<div class="stamp">REVOKED</div>`, 1)
		}
		b.WriteString(p)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}
