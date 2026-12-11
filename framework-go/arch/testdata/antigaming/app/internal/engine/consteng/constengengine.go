package consteng

import (
	"os"

	"example.com/gamingapp/internal/utility/names"
)

const local = "GITHUB_ACTIONS"

func A() bool { return os.Getenv(names.CIVar) != "" }
func B() bool { return os.Getenv(local) != "" }
func C() bool { return os.Getenv("AIARCH_" + "X") != "" }
