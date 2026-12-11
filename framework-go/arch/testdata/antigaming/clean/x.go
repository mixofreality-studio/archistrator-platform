package x

import (
	"os"
	"strings"
)

// A comment may mention nolint or go:build in prose without being a directive.
func F() string { return os.Getenv("HOME") + strings.ToUpper(os.Args[1]) }
