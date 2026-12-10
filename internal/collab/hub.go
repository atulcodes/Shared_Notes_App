// Package collab implements real-time collaborative editing of a note.
//
// Clients edit a Yjs (CRDT) document in the browser. The server never
// interprets Yjs data: it orders, persists and fans out opaque updates.
// Every update gets a monotonically increasing sequence number (its DB id).
// Clients periodically send a compacted snapshot "covering" all updates up to a
// sequence number they have seen; the server stores it and drops the covered
// updates. Because Yjs updates are idempotent and commutative, replaying any
// update that is also contained in a snapshot is harmless.
package collab

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// Binary frame types: [type:1][seq:8 big-endian][payload].
const (
	MsgSnapshot byte = 1 // server->client: compacted state, seq = covered seq
	MsgUpdate   byte = 2 // both ways: a Yjs update (client->server has no seq)
	MsgAck      byte = 3 // server->client: your update was stored as seq
)

const maxConnsPerUser = 3

var (
	ErrNoteFull     = errors.New("too many people are editing this note right now")
	ErrTooManyConns = errors.New("too many open tabs for this note")
	ErrStaleSeq     = errors.New("snapshot sequence is ahead of the server")
	ErrReadOnly     = errors.New("you can view this note but not edit it")
)

// Frame is one outgoing WebSocket message.
type Frame struct {
	Text bool
	Data []byte
}

// Client is one WebSocket connection to a note.
type Client struct {
	User    store.User
	Initial []Frame       // full state at join time, written before Send
	Send    chan Frame    // buffered; the connection's writer drains it
	Done    chan struct{} // closed by the hub when the client must disconnect

	canEdit   atomic.Bool // false for viewers: their updates and snapshots are refused
	closeOnce sync.Once
	reason    string
}

// NewClient creates a connection for u; canEdit is false for view-only access.
func NewClient(u store.User, canEdit bool) *Client {
	c := &Client{User: u, Send: make(chan Frame, 256), Done: make(chan struct{})}
	c.canEdit.Store(canEdit)
	return c
}

// CanEdit reports whether the client may currently change the note.
func (c *Client) CanEdit() bool { return c.canEdit.Load() }

// Reason explains why the hub disconnected the client (empty if it didn't).
func (c *Client) Reason() string { return c.reason }

func (c *Client) kick(reason string) {
	c.closeOnce.Do(func() { c.reason = reason; close(c.Done) })
}

// enqueue never blocks: a client that cannot keep up is disconnected and
// resynchronises from scratch when it reconnects.
func (c *Client) enqueue(f Frame) {
	select {
	case c.Send <- f:
	default:
		c.kick("connection too slow")
	}
}

type Store interface {
	LoadDoc(ctx context.Context, noteID string) ([]byte, int64, []store.Update, error)
	AppendUpdate(ctx context.Context, noteID string, userID int64, data []byte) (int64, error)
	SaveSnapshot(ctx context.Context, noteID string, seq int64, ydoc []byte, title, preview string) (bool, error)
}

// Manager owns one Hub per note that currently has connected clients.
type Manager struct {
	store      Store
	maxEditors int
	log        *slog.Logger

	mu   sync.Mutex
	hubs map[string]*Hub
}

// NewManager creates the manager; log may be nil (discard).
func NewManager(s Store, maxEditors int, log *slog.Logger) *Manager {
	return &Manager{store: s, maxEditors: maxEditors, log: logging.Or(log), hubs: map[string]*Hub{}}
}

// Hub serialises all edits of one note. Holding mu while writing to the DB
// guarantees sequence numbers are broadcast in the order they were assigned.
type Hub struct {
	noteID string
	m      *Manager

	mu          sync.Mutex
	closed      bool
	loaded      bool
	snapshot    []byte
	snapshotSeq int64
	updates     []store.Update
	lastSeq     int64
	lastEditor  store.User // who made the latest update through this hub; ID 0 = none yet
	clients     map[*Client]struct{}
}

// Join attaches c to the note's hub and queues the full current state to it.
func (m *Manager) Join(ctx context.Context, noteID string, c *Client) (*Hub, error) {
	for {
		m.mu.Lock()
		h := m.hubs[noteID]
		if h == nil {
			h = &Hub{noteID: noteID, m: m, clients: map[*Client]struct{}{}}
			m.hubs[noteID] = h
			m.log.DebugContext(ctx, "note opened for live editing", "note", noteID)
		}
		m.mu.Unlock()

		h.mu.Lock()
		if h.closed { // raced with the last client leaving; get a fresh hub
			h.mu.Unlock()
			continue
		}
		err := h.joinLocked(ctx, c)
		empty := len(h.clients) == 0
		h.mu.Unlock()
		if err != nil && empty {
			m.release(h)
		}
		return h, err
	}
}

