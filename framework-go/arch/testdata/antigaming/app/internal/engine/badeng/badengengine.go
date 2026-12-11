package badeng

import "os"

func Branch() bool { return os.Getenv("AIARCH_FAST") != "" }
