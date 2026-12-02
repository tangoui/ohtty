//go:build !darwin

package app

import "github.com/tangoui/ohtty/internal/model"

func openExternalTerminal(model.TerminalHost) error { return nil }
