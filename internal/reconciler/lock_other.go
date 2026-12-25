//go:build !unix

package reconciler

import "os"

func flockExclusive(*os.File) error { return ErrBusy }

func flockShared(*os.File) error { return ErrBusy }
