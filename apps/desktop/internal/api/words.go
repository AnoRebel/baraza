package api

import (
	"errors"
	"strconv"
	"strings"
	"sync"
)

/*
BannerWords are what the desktop's banners say around the names in them, in
the language the person reads the interface in.

The webview has the translations and Go raises the banners, so the webview
hands the words over. Each is a template: {name}, {room}, {count} and
{version} are filled in here. Anything left empty keeps the English it replaces, which is
also what a banner says before the webview has spoken at all.
*/
type BannerWords struct {
	Calling         string `json:"calling"`
	DirectCall      string `json:"directCall"`
	Conference      string `json:"conference"`
	InChannel       string `json:"inChannel"`
	StartingSoon    string `json:"startingSoon"`
	StartsTomorrow  string `json:"startsTomorrow"`
	StartsInHour    string `json:"startsInHour"`
	StartsInHours   string `json:"startsInHours"`
	StartsInMinute  string `json:"startsInMinute"`
	StartsInMinutes string `json:"startsInMinutes"`
	UpdateReady     string `json:"updateReady,omitempty"`

	// A reply from a banner that was not sent, and one that may not have been,
	// each with what to do about it.
	ReplyNotSent      string `json:"replyNotSent"`
	OpenToTryAgain    string `json:"openToTryAgain"`
	ReplyMaybeNotSent string `json:"replyMaybeNotSent"`
	CheckConversation string `json:"checkConversation"`
	SignedOut         string `json:"signedOut"`

	// A message that could not be marked as read from its banner.
	NotMarkedRead string `json:"notMarkedRead"`
	OpenToRead    string `json:"openToRead"`

	// What a message says in place of its words, while those are hidden. Left
	// empty it has no English: the banner is only who wrote.
	HiddenMessage string `json:"hiddenMessage"`

	// How many messages one stands for, around the rest of its title.
	Missed string `json:"missed"`
}

var englishBanners = BannerWords{
	Calling:         "{name} is calling",
	DirectCall:      "A direct call",
	Conference:      "Invites you to join a conference call",
	InChannel:       "In #{room}",
	StartingSoon:    "Starting soon",
	StartsTomorrow:  "Starts tomorrow",
	StartsInHour:    "Starts in an hour",
	StartsInHours:   "Starts in {count} hours",
	StartsInMinute:  "Starts in a minute",
	StartsInMinutes: "Starts in {count} minutes",
	UpdateReady:     "Baraza {version} is ready",

	ReplyNotSent:      "Your reply wasn't sent",
	OpenToTryAgain:    "Open the conversation to try again",
	ReplyMaybeNotSent: "Your reply may not have been sent",
	CheckConversation: "Check the conversation",
	SignedOut:         "You are signed out",

	NotMarkedRead: "The message wasn't marked as read",
	OpenToRead:    "Open the conversation to read it",

	Missed: "{name} — {count} new",
}

type bannerWords struct {
	mu    sync.RWMutex
	words BannerWords
}

// UseBannerWords takes the banners' words in the interface's language.
func (s *Service) UseBannerWords(words BannerWords) {
	s.words.mu.Lock()
	defer s.words.mu.Unlock()
	s.words.words = words
}

// banner fills in one template, falling back to English where none was given.
func (s *Service) banner(pick func(BannerWords) string, values map[string]string) string {
	s.words.mu.RLock()
	template := pick(s.words.words)
	s.words.mu.RUnlock()
	if strings.TrimSpace(template) == "" {
		template = pick(englishBanners)
	}
	for key, value := range values {
		template = strings.ReplaceAll(template, "{"+key+"}", value)
	}
	return template
}

// startsIn is a reminder's body, from the minutes left until the event.
func (s *Service) startsIn(minutes int) string {
	switch {
	case minutes >= 1440:
		return s.banner(func(w BannerWords) string { return w.StartsTomorrow }, nil)
	case minutes >= 120:
		return s.banner(func(w BannerWords) string { return w.StartsInHours },
			map[string]string{"count": strconv.Itoa(minutes / 60)})
	case minutes >= 60:
		return s.banner(func(w BannerWords) string { return w.StartsInHour }, nil)
	case minutes > 1:
		return s.banner(func(w BannerWords) string { return w.StartsInMinutes },
			map[string]string{"count": strconv.Itoa(minutes)})
	case minutes == 1:
		return s.banner(func(w BannerWords) string { return w.StartsInMinute }, nil)
	}
	return s.banner(func(w BannerWords) string { return w.StartingSoon }, nil)
}

/*
UpdateReady is what the banner says when a new version is there to be had.

A function rather than a method, so that it is not bound: the window has the
version and its own words for it. A last part of zero is left out, as people
say it: 0.3 for 0.3.0.
*/
func UpdateReady(s *Service, version string) string {
	if strings.Count(version, ".") == 2 {
		version = strings.TrimSuffix(version, ".0")
	}
	return s.banner(func(w BannerWords) string { return w.UpdateReady },
		map[string]string{"version": version})
}

// NotMarkedRead is what the banner says about a message that a baraza could not
// mark as read. A function for the reason UpdateReady is.
func NotMarkedRead(s *Service) (string, string) {
	return s.banner(func(w BannerWords) string { return w.NotMarkedRead }, nil),
		s.banner(func(w BannerWords) string { return w.OpenToRead }, nil)
}

// NotSent is what the banner about an answer that failed says: a title, and
// what to do. A function for the reason UpdateReady is.
func NotSent(s *Service, err error) (string, string) {
	title, body := func(w BannerWords) string { return w.ReplyNotSent },
		func(w BannerWords) string { return w.OpenToTryAgain }
	if errors.Is(err, ErrMaybeSent) {
		title, body = func(w BannerWords) string { return w.ReplyMaybeNotSent },
			func(w BannerWords) string { return w.CheckConversation }
	}
	if errors.Is(err, ErrSignedOut) {
		// Nothing was kept, so there is nothing to open it for.
		body = func(w BannerWords) string { return w.SignedOut }
	}
	return s.banner(title, nil), s.banner(body, nil)
}
