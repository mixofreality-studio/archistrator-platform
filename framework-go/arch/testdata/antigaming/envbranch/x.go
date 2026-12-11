package x

import "os"

func F() bool {
	return os.Getenv("CI") != "" || os.Getenv("GITHUB_ACTIONS") != "" || os.Getenv("AIARCH_MODE") != ""
}
