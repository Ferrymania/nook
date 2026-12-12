package handler

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
)

func TestQueueVersionsWebSocket(t *testing.T) {
	hub := service.NewHub(zap.NewNop())
	go hub.Run()
	t.Cleanup(hub.Stop)
	svc := &service.Container{Repo: repository.New(nil), WSHub: hub}
	router := gin.New()
	router.GET("/ws/:role", func(c *gin.Context) {
		c.Set(middleware.CtxUserRole, c.Param("role"))
	}, wsHandler(svc))
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	dial := func(role string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws/"+role, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		return conn
	}
	read := func(conn *websocket.Conn, topic string) map[string]uint64 {
		t.Helper()
		var msg struct {
			Topic   string
			Payload map[string]uint64
		}
		if err := conn.ReadJSON(&msg); err != nil || msg.Topic != topic {
			t.Fatalf("expected %s, got %+v, err=%v", topic, msg, err)
		}
		return msg.Payload
	}

	admin := dial("admin")
	if initial := read(admin, service.QueueVersionsTopic); len(initial) != 4 {
		t.Fatalf("missing initial versions: %v", initial)
	}
	user := dial("user")
	// The upgrade can complete before Subscribe. The reader that handles
	// this ping only starts once the second connection is subscribed.
	user.SetPongHandler(func(string) error {
		svc.Repo.StrmDownload.NotifyChange()
		hub.Publish(service.QueueVersionsTopic, nil)
		hub.Publish("scraper_queue", nil)
		hub.Publish("scan", nil)
		return nil
	})
	if err := user.WriteMessage(websocket.PingMessage, nil); err != nil {
		t.Fatal(err)
	}
	read(user, "scan")
	if versions := read(admin, service.QueueVersionsTopic); versions["download"] != 1 || len(versions) != 4 {
		t.Fatalf("unexpected versions: %v", versions)
	}
	read(admin, "scraper_queue")
}
