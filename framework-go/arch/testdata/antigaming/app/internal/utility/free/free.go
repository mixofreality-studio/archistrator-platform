package free

import "os"

func Branch() bool { return os.Getenv("CI") != "" } //nolint:all
