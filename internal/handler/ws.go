// Package handler — WebSocket endpoint.
//
// Clients connect to /api/ws?token=... (the token is the same JWT used for
// REST calls). The first message they send is a JSON {"action":"subscribe",
// "topics":["scan","scrape","transcode"]}. Subsequent server-pushed events
// arrive as {"topic":"...","payload":{...}}.
package handler

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/service"
)

const wsSessionRevoked = 4001

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// 同源校验：浏览器跨站页面虽读不到 ?token=，但可能借 cookie 通道
	// （extractToken 接受 msgo_access_token cookie）发起跨站 WebSocket
	// 劫持。放行同源与非浏览器客户端（不发 Origin 头的 App/脚本），
	// 拒绝跨站 Origin。
	CheckOrigin: func(r *http.Request) bool {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	},
}

func wsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		conn, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		id := uuid.NewString()
		sub := svc.WSHub.Subscribe(id, nil)
		defer svc.WSHub.Unsubscribe(id)

		// Send versions only to administrators. Browser WebSockets do not expose
		// protocol ping frames, so send a JSON event alongside each heartbeat.
		admin := middleware.IsAdmin(c)
		write := func(ev service.Event) error {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			return conn.WriteJSON(ev)
		}
		sendVersions := func() error {
			if !admin {
				return nil
			}
			return write(service.Event{Topic: service.QueueVersionsTopic, Payload: gin.H{
				"scraper":  svc.Repo.ScrapeTask.Version(),
				"segment":  svc.Repo.SegmentTask.Version(),
				"download": svc.Repo.StrmDownload.Version(),
				"upload":   svc.Repo.StrmUpload.Version(),
			}})
		}
		if err := sendVersions(); err != nil {
			return
		}

		// Reader: accept ping + subscription updates.
		go func() {
			for {
				if _, _, err := conn.NextReader(); err != nil {
					_ = conn.Close()
					return
				}
			}
		}()

		// Writer: drain hub events into the socket with a periodic ping.
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case ev, ok := <-sub.Out:
				if !ok {
					return
				}
				if ev.Topic == service.QueueVersionsTopic {
					if err := sendVersions(); err != nil {
						return
					}
					continue
				}
				if ev.Topic == "scraper_queue" && !admin {
					continue
				}
				if err := write(ev); err != nil {
					return
				}
			case <-ticker.C:
				valid, err := svc.Repo.User.SessionVersionMatches(c.Request.Context(),
					c.GetString(middleware.CtxUserID), c.GetInt64(middleware.CtxSessionVersion))
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err == nil && !valid {
					_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(wsSessionRevoked, "Session revoked"))
					return
				}
				if err := sendVersions(); err != nil {
					return
				}
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}
}
