package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/identity"
)

/*
handleFindPerson answers whose a username is, for the page a person's code
leads to.

It tells nobody more than people search does, because people search is what
decides: the name only says whom to look for, and whoever search does not find
is answered as a name nobody ever had. The search is made for such a name too,
so that how long the answer takes says nothing either.

A name somebody gave up leads to them for as long as nobody else has it, as
everywhere else a person is named, so a printed code outlives a change of
username.
*/
func (s *Server) handleFindPerson(c *echo.Context) error {
	reader, _ := currentUser(c)
	ctx := c.Request().Context()

	if s.search == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "search is not available")
	}

	// One allowance with asking whether a name is free, which is the same
	// question: enough for following codes, and not for walking through names.
	decision, err := s.limiter.Allow(ctx, "username-check:"+reader.ID.String(), usernameChecks)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return retryAfter(c, decision.RetryAfter)
	}

	nobody := echo.NewHTTPError(http.StatusNotFound, "no such person")
	name := c.Param("username")
	// What the database would refuse to read is nobody's name.
	if !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return nobody
	}

	person, err := s.identity.UserByUsername(ctx, name)
	switch {
	case err == nil:
		name = person.Username
	case !errors.Is(err, identity.ErrUserNotFound):
		return err
	}

	// An exact username comes first, so the first is them or they are not found.
	found, err := s.search.People(ctx, name, 1)
	if err != nil {
		return err
	}
	if len(found) == 0 || found[0].ID != person.ID {
		return nobody
	}
	return c.JSON(http.StatusOK, s.personHit(found[0]))
}
