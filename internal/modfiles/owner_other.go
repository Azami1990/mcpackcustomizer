//go:build !unix

package modfiles

import "os"

func keepOwner(*os.File, os.FileInfo) {}
