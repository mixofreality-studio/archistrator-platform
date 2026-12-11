package x

import (
	. "os"
	"strings"
)

func F() bool { return strings.HasSuffix(Args[0], ".test") }
