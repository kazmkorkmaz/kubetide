package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
	"github.com/kubetide/kubetide/internal/store"
	"github.com/kubetide/kubetide/internal/upgrade"
)

var upgrader = websocket.Upgrader{
	CheckOrigin:     func(r *http.Request) bool { return true },
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

type WSHandler struct {
	store       *store.Store
	broadcaster *upgrade.Broadcaster
}

func NewWSHandler(s *store.Store, b *upgrade.Broadcaster) *WSHandler {
	return &WSHandler{store: s, broadcaster: b}
}

func (h *WSHandler) StreamLogs(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "id")

	// verify job exists
	if _, err := h.store.GetUpgradeJob(jobID); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	// subscribe before reading the backlog so no line falls in between
	ch := h.broadcaster.Subscribe(jobID)
	defer h.broadcaster.Unsubscribe(jobID, ch)

	var lastID uint
	send := func(e upgrade.LogEntry) bool {
		if e.ID != 0 {
			if e.ID <= lastID {
				return true // already sent (seen both locally and in the database)
			}
			lastID = e.ID
		}
		data, err := json.Marshal(e)
		if err != nil {
			return true
		}
		return conn.WriteMessage(websocket.TextMessage, data) == nil
	}
	sendStored := func() bool {
		logs, err := h.store.LogsAfter(jobID, lastID)
		if err != nil {
			return true
		}
		for _, l := range logs {
			if !send(upgrade.LogEntry{ID: l.ID, JobID: jobID, Level: l.Level, Source: l.Source, Message: l.Message, Timestamp: l.CreatedAt}) {
				return false
			}
		}
		return true
	}
	for {
		before := lastID
		if !sendStored() {
			return
		}
		if lastID == before {
			break
		}
	}

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	// the job may run on another replica: its lines reach us through the database
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()

	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	for {
		select {
		case entry, ok := <-ch:
			if !ok || !send(entry) {
				return
			}
		case <-poll.C:
			if !sendStored() {
				return
			}
		case <-ping.C:
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}
