package handler

import (
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/Ferrymania/nook/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func libraryPersonWorksHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		person, works, err := svc.Emby.LibraryPersonWorks(c.Request.Context(), mediaVisibilityForRequest(c, svc), c.Param("id"))
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "找不到该人物"})
			return
		}
		if err != nil {
			writeInternalOrCanceled(c, err)
			return
		}
		page, _ := strconv.Atoi(c.Query("page"))
		size, _ := strconv.Atoi(c.Query("page_size"))
		page, size = normalizePeoplePage(page, size, 36)
		c.JSON(http.StatusOK, gin.H{
			"person": person, "items": paginateSlice(works, page, size),
			"total": len(works), "page": page, "page_size": size,
		})
	}
}

func normalizePeoplePage(page, size, defaultSize int) (int, int) {
	if size <= 0 {
		size = defaultSize
	}
	return max(1, page), min(100, size)
}

func peoplePageOffset(page, size int) int {
	if page-1 > math.MaxInt/size {
		return math.MaxInt
	}
	return (page - 1) * size
}
