package auth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// fakeUsernames behaves like the store: it reports which candidates exist.
type fakeUsernames struct {
	taken map[string]bool
	err   error
	calls int
}

func (f *fakeUsernames) TakenUsernames(_ context.Context, cs []string) (map[string]bool, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]bool{}
	for _, c := range cs {
		if f.taken[c] {
			out[c] = true
		}
	}
	return out, nil
}

func checker(taken ...string) (*UsernameChecker, *fakeUsernames) {
	f := &fakeUsernames{taken: map[string]bool{}}
	for _, t := range taken {
		f.taken[t] = true
	}
	return &UsernameChecker{Store: f}, f
}

func TestUsernameAvailable(t *testing.T) {
	c, _ := checker("someone")
	res, err := c.Check(context.Background(), "  Atul.B ")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Available || res.Username != "atul.b" || res.Reason != "" || len(res.Suggestions) != 0 {
		t.Fatalf("got %+v", res)
	}
	if !strings.Contains(res.Message, "@atul.b") {
		t.Fatalf("message %q should name the normalized username", res.Message)
	}
}

func TestUsernameTakenSuggestsOnlyFreeNames(t *testing.T) {
	c, _ := checker("atul", "atul_notes", "atul.in")
	res, err := c.Check(context.Background(), "ATUL")
	if err != nil {
		t.Fatal(err)
	}
	if res.Available || res.Reason != UsernameTaken {
		t.Fatalf("got %+v", res)
	}
	if want := []string{"atul1", "atul2", "atul3"}; !slices.Equal(res.Suggestions, want) {
		t.Fatalf("suggestions %v, want %v", res.Suggestions, want)
	}
}

func TestUsernameSuggestionsFitTheLengthLimit(t *testing.T) {
	long := strings.Repeat("a", 32)
	c, _ := checker(long)
	res, err := c.Check(context.Background(), long)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Suggestions) != maxSuggestions {
		t.Fatalf("want %d suggestions, got %v", maxSuggestions, res.Suggestions)
	}
	for _, s := range res.Suggestions {
		if ValidateUsername(s) != nil || s == long {
			t.Fatalf("bad suggestion %q", s)
		}
	}
}

func TestUsernameInvalidNeedsNoLookup(t *testing.T) {
	cases := map[string]string{
		"":                      "Choose",
		"ab":                    "at least 3",
		"_atul":                 "Start with",
		"atul b":                "a–z",
		"अतुल":                  "a–z",
		"a@b":                   "a–z",
		strings.Repeat("x", 33): "at most 32",
	}
	for in, want := range cases {
		c, f := checker()
		res, err := c.Check(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if res.Available || res.Reason != UsernameInvalid || !strings.Contains(res.Message, want) {
			t.Errorf("%q: got %+v, want message containing %q", in, res, want)
		}
		if f.calls != 0 {
			t.Errorf("%q: invalid usernames shouldn't hit the store", in)
		}
	}
}

func TestUsernameCheckStoreError(t *testing.T) {
	c, f := checker()
	f.err = errors.New("db down")
	if _, err := c.Check(context.Background(), "atul"); err == nil {
		t.Fatal("want the store error")
	}
}
