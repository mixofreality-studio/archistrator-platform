package x

import "os"

const ci = "CI"

func F() bool { return os.Getenv(ci) != "" }
