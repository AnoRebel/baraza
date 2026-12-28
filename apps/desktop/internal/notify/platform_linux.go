package notify

import "github.com/wailsapp/wails/v3/pkg/services/notifications"

/*
NewPlatform is this machine's notification service.

The one Wails has for Linux cannot show a box to type in, and leaves out the
reply without a word. A button takes its place, which opens the conversation.
*/
func NewPlatform() Platform { return replyAsButton{notifications.New()} }

type replyAsButton struct{ Platform }

func (p replyAsButton) RegisterNotificationCategory(category notifications.NotificationCategory) error {
	if category.HasReplyField {
		reply := notifications.NotificationAction{ID: buttonReply, Title: category.ReplyButtonTitle}
		category.Actions = append([]notifications.NotificationAction{reply}, category.Actions...)
	}
	return p.Platform.RegisterNotificationCategory(category)
}
