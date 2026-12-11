package x

import "os"

func F() bool { return os.Getenv("C"+"I") != "" }