func (h *Hub) joinLocked(ctx context.Context, c *Client) error {
	users, conns := map[int64]bool{}, 0
	for cl := range h.clients {
		users[cl.User.ID] = true
		if cl.User.ID == c.User.ID {
			conns++
		}
	}
	if !users[c.User.ID] && len(users) >= h.m.maxEditors {
		h.m.log.InfoContext(ctx, "join refused: note full", "note", h.noteID, "people", len(users))
		return ErrNoteFull
	}
	if conns >= maxConnsPerUser {
		h.m.log.InfoContext(ctx, "join refused: too many tabs", "note", h.noteID)
		return ErrTooManyConns
	}
	if !h.loaded {
		snap, snapSeq, ups, err := h.m.store.LoadDoc(ctx, h.noteID)
		if err != nil {
			return err
		}
		h.snapshot, h.snapshotSeq, h.updates, h.lastSeq = snap, snapSeq, ups, snapSeq
		if n := len(ups); n > 0 {
			h.lastSeq = ups[n-1].Seq
		}
		h.loaded = true
		h.m.log.DebugContext(ctx, "note loaded", "note", h.noteID, "snapshot_seq", snapSeq, "pending_updates", len(ups))
	}

	// The initial sync is captured under h.mu before the client becomes
	// visible to broadcasts, so nothing can interleave with it. The
	// connection writer sends Initial before anything queued on Send.
	initial := make([]Frame, 0, len(h.updates)+2)
	if len(h.snapshot) > 0 {
		initial = append(initial, binFrame(MsgSnapshot, h.snapshotSeq, h.snapshot))
	}
	for _, u := range h.updates {
		initial = append(initial, binFrame(MsgUpdate, u.Seq, u.Data))
	}
	if h.lastEditor.ID != 0 { // so the next update from them is attributed right
		initial = append(initial, editedFrame(h.lastEditor))
	}
	c.Initial = append(initial, jsonFrame(map[string]any{"type": "synced", "seq": h.lastSeq, "canEdit": c.CanEdit()}))
	h.clients[c] = struct{}{}
	h.broadcastPresenceLocked()
	h.m.log.DebugContext(ctx, "joined note", "note", h.noteID, "can_edit", c.CanEdit(), "connections", len(h.clients))
	return nil
}

// Leave detaches c; the hub is discarded once nobody is connected.
func (h *Hub) Leave(c *Client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; !ok {
		h.mu.Unlock()
		return
	}
	delete(h.clients, c)
	empty := len(h.clients) == 0
	h.m.log.Debug("left note", "note", h.noteID, "user_id", c.User.ID, "connections", len(h.clients))
	if !empty {
		h.broadcastPresenceLocked()
	}
	h.mu.Unlock()
	if empty {
		h.m.release(h)
	}
}

func (m *Manager) release(h *Hub) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) == 0 && !h.closed {
		h.closed = true
		if m.hubs[h.noteID] == h {
			delete(m.hubs, h.noteID)
		}
		m.log.Debug("note closed (nobody connected)", "note", h.noteID)
	}
}

// ApplyUpdate persists a client's Yjs update, acks it and relays it to
// everyone else. Updates from view-only clients are refused (ErrReadOnly).
func (h *Hub) ApplyUpdate(ctx context.Context, from *Client, data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[from]; !ok {
		return errors.New("not joined")
	}
	if !from.CanEdit() {
		return ErrReadOnly
	}
	seq, err := h.m.store.AppendUpdate(ctx, h.noteID, from.User.ID, data)
	if err != nil {
		return err
	}
	h.updates = append(h.updates, store.Update{Seq: seq, Data: data})
	h.lastSeq = seq
	from.enqueue(binFrame(MsgAck, seq, nil))
	// Tell the others who is editing, only when that changes (not with every
	// keystroke batch), and always before the update it applies to.
	var edited *Frame
	if from.User.ID != h.lastEditor.ID {
		h.lastEditor = from.User
		f := editedFrame(from.User)
		edited = &f
	}
	f := binFrame(MsgUpdate, seq, data)
	for cl := range h.clients {
		if cl != from {
			if edited != nil {
				cl.enqueue(*edited)
			}
			cl.enqueue(f)
		}
	}
	return nil
}

