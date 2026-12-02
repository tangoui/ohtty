//go:build !darwin && !linux

package main

func controllingTTY() string { return "" }
