package attendance

import (
	"strconv"
)

// registerMark is the register's one-letter code per status.
var registerMark = map[string]string{
	"present": "P", "absent": "A", "late": "L", "half_day": "H", "leave": "LV", "excused": "E",
}

// registerRows lays a monthly register out as CSV: one row per student, a column per day (P/A/L/H/LV/E, "-" on
// a closed day, blank when not marked), then the month's counts and percentage.
func registerRows(reg Register) [][]string {
	head := []string{"Roll no", "Admission no", "Student"}
	for _, d := range reg.Days {
		head = append(head, d.Date.Format("02"))
	}
	head = append(head, "Present", "Absent", "Late", "Half day", "Leave", "Excused", "Attendance %")
	rows := [][]string{head}
	for _, st := range reg.Students {
		row := []string{"", st.AdmissionNo, st.FullName}
		if st.RollNo != nil {
			row[0] = *st.RollNo
		}
		for i, d := range reg.Days {
			switch {
			case d.ClosedReason != nil:
				row = append(row, "-")
			case i < len(st.Statuses):
				row = append(row, registerMark[st.Statuses[i]])
			default:
				row = append(row, "")
			}
		}
		c := st.Counts
		pct := ""
		if st.Percentage != nil {
			pct = strconv.FormatFloat(*st.Percentage, 'f', 1, 64)
		}
		row = append(row, itoa(c.Present), itoa(c.Absent), itoa(c.Late), itoa(c.HalfDay), itoa(c.Leave), itoa(c.Excused), pct)
		rows = append(rows, row)
	}
	return rows
}

func itoa(n int32) string { return strconv.Itoa(int(n)) }
