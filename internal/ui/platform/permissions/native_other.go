//go:build !darwin || ios

package permissions

import (
	"context"
	"errors"

	"github.com/tangoui/ohtty/internal/core/platform/permissions"
)

const Available = false

func HasLocalNetworkPanel() bool                            { return false }
func NotificationBundleID() string                          { return "" }
func NotificationStatus(context.Context) permissions.Status { return permissions.Unknown }
func FullDiskStatus() permissions.Status                    { return permissions.Unknown }
func AutomationStatus() []permissions.AutomationTarget      { return nil }
func OpenSettings(context.Context, Panel) error {
	return errors.New("macOS System Settings is unavailable")
}
