package api

import "testing"

const directRoom = "0197a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b@one.test"

// said is a message in a conversation, in a thread of it or not.
func said(room, address, thread string, mentions ...string) []byte {
	return messageFrame("juma@one.test", "hello", func(frame map[string]any) {
		frame["roomId"], frame["room"] = room, address
		payload, _ := frame["payload"].(map[string]any)
		if thread != "" {
			payload["threadRoot"] = thread
		}
		if len(mentions) > 0 {
			payload["mentions"] = mentions
		}
	})
}

// shows is whether a banner was raised for one message.
func shows(bridge *LiveBridge, spy *spyNotifier, server string, frame []byte) bool {
	before := spy.count()
	bridge.notify(server, frame)
	return spy.count() > before
}

/*
A banner is raised only for what somebody chose to hear of, as the server does
for a phone: nothing where it is muted, mentions and all.
*/
func TestABannerRespectsWhatWasChosenForAConversation(t *testing.T) {
	type heard struct{ said, mention, reply, direct bool }
	for name, c := range map[string]struct {
		choices *Choices
		want    heard
	}{
		"not known yet":    {nil, heard{mention: true, direct: true}},
		"mentions":         {&Choices{Rooms: map[string]Choice{"r": {Level: "mentions"}}}, heard{mention: true, direct: true}},
		"everything":       {&Choices{Rooms: map[string]Choice{"r": {Level: "all"}}}, heard{true, true, true, true}},
		"nothing":          {&Choices{Rooms: map[string]Choice{"r": {Level: "none"}}}, heard{}},
		"muted":            {&Choices{Rooms: map[string]Choice{"r": {Level: "all", Muted: true}}}, heard{}},
		"another is muted": {&Choices{Rooms: map[string]Choice{"other": {Muted: true}}}, heard{mention: true, direct: true}},
		"by default everything, and here mentions": {
			&Choices{Default: Choice{Level: "all"}, Rooms: map[string]Choice{"r": {Level: "mentions"}}},
			heard{mention: true, direct: true},
		},
		"by default nothing": {&Choices{Default: Choice{Level: "none"}}, heard{}},
	} {
		t.Run(name, func(t *testing.T) {
			service, spy := New(), &spyNotifier{}
			bridge := NewLiveBridge(service, func(string, ...any) bool { return true }, spy)
			service.SignedInAs("asha@one.test", "")
			if c.choices != nil {
				service.UseChoices("asha@one.test", *c.choices)
			}
			got := heard{
				said:    shows(bridge, spy, "", said("r", "general@one.test", "")),
				mention: shows(bridge, spy, "", said("r", "general@one.test", "$t", "asha")),
				reply:   shows(bridge, spy, "", said("r", "general@one.test", "$t")),
				direct:  shows(bridge, spy, "", said("r", directRoom, "")),
			}
			if got != c.want {
				t.Errorf("shown were %+v, want %+v", got, c.want)
			}
		})
	}
}

// What was chosen is one person's, at one baraza, and as it is now.
func TestTheChoicesAreThoseOfWhoIsHereNow(t *testing.T) {
	const server, other = "https://one.test", "https://two.test"
	everything := Choices{Default: Choice{Level: "all"}}
	for name, c := range map[string]struct {
		then func(*testing.T, *Service)
		want bool
		at   string
	}{
		"nothing changed": {func(*testing.T, *Service) {}, true, server},
		"they changed": {func(_ *testing.T, s *Service) {
			s.UseChoices("asha@one.test", Choices{Default: everything.Default, Rooms: map[string]Choice{"r": {Muted: true}}})
		}, false, server},
		"signed out": {func(_ *testing.T, s *Service) {
			s.signingOut(server)
			s.SignedInAs("asha@one.test", "")
		}, false, server},
		"the session ended": {func(_ *testing.T, s *Service) {
			s.SignedOut("")
			s.SignedInAs("asha@one.test", "")
		}, false, server},
		"somebody else signed in": {func(_ *testing.T, s *Service) { s.SignedInAs("neema@one.test", "") }, false, server},
		"been to another baraza": {func(t *testing.T, s *Service) {
			mustUse(t, s, other)
			mustUse(t, s, server)
		}, false, server},
		"of the baraza before, and heard of late": {func(t *testing.T, s *Service) {
			mustUse(t, s, other)
			s.SignedInAs("asha@two.test", "")
			s.UseChoices("asha@two.test", everything)
			s.UseChoices("asha@one.test", Choices{Default: Choice{Level: "none"}})
		}, true, other},
	} {
		t.Run(name, func(t *testing.T) {
			service, spy := New(), &spyNotifier{}
			bridge := NewLiveBridge(service, func(string, ...any) bool { return true }, spy)
			mustUse(t, service, server)
			service.SignedInAs("asha@one.test", "")
			service.UseChoices("asha@one.test", everything)
			c.then(t, service)
			if got := shows(bridge, spy, c.at, said("r", "general@one.test", "")); got != c.want {
				t.Errorf("shown is %v, want %v", got, c.want)
			}
		})
	}
}
