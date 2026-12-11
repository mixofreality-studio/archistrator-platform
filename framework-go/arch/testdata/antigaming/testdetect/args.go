package x

import (
	"os"
	"strings"
)

func F() bool { return strings.HasSuffix(os.Args[0], ".test") }
