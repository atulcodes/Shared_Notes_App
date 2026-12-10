package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/atulcodes/Shared_Notes_App/internal/collab"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// Application close codes understood by the web client: it does not
// auto-reconnect after these.
const (
	closeForbidden websocket.StatusCode = 4003
	closeFull      websocket.StatusCode = 4009
)

const (
	maxMessageBytes = 4 << 20
	maxTitleRunes   = 200
	pingInterval    = 25 * time.Second
	writeTimeout    = 10 * time.Second
)

type snapshotMsg struct {
	Type    string `json:"type"`
	Seq     int64  `json:"seq"`
	Title   string `json:"title"`
	Preview string `json:"preview"` // start of the body, for note lists
	State   string `json:"state"`   // base64 Yjs state
}

func (s *Server) collabSocket(w http.ResponseWriter, r *http.Request, u store.User) {
	m, err := s.Notes.Open(r.Context(), u, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.Options.AllowedOrigins})
	if err != nil {
		return // Accept already wrote the HTTP error
	}
	conn.SetReadLimit(maxMessageBytes)
	defer conn.CloseNow()

	// Outlives the HTTP request but keeps its log attributes (request_id, user_id).
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()

	client := collab.NewClient(u, m.CanEdit)
	hub, err := s.Live.Join(ctx, m.ID, client)
	if err != nil {
		code := websocket.StatusInternalError
		if errors.Is(err, collab.ErrNoteFull) || errors.Is(err, collab.ErrTooManyConns) {
			code = closeFull
		} else {
			s.Log.ErrorContext(ctx, "join note failed", "note", m.ID, "err", err)
		}
		conn.Close(code, err.Error())
		return
	}
	defer hub.Leave(client)
	s.Log.InfoContext(ctx, "live connection opened", "note", m.ID, "can_edit", m.CanEdit)
	defer s.Log.InfoContext(ctx, "live connection closed", "note", m.ID)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer cancel()
		s.writeLoop(ctx, conn, client)
	}()

	s.readLoop(ctx, conn, hub, client, m.ID)
	cancel()
	<-writerDone
}

func (s *Server) writeLoop(ctx context.Context, conn *websocket.Conn, c *collab.Client) {
	write := func(f collab.Frame) error {
		wctx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		t := websocket.MessageBinary
		if f.Text {
			t = websocket.MessageText
		}
		return conn.Write(wctx, t, f.Data)
	}
	for _, f := range c.Initial {
		if write(f) != nil {
			return
		}
	}
	c.Initial = nil
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.Done:
			conn.Close(closeForbidden, c.Reason())
			return
		case f := <-c.Send:
			if write(f) != nil {
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (s *Server) readLoop(ctx context.Context, conn *websocket.Conn, hub *collab.Hub, c *collab.Client, noteID string) {
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		switch typ {
		case websocket.MessageBinary:
			if len(data) < 2 || data[0] != collab.MsgUpdate {
				s.Log.InfoContext(ctx, "bad frame; closing", "note", noteID)
				conn.Close(websocket.StatusUnsupportedData, "bad frame")
				return
			}
			if err := hub.ApplyUpdate(ctx, c, data[1:]); errors.Is(err, collab.ErrReadOnly) {
				// Only a stale or tampered client sends edits it may not make.
				s.Log.InfoContext(ctx, "edit refused: view-only access", "note", noteID)
				conn.Close(closeForbidden, "You can view this note but not edit it. Reopen it to see the latest version.")
				return
			} else if err != nil {
				s.Log.ErrorContext(ctx, "apply update failed", "note", noteID, "err", err)
				conn.Close(websocket.StatusInternalError, "could not save change")
				return
			}
		case websocket.MessageText:
			var msg snapshotMsg
			if json.Unmarshal(data, &msg) != nil || msg.Type != "snapshot" {
				s.Log.DebugContext(ctx, "unknown text frame ignored", "note", noteID)
				continue
			}
			state, err := base64.StdEncoding.DecodeString(msg.State)
			if err != nil || len(state) == 0 || msg.Seq < 0 {
				s.Log.DebugContext(ctx, "malformed snapshot ignored", "note", noteID)
				continue
			}
			title := truncateRunes(msg.Title, maxTitleRunes)
			preview := truncateRunes(msg.Preview, store.PreviewRunes)
			switch err := hub.ApplySnapshot(ctx, c, msg.Seq, state, title, preview); {
			case errors.Is(err, collab.ErrStaleSeq), errors.Is(err, collab.ErrReadOnly):
				s.Log.DebugContext(ctx, "snapshot ignored", "note", noteID, "reason", err)
			case err != nil:
				s.Log.ErrorContext(ctx, "apply snapshot failed", "note", noteID, "err", err)
			}
		}
	}
}

func truncateRunes(s string, n int) string {
	if !utf8.ValidString(s) {
		s = string([]rune(s)) // replaces invalid bytes
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
