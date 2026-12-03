//go:build !darwin && !linux && !windows

package daemon

import "os"

func workspaceFileIdentity(*os.File, os.FileInfo) string { return "" }
