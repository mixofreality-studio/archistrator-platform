package x

import . "flag"

func F() bool { return Lookup("test.v") != nil }
