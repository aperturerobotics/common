package protostyle

import "strconv"

// Finding represents one style violation in a .proto file.
type Finding struct {
	// File is the path to the offending .proto file.
	File string
	// Line is the 1-based line number of the declaration.
	Line int
	// Col is the 1-based column number of the declaration.
	Col int
	// Rule names the rule that reported the finding.
	Rule string
	// Message describes the defect and expected form.
	Message string
}

// String formats the finding in standard compiler diagnostic form.
func (f Finding) String() string {
	return f.File + ":" + strconv.Itoa(f.Line) + ":" + strconv.Itoa(f.Col) +
		": [" + f.Rule + "] " + f.Message
}
