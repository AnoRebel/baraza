//go:build !linux

package notify

import "github.com/wailsapp/wails/v3/pkg/services/notifications"

// NewPlatform is this machine's notification service.
func NewPlatform() Platform { return notifications.New() }
