package okclient

import "os"

func Branch() bool { return os.Getenv("CI") != "" }
