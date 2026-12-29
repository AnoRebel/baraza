package config_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/config"
)

func TestTrustedProxies(t *testing.T) {
	const loopback, private = "127.0.0.0/8 ::1/128", "10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 fc00::/7"
	for value, want := range map[string]string{
		"unset":                          loopback,
		"":                               "",
		" ":                              "",
		"none":                           "",
		"loopback":                       loopback,
		"Private":                        private,
		"loopback, private,":             loopback + " " + private,
		"203.0.113.7, 198.51.100.9/24":   "203.0.113.7/32 198.51.100.0/24",
		"2001:db8::/32,::1":              "2001:db8::/32 ::1/128",
		"none, loopback":                 "problem",
		"proxy.example.org":              "problem",
		"10.0.0.0/33":                    "problem",
		"203.0.113.7:8080":               "problem",
		"fe80::1%eth0":                   "problem",
		"::ffff:10.0.0.1":                "problem",
		"0.0.0.0/0":                      "problem",
		"::/0":                           "problem",
		"loopback 10.0.0.1":              "problem",
		"loopback, 10.0.0.1, unreadable": "problem",
	} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("BARAZA_DATABASE_URL", validDatabaseURL)
			if value != "unset" {
				t.Setenv("BARAZA_TRUSTED_PROXIES", value)
			}
			cfg, err := config.Load("")
			if want == "problem" {
				if err == nil || !strings.Contains(err.Error(), "trusted_proxies") {
					t.Fatalf("answered %v", err)
				}
				t.Log(err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			ranges, err := config.ProxyRanges(cfg.Server.TrustedProxies)
			if got := strings.Trim(fmt.Sprint(ranges), "[]"); err != nil || got != want {
				t.Errorf("trusts %q (%v), want %q", got, err, want)
			}
		})
	}
}
