package web

import (
	"net/url"
	"testing"
	"time"
)

func TestAKeptFormIsTakenOnceByItsUserWithinTenMinutes(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	k := newKeptForms(func() time.Time { return now })
	k.put("s1", 7, url.Values{"label": {"one"}})
	if _, ok := k.take("s1", 8); ok {
		t.Fatal("another user took the form")
	}
	f, ok := k.take("s1", 7)
	if !ok || f.Get("label") != "one" {
		t.Fatalf("got %v, %v", f, ok)
	}
	if _, ok := k.take("s1", 7); ok {
		t.Fatal("a form was taken twice")
	}
	k.put("s2", 7, url.Values{})
	now = now.Add(10*time.Minute + time.Second)
	if _, ok := k.take("s2", 7); ok {
		t.Fatal("a form older than 10 minutes was taken")
	}
}

func TestAFifthKeptFormOfAUserDropsTheOldest(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	k := newKeptForms(func() time.Time { return now })
	for _, s := range []string{"a", "b", "c", "d", "e"} {
		k.put(s, 7, url.Values{})
		now = now.Add(time.Second)
	}
	k.put("other", 8, url.Values{})
	if _, ok := k.take("a", 7); ok {
		t.Fatal("the oldest of five stayed")
	}
	for _, s := range []string{"b", "c", "d", "e"} {
		if _, ok := k.take(s, 7); !ok {
			t.Fatalf("%s is gone", s)
		}
	}
	if _, ok := k.take("other", 8); !ok {
		t.Fatal("another user's form was dropped")
	}
}