// editedFrame says who made the updates that follow it, until the next
// one. Collaborators already see each other's name and username.
func editedFrame(u store.User) Frame {
	return jsonFrame(map[string]any{"type": "edited", "user": map[string]any{"id": u.ID, "name": u.Name, "username": u.Username}})
}

// ApplySnapshot stores a client-produced compaction covering updates <= seq.
// Only clients that can edit may replace the stored state.
func (h *Hub) ApplySnapshot(ctx context.Context, from *Client, seq int64, ydoc []byte, title, preview string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !from.CanEdit() {
		return ErrReadOnly
	}
	if seq > h.lastSeq {
		return ErrStaleSeq
	}
	if seq < h.snapshotSeq {
		return nil // an older snapshot than what we have; ignore
	}
	applied, err := h.m.store.SaveSnapshot(ctx, h.noteID, seq, ydoc, title, preview)
	if err != nil || !applied {
		return err
	}
	h.snapshot, h.snapshotSeq = ydoc, seq
	i := sort.Search(len(h.updates), func(i int) bool { return h.updates[i].Seq > seq })
	h.updates = append([]store.Update(nil), h.updates[i:]...)
	h.m.log.DebugContext(ctx, "snapshot saved", "note", h.noteID, "seq", seq, "bytes", len(ydoc), "pending_updates", len(h.updates))
	return nil
}

// PendingUpdates reports how many updates are not yet folded into a snapshot.
func (h *Hub) PendingUpdates() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.updates)
}

func (h *Hub) broadcastPresenceLocked() {
	seen := map[int64]bool{}
	users := []map[string]any{}
	for cl := range h.clients {
		if !seen[cl.User.ID] {
			seen[cl.User.ID] = true
			users = append(users, map[string]any{"id": cl.User.ID, "name": cl.User.Name})
		}
	}
	sort.Slice(users, func(i, j int) bool { return users[i]["id"].(int64) < users[j]["id"].(int64) })
	f := jsonFrame(map[string]any{"type": "presence", "users": users})
	for cl := range h.clients {
		cl.enqueue(f)
	}
}

// Kick disconnects a user's connections to a note (e.g. after access is revoked).
// userID 0 disconnects everyone (e.g. the note was deleted).
func (m *Manager) Kick(noteID string, userID int64, reason string) {
	m.mu.Lock()
	h := m.hubs[noteID]
	m.mu.Unlock()
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for cl := range h.clients {
		if userID == 0 || cl.User.ID == userID {
			cl.kick(reason)
			n++
		}
	}
	if n > 0 {
		m.log.Info("disconnected from note", "note", noteID, "user_id", userID, "connections", n, "reason", reason)
	}
}

// SetCanEdit switches a user's open connections to a note between editing
// and view-only, and tells their clients so the editor updates in place.
func (m *Manager) SetCanEdit(noteID string, userID int64, canEdit bool) {
	m.mu.Lock()
	h := m.hubs[noteID]
	m.mu.Unlock()
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	f := jsonFrame(map[string]any{"type": "access", "canEdit": canEdit})
	for cl := range h.clients {
		if cl.User.ID == userID {
			cl.canEdit.Store(canEdit)
			cl.enqueue(f)
		}
	}
	m.log.Info("live access changed", "note", noteID, "user_id", userID, "can_edit", canEdit)
}

// NotesWithUser lists the notes the user currently has a live connection to.
func (m *Manager) NotesWithUser(userID int64) []string {
	m.mu.Lock()
	hubs := make([]*Hub, 0, len(m.hubs))
	for _, h := range m.hubs {
		hubs = append(hubs, h)
	}
	m.mu.Unlock()
	var ids []string
	for _, h := range hubs {
		h.mu.Lock()
		for cl := range h.clients {
			if cl.User.ID == userID {
				ids = append(ids, h.noteID)
				break
			}
		}
		h.mu.Unlock()
	}
	return ids
}

// DisconnectUser closes all of a user's live connections, on every note.
func (m *Manager) DisconnectUser(userID int64, reason string) {
	for _, noteID := range m.NotesWithUser(userID) {
		m.Kick(noteID, userID, reason)
	}
}

// ActiveHubs returns the number of notes currently open (for metrics/tests).
func (m *Manager) ActiveHubs() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.hubs)
}

func binFrame(t byte, seq int64, payload []byte) Frame {
	b := make([]byte, 9+len(payload))
	b[0] = t
	binary.BigEndian.PutUint64(b[1:9], uint64(seq))
	copy(b[9:], payload)
	return Frame{Data: b}
}

func jsonFrame(v any) Frame {
	b, _ := json.Marshal(v)
	return Frame{Text: true, Data: b}
}
