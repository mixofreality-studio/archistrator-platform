package x

import "flag"

func F() bool { return flag.Lookup("test.v") != nil }
