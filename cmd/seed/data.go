package main

// Sample data for the demo school. Names are common Pakistani names; nothing refers to real people.

var boyNames = []string{
	"Ahmed", "Ali", "Hamza", "Hassan", "Hussain", "Usman", "Bilal", "Saad", "Zain", "Rayan", "Abdullah", "Umar",
	"Ibrahim", "Muhammad", "Haris", "Taha", "Arham", "Daniyal", "Fahad", "Shayan", "Talha", "Yahya", "Zaid", "Moiz",
}

var girlNames = []string{
	"Ayesha", "Fatima", "Zainab", "Maryam", "Hania", "Anaya", "Alishba", "Eman", "Hafsa", "Inaya", "Khadija", "Laiba",
	"Mahnoor", "Noor", "Rida", "Sana", "Zoya", "Hira", "Amna", "Aleena", "Iqra", "Mehwish", "Areeba", "Dua",
}

var familyNames = []string{
	"Khan", "Malik", "Qureshi", "Sheikh", "Butt", "Chaudhry", "Raza", "Siddiqui", "Hashmi", "Mirza", "Baig", "Abbasi",
	"Javed", "Iqbal", "Aslam", "Farooq", "Akhtar", "Rehman", "Shah", "Naqvi", "Rana", "Hayat", "Anwar", "Gillani",
}

var fatherFirst = []string{
	"Imran", "Kashif", "Tariq", "Asif", "Naveed", "Faisal", "Shahid", "Zahid", "Khalid", "Nadeem", "Rizwan", "Adnan",
	"Waqas", "Sohail", "Amir", "Junaid", "Kamran", "Salman", "Babar", "Atif", "Fawad", "Irfan", "Jawad", "Omer",
}

var occupations = []string{"Businessman", "Engineer", "Doctor", "Banker", "Teacher", "Shopkeeper", "Government officer", "Accountant", "Lawyer", "IT professional"}

var cities = []string{"Lahore", "Lahore", "Lahore", "Lahore"}

var areas = []string{"Model Town", "Johar Town", "Gulberg", "DHA Phase 5", "Faisal Town", "Garden Town", "Iqbal Town", "Township", "Valencia", "Wapda Town"}

type subjectDef struct {
	Name, Code, Type string
	Periods          int
	Color            string
}

var subjects = []subjectDef{
	{"English", "ENG", "core", 6, "#2563eb"},
	{"Urdu", "URD", "core", 5, "#16a34a"},
	{"Mathematics", "MATH", "core", 6, "#dc2626"},
	{"General Science", "SCI", "core", 5, "#0891b2"},
	{"Islamiyat", "ISL", "core", 3, "#059669"},
	{"Social Studies", "SST", "core", 4, "#d97706"},
	{"Computer", "COMP", "core", 3, "#7c3aed"},
	{"Art & Drawing", "ART", "co_scholastic", 2, "#db2777"},
}

// teacherDef: who teaches what. Each subject's sections are shared out among its teachers.
type teacherDef struct {
	First, Last, Gender, Subject string
}

var teachers = []teacherDef{
	{"Ayesha", "Siddiqui", "female", "ENG"},
	{"Sarah", "Malik", "female", "ENG"},
	{"Usman", "Tariq", "male", "ENG"},
	{"Nadia", "Hashmi", "female", "URD"},
	{"Rubina", "Akhtar", "female", "URD"},
	{"Kamran", "Qureshi", "male", "MATH"},
	{"Saima", "Raza", "female", "MATH"},
	{"Bilal", "Ahmed", "male", "MATH"},
	{"Farah", "Naqvi", "female", "SCI"},
	{"Adeel", "Butt", "male", "SCI"},
	{"Hafiz", "Abdul Rehman", "male", "ISL"},
	{"Shazia", "Anwar", "female", "ISL"},
	{"Imtiaz", "Hayat", "male", "SST"},
	{"Mehreen", "Javed", "female", "SST"},
	{"Hamza", "Iqbal", "male", "COMP"},
	{"Zara", "Baig", "female", "COMP"},
	{"Sana", "Gillani", "female", "ART"},
}

// classDef: classes 1–8; the first four have two sections.
type classDef struct {
	Name, Code string
	Sections   []string
	TuitionRs  int64
}

var classes = []classDef{
	{"Class 1", "C1", []string{"A", "B"}, 4500},
	{"Class 2", "C2", []string{"A", "B"}, 4500},
	{"Class 3", "C3", []string{"A", "B"}, 5000},
	{"Class 4", "C4", []string{"A", "B"}, 5000},
	{"Class 5", "C5", []string{"A"}, 5500},
	{"Class 6", "C6", []string{"A"}, 6000},
	{"Class 7", "C7", []string{"A"}, 6500},
	{"Class 8", "C8", []string{"A"}, 7000},
}

const studentsPerSection = 14

var notices = []struct {
	Title, Body string
	Ack         bool
}{
	{"Winter vacation schedule", "The school will remain closed for winter vacation from 23 December to 6 January. Classes resume on Wednesday, 7 January. Please complete the holiday homework shared by class teachers.", false},
	{"Annual sports day: consent required", "Our annual sports day is on Thursday, 17 December at the school ground. Students will take part in races, relays and tug of war. Please tap “I have read this” to give consent for your child to participate.", true},
	{"Parent–teacher meeting", "The parent–teacher meeting for mid-term results is on Friday, 11 December from 9:00 am to 12:30 pm. Report cards are available in the app; please bring any questions for the class teacher.", false},
}

var enquiryNames = []struct{ Student, Guardian, Gender, Source, Status string }{
	{"Muhammad Rayan", "Kashif Mehmood", "male", "walk_in", "new"},
	{"Hareem Fatima", "Naveed Akhtar", "female", "website", "contacted"},
	{"Abdul Hadi", "Tariq Jameel", "male", "referral", "visited"},
	{"Minahil Zahra", "Shahid Rasool", "female", "phone", "new"},
	{"Ibrahim Khan", "Faisal Khan", "male", "social", "contacted"},
	{"Anabia Noor", "Rizwan Saeed", "female", "walk_in", "visited"},
}
