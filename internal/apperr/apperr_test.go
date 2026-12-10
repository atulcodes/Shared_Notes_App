package apperr

import (
	"fmt"
	"testing"
)

func TestAsUnwraps(t *testing.T) {
	base := New(NotFound, "note not found")
	wrapped := fmt.Errorf("loading: %w", base)
	e, ok := As(wrapped)
	if !ok || e != base || !IsKind(wrapped, NotFound) || IsKind(wrapped, Forbidden) {
		t.Fatal("As/IsKind must see through wrapping")
	}
	if _, ok := As(fmt.Errorf("plain")); ok {
		t.Fatal("plain errors are not application errors")
	}
}
