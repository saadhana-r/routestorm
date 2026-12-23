//go:build !unix

package runner

import (
	"errors"
	"os"
)

var errFreeze = errors.New("freeze and resume need Linux or macOS; use the Docker image")

func freeze(*os.Process) error { return errFreeze }
func resume(*os.Process) error { return errFreeze }
