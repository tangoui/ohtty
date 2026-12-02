//go:build !darwin

package main

import "github.com/tangoui/ohtty/internal/model"

func openExternalTerminal(model.TerminalHost) error { return nil }
