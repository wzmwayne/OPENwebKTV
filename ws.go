package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type mvMsg struct {
	Type       string `json:"type"`
	PositionMs int64  `json:"positionMs"`
	DurationMs int64  `json:"durationMs"`
	Playing    bool   `json:"playing"`
	Blocked    bool   `json:"blocked"`
	Message    string `json:"message"`
}

type wsClient struct {
	conn   *websocket.Conn
	send   chan []byte
	closed chan struct{}
	once   sync.Once
}

func newWSClient(conn *websocket.Conn) *wsClient {
	return &wsClient{
		conn:   conn,
		send:   make(chan []byte, 256),
		closed: make(chan struct{}),
	}
}

func (c *wsClient) enqueue(b []byte) bool {
	select {
	case <-c.closed:
		return false
	default:
	}
	select {
	case c.send <- b:
		return true
	case <-c.closed:
		return false
	default:
		return false
	}
}

func (c *wsClient) close() {
	c.once.Do(func() {
		close(c.closed)
		_ = c.conn.Close()
	})
}

func (c *wsClient) writeLoop() {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case b := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, b); err != nil {
				c.close()
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				c.close()
				return
			}
		case <-c.closed:
			return
		}
	}
}

func (s *Server) handleMVWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[owk] MV WebSocket 升级失败: %v", err)
		return
	}
	client := newWSClient(conn)
	s.core.AttachMV(client)
	go client.writeLoop()
	go func() {
		defer func() {
			s.core.DetachMV(client)
			client.close()
		}()
		conn.SetReadLimit(64 * 1024)
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		conn.SetPongHandler(func(string) error {
			_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
			return nil
		})
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
			var m mvMsg
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch m.Type {
			case "time":
				s.core.HandleMVTime(client, m.PositionMs, m.DurationMs, m.Playing, m.Blocked)
			case "ended":
				s.core.HandleMVEnded()
			case "error":
				s.core.HandleMVError(m.Message)
			}
		}
	}()
}

func (s *Server) handleMobileWS(w http.ResponseWriter, r *http.Request) {
	ck, err := r.Cookie("owk_cid")
	if err != nil || ck.Value == "" {
		http.Error(w, "缺少控制端 cookie，请先访问 /mobile/", http.StatusUnauthorized)
		return
	}
	ctl, ok := s.core.ControllerByToken(ck.Value)
	if !ok {
		http.Error(w, "控制端身份无效，请刷新 /mobile/", http.StatusUnauthorized)
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[owk] 控制端 WebSocket 升级失败: %v", err)
		return
	}
	client := newWSClient(conn)
	s.core.AttachCtl(ctl, client)
	go client.writeLoop()
	go func() {
		defer func() {
			s.core.DetachCtl(ctl, client)
			client.close()
		}()
		conn.SetReadLimit(64 * 1024)
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		conn.SetPongHandler(func(string) error {
			_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
			return nil
		})
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
			var m ctlMsg
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			s.core.HandleCtlMsg(ctl, m)
		}
	}()
}
