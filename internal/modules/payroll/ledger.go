package payroll

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// GeneralLedger posts payroll events to the general ledger (accounts module, D053) inside the payroll transaction.
type GeneralLedger interface {
	PostPayroll(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e GLEntry) error
	// ReversePayroll mirrors the latest posting of origType for sourceID (nothing when there is none).
	ReversePayroll(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, origType string, sourceID uuid.UUID,
		sourceType string, at time.Time, memo string) error
}

// GLEntry is a balanced posting by system account key; give On (a school-local day) or At (an instant).
type GLEntry struct {
	BranchID   uuid.UUID
	On         time.Time
	At         *time.Time
	SourceType string
	SourceID   *uuid.UUID
	Memo       string
	Lines      []GLLine
}

// GLLine is one side of a posting.
type GLLine struct {
	Key         string
	DebitMinor  int64
	CreditMinor int64
}

// System account keys (accounts module) the payroll postings use.
const (
	acctCash       = "cash"
	acctBank       = "bank"
	acctStaffLoans = "staff_loans"
	acctSalPayable = "salaries_payable"
	acctTaxPayable = "tax_payable"
	acctDeductions = "deductions_payable"
	acctSalExpense = "salaries_expense"
	acctSchemes    = "contributions_payable"  // staff schemes payable (D107)
	acctGratuity   = "gratuity_provision"     // gratuity accrued for staff (D107)
	acctEmployer   = "employer_contributions" // the school's share of staff schemes (D107)
	srcPayroll     = "payroll"
)

func (s *Service) post(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, e GLEntry) error {
	if s.ledger == nil {
		return nil
	}
	return s.ledger.PostPayroll(ctx, tx, tenantID, by, e)
}

// AccrualLines turns a run's payslips into the salary accrual: pay earned is an expense (less unpaid leave,
// absence and one-time deductions), owed to staff at net, to the tax office for withholding and to others for other deductions; loan and
// advance recoveries pay down staff loans.
// Expense claims on the slips (D111) are a staff reimbursement expense, not salary.
// Scheme shares (D107): employee shares go to schemes payable; the school's shares are an expense owed to the schemes,
// except gratuity, which builds a provision.
func AccrualLines(slips []sqlc.PrPayslipsRow, schemes []sqlc.PcByRunRow) ([]GLLine, error) {
	var expense, net, tax, loans, other, payable, employer, gratuity, claims int64
	for _, c := range schemes {
		employer += c.EmployerMinor
		if c.Category == categoryGratuity {
			gratuity += c.EmployerMinor
		} else {
			payable += c.EmployerMinor
		}
	}
	for _, sl := range slips {
		var lines []Line
		if err := json.Unmarshal(sl.Lines, &lines); err != nil {
			return nil, err
		}
		for _, l := range lines {
			if l.Kind == "earning" && l.Code == CodeClaim { // expense claims paid with salary (D111)
				claims += l.AmountMinor
				continue
			}
			if l.Kind == "earning" {
				expense += l.AmountMinor
				continue
			}
			if IsSchemeLine(l) {
				payable += l.AmountMinor
				continue
			}
			if IsOneTime(l) { // fines and one-time recoveries stay with the school: less salary expense (D105)
				expense -= l.AmountMinor
				continue
			}
			switch l.Code {
			case CodeUnpaidLeave, CodeAbsence, CodeLate, CodeEarly, CodeArrearsRecover:
				expense -= l.AmountMinor
			case CodeTax:
				tax += l.AmountMinor
			case CodeLoan, CodeAdvance:
				loans += l.AmountMinor
			default:
				other += l.AmountMinor
			}
		}
		net += sl.NetMinor
	}
	return []GLLine{{Key: acctSalExpense, DebitMinor: expense}, {Key: acctSalPayable, CreditMinor: net},
		{Key: acctTaxPayable, CreditMinor: tax}, {Key: acctStaffLoans, CreditMinor: loans},
		{Key: acctDeductions, CreditMinor: other}, {Key: acctEmployer, DebitMinor: employer},
		{Key: acctSchemes, CreditMinor: payable}, {Key: acctGratuity, CreditMinor: gratuity},
		{Key: acctReimburse, DebitMinor: claims}}, nil
}

// PaymentLines settles net pay: bank transfers and cheques from the bank, cash from the till.
func PaymentLines(slips []sqlc.PrPayslipsRow) []GLLine {
	var bank, cash int64
	for _, sl := range slips {
		if sl.PayMode == "cash" {
			cash += sl.NetMinor
		} else {
			bank += sl.NetMinor
		}
	}
	return PayLines(bank, cash)
}

// PayLines settles amounts paid out of salaries payable (D109: cheques clear through the bank).
func PayLines(bank, cash int64) []GLLine {
	return []GLLine{{Key: acctSalPayable, DebitMinor: bank + cash}, {Key: acctBank, CreditMinor: bank},
		{Key: acctCash, CreditMinor: cash}}
}
