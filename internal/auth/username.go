package auth

import (
	"context"
	"log/slog"

	"github.com/atulcodes/Shared_Notes_App/internal/logging"
)

// UsernameStore is the persistence UsernameChecker needs.
type UsernameStore interface {
	// TakenUsernames returns which of the (normalized) candidates already
	// belong to an account, activated or not.
	TakenUsernames(ctx context.Context, candidates []string) (map[string]bool, error)
}

// UsernameCheck is the answer to "can I register this username?".
type UsernameCheck struct {
	Username    string   `json:"username"`         // normalized: what would be registered
	Available   bool     `json:"available"`        //
	Reason      string   `json:"reason,omitempty"` // "invalid" or "taken" when not available
	Message     string   `json:"message"`          // friendly text for the form
	Suggestions []string `json:"suggestions,omitempty"`
}

// Reasons a username can't be registered.
const (
	UsernameInvalid = "invalid"
	UsernameTaken   = "taken"
)

// maxSuggestions is how many free alternatives a taken username offers.
const maxSuggestions = 3

// suggestionSuffixes are tried in order to build alternatives to a taken
// username; each result is checked, so only free ones are offered.
var suggestionSuffixes = []string{"_notes", "1", ".in", "2", "3", "7", "_writes", "21", "99", "_hq", "42", "2go"}

// UsernameChecker tells the registration form, as the user types, whether
// a username is valid and free, and suggests free alternatives when it's
// taken. Usernames are public (they are how notes are shared), so saying
// one exists reveals nothing that sharing or registering doesn't.
type UsernameChecker struct {
	Store UsernameStore
	Log   *slog.Logger
}

// Check normalizes raw and reports whether it can be registered.
func (c *UsernameChecker) Check(ctx context.Context, raw string) (UsernameCheck, error) {
	res := UsernameCheck{Username: NormalizeUsername(raw)}
	if msg := usernameProblem(res.Username); msg != "" {
		res.Reason, res.Message = UsernameInvalid, msg
		logging.Or(c.Log).DebugContext(ctx, "username checked", "available", false, "reason", res.Reason)
		return res, nil
	}
	candidates := append([]string{res.Username}, suggestionCandidates(res.Username)...)
	taken, err := c.Store.TakenUsernames(ctx, candidates)
	if err != nil {
		return UsernameCheck{}, err
	}
	if !taken[res.Username] {
		res.Available, res.Message = true, "@"+res.Username+" is available"
	} else {
		res.Reason, res.Message = UsernameTaken, "@"+res.Username+" is already taken"
		for _, s := range candidates[1:] {
			if !taken[s] && len(res.Suggestions) < maxSuggestions {
				res.Suggestions = append(res.Suggestions, s)
			}
		}
	}
	logging.Or(c.Log).DebugContext(ctx, "username checked", "available", res.Available, "reason", res.Reason)
	return res, nil
}

// suggestionCandidates builds valid, distinct alternatives to u, trimming
// u so each fits the 32-character limit.
func suggestionCandidates(u string) []string {
	seen := map[string]bool{u: true}
	var out []string
	for _, suf := range suggestionSuffixes {
		base := u
		if n := maxUsernameLen - len(suf); len(base) > n {
			base = base[:n]
		}
		s := base + suf
		if !seen[s] && usernameProblem(s) == "" {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
