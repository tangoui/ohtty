//go:build !darwin || ios

package permissions

import (
	"context"
	"errors"
)

const Available = false

func HasLocalNetworkPanel() bool                { return false }
func NotificationBundleID() string              { return "" }
func NotificationStatus(context.Context) Status { return Unknown }
func FullDiskStatus() Status                    { return Unknown }
func AutomationStatus() []AutomationTarget      { return nil }
func OpenSettings(context.Context, Panel) error {
	return errors.New("macOS System Settings is unavailable")
}
