package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
	"github.com/Ferrymania/nook/internal/testutil"
)

func TestQueueSearchBeforePagination(t *testing.T) {
	db, err := testutil.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ScrapeTask{}, &model.StrmDownloadTask{}, &model.StrmUploadTask{}); err != nil {
		t.Fatal(err)
	}
	var scrapes []model.ScrapeTask
	var downloads []model.StrmDownloadTask
	var uploads []model.StrmUploadTask
	created := time.Now()
	for i := 1; i <= 51; i++ {
		base := model.Base{ID: fmt.Sprintf("task-%02d", i), CreatedAt: created}
		title, status, message := "旅途", "done", ""
		if i == 1 { // 唯一命中排在第二页
			title, status, message = "远山", "failed", "Error_10%"
		}
		scrapes = append(scrapes, model.ScrapeTask{Base: base, MediaID: base.ID, MediaTitle: title, Status: status, Error: message})
		downloads = append(downloads, model.StrmDownloadTask{Base: base, RemoteDir: "/Cloud", FileName: title + ".nfo", Status: status, Error: message})
		uploads = append(uploads, model.StrmUploadTask{Base: base, RemotePath: "/Cloud/" + title + ".nfo", Status: status, Error: message})
	}
	scrapes[0].ManualMatchID = 12345
	for _, rows := range []any{&scrapes, &downloads, &uploads} {
		if err := db.Create(rows).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := repository.New(db)
	svc := &service.Container{
		Scraper: service.NewScraperService(&config.Config{}, zap.NewNop(), repo, nil, nil, nil, nil, nil),
		Strm:    service.NewStrmService(nil, zap.NewNop(), repo, nil),
	}
	router := gin.New()
	router.GET("/scrape", listScrapeQueueHandler(svc))
	router.GET("/downloads", downloadQueueHandler(svc))
	router.GET("/uploads", uploadQueueHandler(svc))
	for _, endpoint := range []string{"/scrape", "/downloads", "/uploads"} {
		t.Run(endpoint[1:], func(t *testing.T) {
			check := func(query string, total, count int, first string) {
				t.Helper()
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, endpoint+"?"+query, nil))
				var data struct {
					Total  int
					Tasks  []struct{ ID string }
					Counts struct{ Done, Failed int }
				}
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil {
					t.Fatalf("GET %s: %d %s", query, w.Code, w.Body)
				}
				if data.Total != total || len(data.Tasks) != count || (count > 0 && data.Tasks[0].ID != first) ||
					data.Counts.Done != 50 || data.Counts.Failed != 1 {
					t.Fatalf("GET %s: unexpected page or global counts: %+v", query, data)
				}
			}
			check("", 51, 50, "task-51")
			check("page=2", 51, 1, "task-01")
			check("q="+url.QueryEscape(" 远山 "), 1, 1, "task-01")
			check("q=error&status=done", 0, 0, "")
			check("q=ERROR&status=failed", 1, 1, "task-01")
			check("q=%25", 1, 1, "task-01")
			check("q=_", 1, 1, "task-01")
			check("q=旅途&page=2&page_size=10", 50, 10, "task-41")
			if endpoint == "/scrape" {
				check("q=2345", 1, 1, "task-01")
				check("q=0", 1, 1, "task-01") // 仅错误消息，缺省的手动匹配 ID 不参与搜索
			} else {
				check("q="+url.QueryEscape("/cloud/远山.nfo"), 1, 1, "task-01")
			}
		})
	}
}
