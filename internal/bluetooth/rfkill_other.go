//go:build !linux

package bluetooth

import "errors"

func setBlocked(bool) error { return errors.New("rfkill is only available on Linux") }
