package handler

import (
	"errors"
	"net/http"

	"github.com/Ferrymania/nook/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func listLibraryCollectionsHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		items, err := svc.Emby.ListLibraryMovieCollections(c.Request.Context(), c.Param("id"), c.Query("media_id"), mediaVisibilityForRequest(c, svc), parseLibraryFilters(c))
		if err != nil {
			writeLibraryCollectionError(c, err)
			return
		}
		c.JSON(http.StatusOK, items)
	}
}

func getLibraryCollectionHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		detail, err := svc.Emby.GetLibraryMovieCollection(c.Request.Context(), c.Param("id"), c.Param("collection_id"), mediaVisibilityForRequest(c, svc))
		if err != nil {
			writeLibraryCollectionError(c, err)
			return
		}
		c.JSON(http.StatusOK, detail)
	}
}

func saveLibraryCollectionHandler(svc *service.Container) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Name     string   `json:"name"`
			MediaIDs []string `json:"media_ids" binding:"required,min=1,max=1000"`
		}
		if c.ShouldBindJSON(&req) != nil {
			writeLibraryCollectionError(c, service.ErrCollectionInvalid)
			return
		}
		ctx, uid, libraryID := c.Request.Context(), currentUserID(c), c.Param("id")
		visibility := mediaVisibilityForRequest(c, svc)
		var err error
		if id := c.Param("collection_id"); id != "" {
			err = svc.Emby.AddLibraryMovieCollectionItems(ctx, uid, libraryID, id, req.MediaIDs, visibility)
		} else {
			err = svc.Emby.CreateLibraryMovieCollection(ctx, uid, libraryID, req.Name, req.MediaIDs, visibility)
		}
		if err != nil {
			writeLibraryCollectionError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func writeLibraryCollectionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "找不到合集或影片"})
	case errors.Is(err, service.ErrCollectionForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改此合集"})
	case errors.Is(err, service.ErrCollectionInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写合集名称并选择电影"})
	default:
		writeInternalOrCanceled(c, err)
	}
}
