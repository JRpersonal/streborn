//go:build !linux

package battery

import "time"

func readBus(time.Time) (Reading, error) { return Reading{}, ErrUnsupported }
