package core

import "testing"

func TestRussian(t *testing.T) {
	for h, want := range map[string]bool{"www.gosuslugi.ru": true, "xn--80ak6aa92e.xn--p1ai": true, "sun9-1.userapi.com": true, "YA.RU.": true,
		"example.com": false, "ru": false, "notvk.com": false, "ru.wikipedia.org": false, "": false, "10.0.0.1": false} {
		if isRussian(h) != want {
			t.Error(h, !want)
		}
	}
}
