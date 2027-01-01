package main

import (
	"strings"
	"testing"
)

func TestAuthenticator(t *testing.T) {
	long := strings.Repeat("x", minToken)
	for _, c := range []struct {
		name, spec string
		dev, ok    bool
	}{
		{"no tokens", "", false, false},
		{"no tokens with -dev", "", true, true},
		{"good", "nephew-01:" + long + ", other:" + long, false, true},
		{"short token", "nephew-01:" + long[1:], false, false},
		{"short token with -dev", "nephew-01:abc", true, true},
		{"no board", ":" + long, false, false},
	} {
		if _, err := authenticator(c.dev, c.spec); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		} else if err != nil && strings.Contains(err.Error(), "xxx") {
			t.Errorf("%s: the error shows the token", c.name)
		}
	}
}
