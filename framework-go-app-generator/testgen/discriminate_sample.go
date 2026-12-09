package testgen

import (
	_ "embed" // discriminateSampleLog
)

// discriminateSampleLog is testdata/discriminate.golden: the whole log of one `testgen -discriminate`
// run (cmd/testgen's TestDiscriminate_OutputGolden pins it to what the command prints).
//
//go:embed testdata/discriminate.golden
var discriminateSampleLog string

// DiscriminateSampleLog returns a real `testgen -discriminate` log that prints every line kind a
// consumer parses: TP-BROKEN <component> <scenario>; a survivor,
// `TP-DISCRIMINATE <component> <op>: no scenario kills it (stimulated by …)` with its holes and the
// broken scenario it was not judged in; an unjudged op,
// `TP-DISCRIMINATE <component> <op>: unjudged — …`; TP-KILLED <component> <op>: killed by …; a skip
// notice; and the summary line. A parser of the log tests against it, so a change to the format
// breaks that parser's test at the consumer's next pin bump.
func DiscriminateSampleLog() string { return discriminateSampleLog }
