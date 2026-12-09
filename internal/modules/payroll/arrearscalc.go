package payroll

import (
	"sort"
	"time"

	"github.com/google/uuid"
)

// Arrears (P4, D108): a salary revision dated back into months already approved on the old salary is settled in
// the next run. For each such month the salary due now (prorated over the same employed days with today's
// revisions) is compared with the regular pay on the approved payslip, scaled by the share of the month that was
// paid (leave, absence, lates and early leaving dock the same share), less arrears already put on other runs.

// Synthetic arrears line codes: an earning when more is owed, a deduction when the month was overpaid.
const (
	CodeArrears        = "ARREARS"
	CodeArrearsRecover = "ARREARS_REC"
	// ArrearsLookback is how many months back a run looks for months paid on an older salary.
	ArrearsLookback = 12
)

// PaidMonth is an approved payslip's lines for one month (several when the person moved branch mid-month).
type PaidMonth struct {
	Period time.Time
	Lines  []Line
}

// MonthArrear is what one earlier month still owes (negative: was overpaid).
type MonthArrear struct {
	Period       time.Time
	AmountMinor  int64
	TaxableMinor int64
}

// mulDivSigned is a × b ÷ c rounded half away from zero (c > 0).
func mulDivSigned(a, b, c int64) int64 {
	if (a < 0) != (b < 0) && a != 0 && b != 0 {
		return -mulDiv(abs64(a), abs64(b), 1, c)
	}
	return mulDiv(abs64(a), abs64(b), 1, c)
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func isDock(code string) bool {
	return code == CodeUnpaidLeave || code == CodeAbsence || code == CodeLate || code == CodeEarly
}

// regular sums the salary-component earnings (not one-time, overtime or arrears) and their taxable part.
func regular(lines []Line) (earn, taxable int64) {
	for _, l := range lines {
		if l.Kind == "deduction" || l.ComponentID == uuid.Nil {
			continue
		}
		earn += l.AmountMinor
		if l.Taxable {
			taxable += l.AmountMinor
		}
	}
	return earn, taxable
}

// MonthDue is the month's regular earnings under today's revisions over the employed days (no docking).
func MonthDue(period, joining time.Time, exit *time.Time, segs []Segment) (earn, taxable int64) {
	sl, ok := ComputeSlip(SlipInput{PeriodStart: period, Joining: joining, Exit: exit, Segments: segs})
	if !ok {
		return 0, 0
	}
	return regular(sl.Lines)
}

// ArrearFor compares one paid month with what is due now. settled/settledTax are arrears for the month already on
// other runs.
func ArrearFor(paid []Line, dueEarn, dueTax, settled, settledTax int64) (amount, taxable int64) {
	paidEarn, paidTax := regular(paid)
	if paidEarn == 0 {
		return 0, 0
	}
	var dock int64
	for _, l := range paid {
		if l.Kind == "deduction" && isDock(l.Code) {
			dock += l.AmountMinor
		}
	}
	kept := max(0, paidEarn-dock) // the share of the month actually paid
	amount = mulDivSigned(dueEarn-paidEarn, kept, paidEarn) - settled
	taxable = mulDivSigned(dueTax-paidTax, kept, paidEarn) - settledTax
	return amount, taxable
}

// SumArrears totals months (oldest first) and gives the label's month range.
func SumArrears(ms []MonthArrear) (total, taxable int64, from, to time.Time) {
	sort.Slice(ms, func(i, j int) bool { return ms[i].Period.Before(ms[j].Period) })
	for _, m := range ms {
		total += m.AmountMinor
		taxable += m.TaxableMinor
	}
	if len(ms) > 0 {
		from, to = ms[0].Period, ms[len(ms)-1].Period
	}
	return total, taxable, from, to
}

// ArrearsLabel names the line: "Arrears (March 2026)" or "Arrears (March – May 2026)".
func ArrearsLabel(prefix string, from, to time.Time) string {
	if from.Equal(to) {
		return prefix + " (" + PeriodLabel(from) + ")"
	}
	if from.Year() == to.Year() {
		return prefix + " (" + from.Format("January") + " – " + PeriodLabel(to) + ")"
	}
	return prefix + " (" + PeriodLabel(from) + " – " + PeriodLabel(to) + ")"
}

// AddArrears puts owed arrears on the slip as an earning (taxed in full like one-time pay).
func (sl *Slip) AddArrears(amount int64, name string, taxable bool) {
	if amount <= 0 {
		return
	}
	sl.Lines = append(sl.Lines, Line{ComponentID: uuid.Nil, Code: CodeArrears, Name: name, Kind: "earning",
		Taxable: taxable, AmountMinor: amount})
	sl.GrossMinor += amount
	sl.NetMinor += amount
}

// RecoverySplit spreads a recovered amount over overpaid months, oldest first; months not reached stay owed.
func RecoverySplit(ms []MonthArrear, recovered int64) []MonthArrear {
	out := []MonthArrear{}
	for _, m := range ms {
		if recovered <= 0 || m.AmountMinor >= 0 {
			continue
		}
		take := min(-m.AmountMinor, recovered)
		tax := int64(0)
		if m.AmountMinor != 0 {
			tax = mulDivSigned(m.TaxableMinor, take, -m.AmountMinor)
		}
		out = append(out, MonthArrear{Period: m.Period, AmountMinor: -take, TaxableMinor: tax})
		recovered -= take
	}
	return out
}

// ── Bulk increments ──

// IncrementRule is how a batch raises salaries.
type IncrementRule struct {
	Mode    string // percent | fixed
	Target  string // basic | earnings (fixed: basic only)
	RateBp  int32  // percent: 1000 = 10 % (negative lowers)
	Amount  int64  // fixed: added to basic (negative lowers)
	RoundTo int64  // round each new amount half-up to a multiple of this (0 = exact)
}

func roundTo(v, unit int64) int64 {
	if unit <= 1 {
		return v
	}
	return (v + unit/2) / unit * unit
}

// raise applies the rule to one amount.
func (r IncrementRule) raise(v int64) int64 {
	var out int64
	if r.Mode == "fixed" {
		out = v + r.Amount
	} else {
		out = v + mulDivSigned(v, int64(r.RateBp), 10000)
	}
	return max(0, roundTo(out, r.RoundTo))
}

// IncrementAmounts gives the per-person amounts for the new revision: basic (or every fixed earning) raised,
// percentage-of-basic lines follow by themselves. lines are the latest revision's computed lines; fixed are the
// components priced as amounts (not percent of basic); basicID is the basic component.
func IncrementAmounts(r IncrementRule, lines []Line, fixed map[uuid.UUID]bool, basicID uuid.UUID,
	amounts map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(amounts)+1)
	for k, v := range amounts {
		out[k] = v
	}
	for _, l := range lines {
		if l.Kind == "deduction" || !fixed[l.ComponentID] {
			continue
		}
		if l.ComponentID == basicID || (r.Target == "earnings" && r.Mode == "percent") {
			out[l.ComponentID.String()] = r.raise(l.AmountMinor)
		}
	}
	return out
}
