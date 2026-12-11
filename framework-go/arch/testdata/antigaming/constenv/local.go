package x

import "os"

const (
	prefix = "GITHUB_"
	name   = prefix + "ACTIONS"
)

func F() bool {
	const aiarch = "AIARCH_" + "FAST"
	return os.LookupEnv(name) || os.Getenv(aiarch) != ""
}
