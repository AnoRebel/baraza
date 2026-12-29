package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/labstack/echo/v5"
)

/*
How somebody chose to have their own chats look: a colour for each side's
messages, and what is behind them.

Kept on the account beside the three choices of appearance rather than among
them, so that saving one never touches the other. Nobody else is told any of it,
and an empty value means nothing was chosen there.
*/

type chatLook struct {
	// Mine and Others colour the messages of each side; a CSS colour or empty.
	Mine   string `json:"mine"`
	Others string `json:"others"`
	// Background is what is behind them: "colour", "pattern", "picture", or
	// empty for the ordinary ground.
	Background string `json:"background"`
	// Colour and Pattern are kept while something else is behind the chats, so
	// that going back to them finds them as they were.
	Colour  string `json:"colour"`
	Pattern string `json:"pattern"`
	// Strength is how clearly the picture shows, in percent.
	Strength int `json:"strength"`
	// Picture is where the picture is, or empty; ignored when set.
	Picture string `json:"picture"`
}

// chatLookLimit is far more than a look needs, and too little for a program to
// use somebody's account as storage.
const chatLookLimit = 4 << 10

// unchosenChatLook is what a look is read over, so that what it leaves out is
// as though it had never been chosen.
var unchosenChatLook = chatLook{Strength: 40}

var (
	chatBackgrounds = []string{"", "colour", "pattern", "picture"}
	chatPatterns    = []string{"", "dots", "lines", "waves", "weave"}
)

// check refuses a look with a value nothing would draw, naming where it is.
func (look chatLook) check() error {
	for _, colour := range []struct{ field, value string }{
		{"mine", look.Mine}, {"others", look.Others}, {"colour", look.Colour},
	} {
		if _, ok := parseColour(colour.value); !ok && colour.value != "" {
			return fmt.Errorf("%s: %q could not be read as a colour; use a hex value like #4f46e5, "+
				"or an oklch() colour", colour.field, colour.value)
		}
	}
	if !slices.Contains(chatBackgrounds, look.Background) {
		return fmt.Errorf("background: %q is not one; use colour, pattern or picture, or leave it empty", look.Background)
	}
	if !slices.Contains(chatPatterns, look.Pattern) {
		return fmt.Errorf("pattern: %q is not one; use dots, lines, waves or weave, or leave it empty", look.Pattern)
	}
	if look.Strength < 10 || look.Strength > 100 {
		return fmt.Errorf("strength: %d is not a whole number from 10 to 100", look.Strength)
	}
	return nil
}

// chatBackgroundURL is where a stored picture is served, from its storage key.
func chatBackgroundURL(key *string) string {
	if key == nil {
		return ""
	}
	return "/api/me/chat-background/" + (*key)[strings.LastIndex(*key, "/")+1:]
}

// chatLookNow is a kept look with where its picture is.
func (s *Server) chatLookNow(ctx context.Context, user dbgen.User) (chatLook, error) {
	row, err := s.queries.GetChatLook(ctx, user.ID)
	if err != nil {
		return chatLook{}, err
	}
	look := unchosenChatLook
	// What a newer or older version kept is read as far as it is understood:
	// a field unknown here is passed over, and one of another kind left unset.
	var otherKind *json.UnmarshalTypeError
	if err := json.Unmarshal(row.ChatLook, &look); err != nil && !errors.As(err, &otherKind) {
		return chatLook{}, fmt.Errorf("reading how somebody's chats look: %w", err)
	}
	look.Picture = chatBackgroundURL(row.ChatBackgroundKey)
	return look, nil
}

// handleGetChatLook reports what this person chose.
func (s *Server) handleGetChatLook(c *echo.Context) error {
	user, _ := currentUser(c)
	if err := (forAccount{From: c.QueryParam("from")}).refuse(user); err != nil {
		return err
	}
	look, err := s.chatLookNow(c.Request().Context(), user)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, look)
}

// handleSetChatLook records it, whole.
func (s *Server) handleSetChatLook(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	request := struct {
		forAccount
		chatLook
	}{chatLook: unchosenChatLook}
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, chatLookLimit)
	if err := c.Bind(&request); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "that is more than this holds")
		}
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	if err := request.refuse(user); err != nil {
		return err
	}
	request.Mine = strings.TrimSpace(request.Mine)
	request.Others = strings.TrimSpace(request.Others)
	request.Colour = strings.TrimSpace(request.Colour)
	request.Picture = ""
	if err := request.check(); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}

	kept, err := json.Marshal(request.chatLook)
	if err != nil {
		return err
	}
	changed, err := s.queries.SetChatLook(ctx, dbgen.SetChatLookParams{
		ID: user.ID, ChatLook: kept, NeedsPicture: request.Background == "picture",
	})
	if err != nil {
		return err
	}
	if changed == 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "background: there is no picture to show; send one first")
	}

	look, err := s.chatLookNow(ctx, user)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, look)
}

