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
	maxContentBytes = 1 << 20
	pingInterval    = 25 * time.Second
	writeTimeout    = 10 * time.Second
)

type snapshotMsg struct {
	Type    string `json:"type"`
	Seq     int64  `json:"seq"`
	Title   string `json:"title"`
	Content string `json:"content"`
	State   string `json:"state"` // base64 Yjs state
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := collab.NewClient(u)
	hub, err := s.Live.Join(r.Context(), m.ID, client)
	if err != nil {
		code := websocket.StatusInternalError
		if errors.Is(err, collab.ErrNoteFull) || errors.Is(err, collab.ErrTooManyConns) {
			code = closeFull
		} else {
			s.Log.Error("join note", "note", m.ID, "err", err)
		}
		conn.Close(code, err.Error())
		return
	}
	defer hub.Leave(client)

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
				conn.Close(websocket.StatusUnsupportedData, "bad frame")
				return
			}
			if err := hub.ApplyUpdate(ctx, c, data[1:]); err != nil {
				s.Log.Error("apply update", "note", noteID, "err", err)
				conn.Close(websocket.StatusInternalError, "could not save change")
				return
			}
		case websocket.MessageText:
			var msg snapshotMsg
			if json.Unmarshal(data, &msg) != nil || msg.Type != "snapshot" {
				continue
			}
			state, err := base64.StdEncoding.DecodeString(msg.State)
			if err != nil || len(state) == 0 || msg.Seq < 0 {
				continue
			}
			title := truncateRunes(msg.Title, maxTitleRunes)
			content := msg.Content
			if len(content) > maxContentBytes {
				content = truncateRunes(content[:maxContentBytes], maxContentBytes)
			}
			if err := hub.ApplySnapshot(ctx, msg.Seq, state, title, content); err != nil && !errors.Is(err, collab.ErrStaleSeq) {
				s.Log.Error("apply snapshot", "note", noteID, "err", err)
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
