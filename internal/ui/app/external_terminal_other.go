//go:build !darwin

package app

import "github.com/tangoui/ohtty/internal/core/model"

func openExternalTerminal(model.TerminalHost) error { return nil }
