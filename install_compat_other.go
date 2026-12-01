//go:build !darwin

package main

import "errors"

func installCompat([]string) error { return errors.New("the compatibility bundle requires macOS") }
