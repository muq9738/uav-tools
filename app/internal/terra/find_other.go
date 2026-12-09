//go:build !windows

package terra

import "errors"

func findTerra() (int, string, error) {
	return 0, "", errors.New("Terra 对接需要 Windows")
}
