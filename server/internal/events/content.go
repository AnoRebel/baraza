package events

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
)

/*
ReadContent decodes an event's content, matching each key exactly.

encoding/json also takes a key that differs only in case, and lets the last one
win. The database and the clients take the exact key alone, so content written
elsewhere could say one thing to a decision made here and another to everybody
reading it. In every other way this decodes as encoding/json does.
*/
func ReadContent(content []byte, into any) error {
	return jsonv2.Unmarshal(content, into, json.DefaultOptionsV1(), jsonv2.MatchCaseInsensitiveNames(false))
}
