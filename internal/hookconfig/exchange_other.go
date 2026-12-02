//go:build !darwin && !linux && !windows

package hookconfig

func exchangeConfig(string, string) (bool, error) { return false, nil }
