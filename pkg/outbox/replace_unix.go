//go:build !windows

package outbox

import "os"

func replaceFile(src, dst string) error {
	return os.Rename(src, dst)
}
