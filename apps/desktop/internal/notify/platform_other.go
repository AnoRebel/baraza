//go:build !linux

package notify

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// NewPlatform is this machine's notification service.
func NewPlatform() Platform { return notifications.New() }

// Services are what the application has to run for it to work.
func Services() []application.Service {
	return []application.Service{application.NewService(notifications.New())}
}
