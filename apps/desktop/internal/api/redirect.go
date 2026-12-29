package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Leads is where a server's address leads, when nothing was sent on there.
type Leads struct {
	// The host that was asked.
	From string `json:"from"`
	// The address it leads to.
	To string `json:"to"`
	// Whether it is one this client will not use, so that it is of no use to
	// add it instead.
	Exposed bool `json:"exposed"`
}

func (l *Leads) Error() string { return fmt.Sprintf("%s leads to %s", l.From, l.To) }

var errGoesRound = errors.New("stopped after 10 redirects")

/*
mayFollow is the rule for a request that is sent on: what ParseAddress promises
of an address holds for wherever it leads too.

Nothing goes from https to anything else. And only reading goes on to another
address, as a file does that is kept somewhere else: what is sent, a password or
a message, is for the server somebody chose. Which session goes along is the
jar's to say, and that is none. Nor is another address told which one led there:
there may be a secret in it.

Every client that asks a server for anything has it.
*/
func mayFollow(next *http.Request, via []*http.Request) error {
	first, last := via[0], via[len(via)-1]
	if len(via) >= 10 {
		return errGoesRound
	}
	reading := first.Method == http.MethodGet || first.Method == http.MethodHead
	if last.URL.Scheme == "https" && next.URL.Scheme != "https" ||
		!reading && originOf(next.URL) != originOf(first.URL) {
		return leadsTo(first.URL, next.URL)
	}
	if originOf(next.URL) != originOf(last.URL) {
		next.Header.Del("Referer")
	}
	return nil
}

// mayFollowHome is for a live connection, which is opened by reading and then
// carries what is written as well.
func mayFollowHome(next *http.Request, via []*http.Request) error {
	if originOf(next.URL) != originOf(via[0].URL) {
		return leadsTo(via[0].URL, next.URL)
	}
	return mayFollow(next, via)
}

func leadsTo(from, to *url.URL) *Leads {
	address := originOf(to)
	_, err := ParseAddress(address)
	_, host, _ := strings.Cut(originOf(from), "://")
	return &Leads{From: host, To: address, Exposed: err != nil}
}
