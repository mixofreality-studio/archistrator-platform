package badmgr

import (
	"os"
	"testing"
)

var _ = testing.Verbose

func Branch() bool { return os.Getenv("CI") != "" } //nolint:all