// handleSetChatBackground stores a new picture for behind this person's chats.
// Showing it is a choice of its own, made by saving the look.
func (s *Server) handleSetChatBackground(c *echo.Context) error {
	if s.attachments == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "this server cannot store pictures")
	}
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	body, err := pictureSent(c, attachments.MaxBackgroundBytes)
	if err != nil {
		return err
	}
	drawn, err := s.attachments.DrawBackground(ctx, body)
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, attachments.ErrAvatarTooLarge), errors.As(err, &tooBig):
		return pictureTooLarge(attachments.MaxBackgroundBytes)
	case errors.Is(err, attachments.ErrSourceTooLarge):
		return echo.NewHTTPError(http.StatusRequestEntityTooLarge,
			"the picture is too wide or too tall; make it smaller and try again")
	case errors.Is(err, attachments.ErrNotAnImage):
		return echo.NewHTTPError(http.StatusUnsupportedMediaType,
			"the picture must be a whole JPEG, PNG or WebP image that does not move")
	case err != nil:
		return attachmentError(err)
	}

	// The picture it replaces goes, so only what this one takes beyond that
	// needs room.
	before, err := s.queries.GetChatLook(ctx, user.ID)
	if err != nil {
		return err
	}
	size := int64(len(drawn.Data))
	adding := size
	if before.ChatBackgroundSize != nil {
		adding -= *before.ChatBackgroundSize
	}
	if adding > 0 {
		if err := s.withinPersonQuota(ctx, user.ID, adding); err != nil {
			return err
		}
		if err := s.withinStorageLimit(ctx, adding); err != nil {
			return err
		}
	}

	// From here to the end whether or not anybody is still waiting: a file
	// stored and not recorded would never be found again, nor erased.
	ctx = context.WithoutCancel(ctx)
	key, err := s.attachments.PutBackground(ctx, user.ID, drawn)
	if err != nil {
		return err
	}
	// Recording the new key is what queues the old picture for deletion.
	recorded, err := s.queries.SetChatBackground(ctx, dbgen.SetChatBackgroundParams{
		ID: user.ID, ChatBackgroundKey: &key, ChatBackgroundType: &drawn.ContentType, ChatBackgroundSize: &size,
	})
	if err != nil || recorded == 0 {
		return s.pictureNotRecorded(ctx, key, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"url": chatBackgroundURL(&key)})
}

// handleRemoveChatBackground goes back to a plain background.
func (s *Server) handleRemoveChatBackground(c *echo.Context) error {
	user, _ := currentUser(c)
	if err := (forAccount{From: c.QueryParam("from")}).refuse(user); err != nil {
		return err
	}
	if err := s.queries.RemoveChatBackground(c.Request().Context(), user.ID); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

// handleChatBackground serves the picture to its owner. To anybody else its
// address is answered as one there is nothing at.
func (s *Server) handleChatBackground(c *echo.Context) error {
	user, ok := currentUser(c)
	if !ok || s.attachments == nil {
		return echo.ErrNotFound
	}
	ctx := c.Request().Context()
	row, err := s.queries.GetChatLook(ctx, user.ID)
	if err != nil || row.ChatBackgroundKey == nil || row.ChatBackgroundType == nil ||
		!strings.HasSuffix(*row.ChatBackgroundKey, "/"+c.Param("token")) {
		return echo.ErrNotFound
	}

	body, err := s.attachments.OpenPicture(ctx, *row.ChatBackgroundKey)
	if err != nil {
		return echo.ErrNotFound
	}
	defer body.Close()

	header := c.Response().Header()
	// Kept for good, since a new picture is a new address, and only for whoever
	// has this session: the next person to sign in on the same browser is not
	// given it from what the browser kept.
	header.Set("Cache-Control", "private, max-age=31536000, immutable")
	header.Add(echo.HeaderVary, "Cookie, Authorization")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Type", *row.ChatBackgroundType)
	c.Response().WriteHeader(http.StatusOK)
	_, err = io.Copy(c.Response(), body)
	return err
}
