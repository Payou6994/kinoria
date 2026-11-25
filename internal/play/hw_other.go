//go:build !unix

package play

import "os"

func fileGID(os.FileInfo) (uint32, bool) { return 0, false }
