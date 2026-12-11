package badra

import "os"

func Branch() bool { return os.Getenv("GITHUB_ACTIONS") != "" }
