package collab

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

type fakeStore struct {
	mu       sync.Mutex
	seq      int64
	snap     []byte
	snapSeq  int64
	updates  []store.Update
	appendFn func() error
	editors  []int64 // author of each appended update, in order
}

func (f *fakeStore) LoadDoc(ctx context.Context, id string) ([]byte, int64, []store.Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, f.snapSeq, append([]store.Update(nil), f.updates...), nil
}

func (f *fakeStore) AppendUpdate(ctx context.Context, id string, userID int64, data []byte) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.appendFn != nil {
		if err := f.appendFn(); err != nil {
			return 0, err
		}
	}
	f.seq++
	f.updates = append(f.updates, store.Update{Seq: f.seq, Data: data})
	f.editors = append(f.editors, userID)
	return f.seq, nil
}

func (f *fakeStore) SaveSnapshot(ctx context.Context, id string, seq int64, ydoc []byte, title, content string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if seq < f.snapSeq {
		return false, nil
	}
	f.snap, f.snapSeq = ydoc, seq
	kept := f.updates[:0]
	for _, u := range f.updates {
		if u.Seq > seq {
			kept = append(kept, u)
		}
	}
	f.updates = kept
	return true, nil
}

func newTestManager(fs *fakeStore, max int) *Manager {
	return NewManager(fs, max, nil)
}

func user(id int64) store.User { return store.User{ID: id, Name: fmt.Sprintf("u%d", id)} }

// drain returns the binary frames (type, seq) currently queued for c, skipping JSON.
func drain(c *Client) (out [][2]int64) {
	for {
		select {
		case f := <-c.Send:
			if !f.Text {
				out = append(out, [2]int64{int64(f.Data[0]), int64(binary.BigEndian.Uint64(f.Data[1:9]))})
			}
		default:
			return out
		}
	}
}

