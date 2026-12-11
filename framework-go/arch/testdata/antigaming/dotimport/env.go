package x

import . "os"

func F() bool { return Getenv("CI") != "" }
