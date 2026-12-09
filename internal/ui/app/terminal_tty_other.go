//go:build !darwin && !linux

package app

func controllingTTY() string { return "" }