func TestUpdatesAreAckedAndBroadcastInOrder(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	a, b := NewClient(user(1), true), NewClient(user(2), true)
	ha, err := m.Join(ctx, "n", a)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := m.Join(ctx, "n", b)
	if err != nil {
		t.Fatal(err)
	}
	if ha != hb {
		t.Fatal("clients of the same note must share a hub")
	}
	drain(a)
	drain(b)

	for i := 0; i < 3; i++ {
		if err := ha.ApplyUpdate(ctx, a, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := drain(a); fmt.Sprint(got) != "[[3 1] [3 2] [3 3]]" {
		t.Fatalf("sender should get acks 1..3, got %v", got)
	}
	if got := drain(b); fmt.Sprint(got) != "[[2 1] [2 2] [2 3]]" {
		t.Fatalf("peer should get updates 1..3, got %v", got)
	}
}

func TestJoinSendsSnapshotThenPendingUpdatesThenSynced(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{snap: []byte("S"), snapSeq: 5, seq: 7,
		updates: []store.Update{{Seq: 6, Data: []byte("a")}, {Seq: 7, Data: []byte("b")}}}
	m := newTestManager(fs, 10)
	c := NewClient(user(1), true)
	if _, err := m.Join(ctx, "n", c); err != nil {
		t.Fatal(err)
	}
	if len(c.Initial) != 4 {
		t.Fatalf("want 4 initial frames, got %d", len(c.Initial))
	}
	if c.Initial[0].Data[0] != MsgSnapshot || c.Initial[1].Data[0] != MsgUpdate || c.Initial[2].Data[0] != MsgUpdate {
		t.Fatal("wrong initial frame order")
	}
	var synced struct {
		Type string
		Seq  int64
	}
	json.Unmarshal(c.Initial[3].Data, &synced)
	if synced.Type != "synced" || synced.Seq != 7 {
		t.Fatalf("bad synced frame %s", c.Initial[3].Data)
	}
}

func TestEditorLimit(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	for i := int64(1); i <= 10; i++ {
		if _, err := m.Join(ctx, "n", NewClient(user(i), true)); err != nil {
			t.Fatalf("user %d: %v", i, err)
		}
	}
	if _, err := m.Join(ctx, "n", NewClient(user(11), true)); !errors.Is(err, ErrNoteFull) {
		t.Fatalf("11th distinct user should be rejected, got %v", err)
	}
	// A second tab of someone already editing is fine.
	if _, err := m.Join(ctx, "n", NewClient(user(3), true)); err != nil {
		t.Fatalf("second tab: %v", err)
	}
	// Other notes are unaffected.
	if _, err := m.Join(ctx, "other", NewClient(user(11), true)); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotCompactsCoveredUpdates(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{}
	m := newTestManager(fs, 10)
	c := NewClient(user(1), true)
	h, _ := m.Join(ctx, "n", c)
	for i := 0; i < 5; i++ {
		h.ApplyUpdate(ctx, c, []byte{byte(i)})
	}
	if err := h.ApplySnapshot(ctx, c, 3, []byte("state"), "t", "c"); err != nil {
		t.Fatal(err)
	}
	if h.PendingUpdates() != 2 || len(fs.updates) != 2 || fs.snapSeq != 3 {
		t.Fatalf("expected updates 4,5 to remain; hub=%d store=%d snapSeq=%d", h.PendingUpdates(), len(fs.updates), fs.snapSeq)
	}
	if err := h.ApplySnapshot(ctx, c, 99, []byte("x"), "", ""); !errors.Is(err, ErrStaleSeq) {
		t.Fatalf("snapshot beyond last seq must be rejected, got %v", err)
	}
	if err := h.ApplySnapshot(ctx, c, 1, []byte("old"), "", ""); err != nil || string(fs.snap) != "state" {
		t.Fatal("older snapshot must be ignored")
	}
}

func TestHubReleasedWhenLastClientLeaves(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	a, b := NewClient(user(1), true), NewClient(user(2), true)
	h, _ := m.Join(ctx, "n", a)
	m.Join(ctx, "n", b)
	h.Leave(a)
	if m.ActiveHubs() != 1 {
		t.Fatal("hub should stay while someone is connected")
	}
	h.Leave(b)
	if m.ActiveHubs() != 0 {
		t.Fatal("hub should be released")
	}
	if h2, _ := m.Join(ctx, "n", NewClient(user(1), true)); h2 == h {
		t.Fatal("a released hub must not be reused")
	}
}

func TestKickOnlyAffectsTargetUser(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	a, b := NewClient(user(1), true), NewClient(user(2), true)
	m.Join(ctx, "n", a)
	m.Join(ctx, "n", b)
	m.Kick("n", 2, "revoked")
	select {
	case <-b.Done:
	default:
		t.Fatal("user 2 should be kicked")
	}
	select {
	case <-a.Done:
		t.Fatal("user 1 must not be kicked")
	default:
	}
	if b.Reason() != "revoked" {
		t.Fatalf("reason = %q", b.Reason())
	}
}

func TestFailedWriteIsNotBroadcast(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{appendFn: func() error { return errors.New("db down") }}
	m := newTestManager(fs, 10)
	a, b := NewClient(user(1), true), NewClient(user(2), true)
	h, _ := m.Join(ctx, "n", a)
	m.Join(ctx, "n", b)
	drain(b)
	if err := h.ApplyUpdate(ctx, a, []byte("x")); err == nil {
		t.Fatal("expected error")
	}
	if got := drain(b); len(got) != 0 {
		t.Fatalf("nothing should be broadcast, got %v", got)
	}
}

func TestConcurrentEditorsSeeIdenticalOrder(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	clients := make([]*Client, 10)
	var h *Hub
	for i := range clients {
		clients[i] = NewClient(user(int64(i+1)), true)
		clients[i].Send = make(chan Frame, 10000)
		h, _ = m.Join(ctx, "n", clients[i])
	}
	for _, c := range clients {
		drain(c)
	}
	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Add(1)
		go func(c *Client) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				h.ApplyUpdate(ctx, c, []byte{1})
			}
		}(c)
	}
	wg.Wait()
	for i, c := range clients {
		frames := drain(c)
		if len(frames) != 500 {
			t.Fatalf("client %d got %d frames, want 500", i, len(frames))
		}
		for j, f := range frames {
			if f[1] != int64(j+1) {
				t.Fatalf("client %d frame %d has seq %d: out of order", i, j, f[1])
			}
		}
	}
}

func TestNotesWithUser(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	m.Join(ctx, "a", NewClient(user(1), true))
	m.Join(ctx, "b", NewClient(user(1), true))
	m.Join(ctx, "b", NewClient(user(2), true))
	m.Join(ctx, "c", NewClient(user(2), true))
	got := m.NotesWithUser(1)
	sort.Strings(got)
	if fmt.Sprint(got) != "[a b]" {
		t.Fatalf("got %v", got)
	}
	if len(m.NotesWithUser(3)) != 0 {
		t.Fatal("user 3 is not connected anywhere")
	}
}

