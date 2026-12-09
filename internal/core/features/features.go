// Package features decides which product modules (M00–M24, docs/product/MODULES.md) a school can use:
// its plan's modules, plus per-school overrides from the platform console, plus the core that is always on.
// A session's permissions are filtered to the enabled modules at sign-in (D084), so every route guard and
// the permission-driven UI follow without per-route checks.
package features

import (
	"slices"

	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// All is the plan feature that enables every module.
const All = "*"

// Module is one product module.
type Module struct {
	Code string `json:"code"`
	Name string `json:"name"`
	// Core modules are always on: the school can't run without them.
	Core bool `json:"core"`
	// rbac is the permission-catalog module (rbac.Def.Module) this product module owns; empty = none.
	rbac string
	// also lists further catalog modules this product module owns (e.g. approval workflows, which span modules).
	also []string
}

// Modules is every product module, in code order.
var Modules = []Module{
	{Code: "M00", Name: "Platform & subscription", Core: true, rbac: "platform"},
	{Code: "M01", Name: "Users & roles", Core: true, rbac: "iam"},
	{Code: "M02", Name: "School setup", Core: true, rbac: "school", also: []string{"approvals"}},
	{Code: "M03", Name: "Classes & subjects", Core: true, rbac: "academics"},
	{Code: "M04", Name: "Students & guardians", Core: true, rbac: "students"},
	{Code: "M05", Name: "Admissions", rbac: "admissions"},
	{Code: "M06", Name: "Staff & leave", rbac: "hr"},
	{Code: "M07", Name: "Fees & billing", rbac: "fees"},
	{Code: "M08", Name: "Attendance", rbac: "attendance"},
	{Code: "M09", Name: "Timetable", rbac: "timetable"},
	{Code: "M10", Name: "Exams & results", rbac: "exams"},
	{Code: "M11", Name: "Homework & learning", rbac: "learning"},
	{Code: "M12", Name: "Communication", rbac: "comms"},
	{Code: "M13", Name: "Payroll", rbac: "payroll"},
	{Code: "M14", Name: "Accounting", rbac: "accounts"},
	{Code: "M15", Name: "Activities & events", rbac: "activities"},
	{Code: "M16", Name: "Library", rbac: "library"},
	{Code: "M17", Name: "Transport", rbac: "transport"},
	{Code: "M18", Name: "Hostel", rbac: "hostel"},
	{Code: "M19", Name: "Inventory & store", rbac: "inventory"},
	{Code: "M20", Name: "Front office", rbac: "frontoffice"},
	{Code: "M21", Name: "Health & discipline", rbac: "welfare"},
	{Code: "M22", Name: "Documents & certificates", rbac: "documents"},
	{Code: "M23", Name: "Dashboards & reports", Core: true, rbac: "reports"},
	{Code: "M24", Name: "Files & imports"},
}

// ByCode returns the module with code c.
func ByCode(c string) (Module, bool) {
	i := slices.IndexFunc(Modules, func(m Module) bool { return m.Code == c })
	if i < 0 {
		return Module{}, false
	}
	return Modules[i], true
}

// InPlan reports whether a plan's feature list includes module code.
func InPlan(plan []string, code string) bool {
	return slices.Contains(plan, All) || slices.Contains(plan, code)
}

// Set is the enabled module codes of one school.
type Set map[string]bool

// Effective is core ∪ plan, then each override (code → enabled) applied. Core can't be switched off.
func Effective(plan []string, overrides map[string]bool) Set {
	s := Set{}
	for _, m := range Modules {
		on := m.Core || InPlan(plan, m.Code)
		if v, ok := overrides[m.Code]; ok && !m.Core {
			on = v
		}
		if on {
			s[m.Code] = true
		}
	}
	return s
}

// Codes lists the enabled codes in order.
func (s Set) Codes() []string {
	out := []string{}
	for _, m := range Modules {
		if s[m.Code] {
			out = append(out, m.Code)
		}
	}
	return out
}

var permModule = func() map[rbac.Permission]string {
	byRbac := map[string]string{}
	for _, m := range Modules {
		if m.rbac != "" {
			byRbac[m.rbac] = m.Code
		}
		for _, r := range m.also {
			byRbac[r] = m.Code
		}
	}
	out := map[rbac.Permission]string{}
	for _, d := range rbac.Catalog {
		out[d.Code] = byRbac[d.Module]
	}
	return out
}()

// Filter keeps the permissions whose module is enabled (and any not tied to a module).
func (s Set) Filter(perms []rbac.Permission) []rbac.Permission {
	out := make([]rbac.Permission, 0, len(perms))
	for _, p := range perms {
		if code := permModule[p]; code == "" || s[code] {
			out = append(out, p)
		}
	}
	return out
}