func TestDisconnectUser(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(&fakeStore{}, 10)
	a1, a2, b := NewClient(user(1), true), NewClient(user(1), true), NewClient(user(2), true)
	m.Join(ctx, "x", a1)
	m.Join(ctx, "y", a2)
	m.Join(ctx, "x", b)
	m.DisconnectUser(1, "bye")
	for _, c := range []*Client{a1, a2} {
		select {
		case <-c.Done:
		default:
			t.Fatal("all of user 1's connections must close")
		}
	}
	select {
	case <-b.Done:
		t.Fatal("user 2 must stay connected")
	default:
	}
}

func TestViewersCannotChangeTheNote(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{}
	m := newTestManager(fs, 10)
	editor, viewer := NewClient(user(1), true), NewClient(user(2), false)
	h, _ := m.Join(ctx, "n", editor)
	m.Join(ctx, "n", viewer)
	drain(editor)
	drain(viewer)

	if err := h.ApplyUpdate(ctx, viewer, []byte("x")); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("viewer update: want ErrReadOnly, got %v", err)
	}
	if err := h.ApplyUpdate(ctx, editor, []byte("y")); err != nil {
		t.Fatal(err)
	}
	if err := h.ApplySnapshot(ctx, viewer, 1, []byte("forged"), "t", "c"); !errors.Is(err, ErrReadOnly) || fs.snap != nil {
		t.Fatalf("viewer snapshot: want ErrReadOnly and nothing stored, got %v", err)
	}
	if got := drain(viewer); fmt.Sprint(got) != "[[2 1]]" {
		t.Fatalf("viewer should still receive edits live, got %v", got)
	}

	// Promote the viewer while connected: told in place, then may edit.
	m.SetCanEdit("n", 2, true)
	f := <-viewer.Send
	if !f.Text || string(f.Data) != `{"canEdit":true,"type":"access"}` {
		t.Fatalf("want access frame, got %q", f.Data)
	}
	if err := h.ApplyUpdate(ctx, viewer, []byte("z")); err != nil {
		t.Fatalf("promoted viewer: %v", err)
	}
}

// frames returns everything queued for c, as "u<seq>" for updates,
// "a<seq>" for acks and "edited:<user id>" for edited frames.
func frames(c *Client) (out []string) {
	for {
		select {
		case f := <-c.Send:
			out = append(out, describe(f))
		default:
			return out
		}
	}
}

func describe(f Frame) string {
	if !f.Text {
		kind := map[byte]string{MsgSnapshot: "s", MsgUpdate: "u", MsgAck: "a"}[f.Data[0]]
		return fmt.Sprintf("%s%d", kind, binary.BigEndian.Uint64(f.Data[1:9]))
	}
	var m struct {
		Type string
		User struct{ ID int64 }
	}
	json.Unmarshal(f.Data, &m)
	if m.Type == "edited" {
		return fmt.Sprintf("edited:%d", m.User.ID)
	}
	return m.Type
}

func TestEditsRecordTheirAuthorAndAnnounceEditorChanges(t *testing.T) {
	ctx := context.Background()
	fs := &fakeStore{}
	m := newTestManager(fs, 10)
	a, b, watcher := NewClient(user(1), true), NewClient(user(2), true), NewClient(user(3), false)
	h, _ := m.Join(ctx, "n", a)
	m.Join(ctx, "n", b)
	m.Join(ctx, "n", watcher)
	frames(a)
	frames(b)
	frames(watcher)

	for _, step := range []struct{ c *Client }{{a}, {a}, {b}, {a}} {
		if err := h.ApplyUpdate(ctx, step.c, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(fs.editors) != "[1 1 2 1]" {
		t.Fatalf("store should record each update's author, got %v", fs.editors)
	}
	// Announced only when the editor changes, and before their update.
	want := "[edited:1 u1 u2 edited:2 u3 edited:1 u4]"
	if got := fmt.Sprint(frames(watcher)); got != want {
		t.Fatalf("watcher got %s, want %s", got, want)
	}
	// The sender is never told about its own edits.
	if got := fmt.Sprint(frames(a)); got != "[a1 a2 edited:2 u3 a4]" {
		t.Fatalf("a got %s", got)
	}

	// Someone joining later learns the current editor before "synced".
	late := NewClient(user(4), true)
	m.Join(ctx, "n", late)
	var initial []string
	for _, f := range late.Initial {
		initial = append(initial, describe(f))
	}
	if got := fmt.Sprint(initial); got != "[u1 u2 u3 u4 edited:1 synced]" {
		t.Fatalf("late joiner got %s", got)
	}
}
