package handler

import (
	"errors"
	"net/http"

	"github.com/Ferrymania/nook/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func registerEmbyCatalogueRoutes(auth *gin.RouterGroup, svc *service.Container) {
	for _, path := range []string{"/OfficialRatings", "/officialratings"} {
		auth.GET(path, func(c *gin.Context) {
			out, err := svc.Emby.OfficialRatings(c.Request.Context(), parseEmbyItemsParams(c))
			writeEmbyCatalogue(c, out, err)
		})
	}
	for _, base := range []string{"/Persons", "/persons"} {
		auth.GET(base, func(c *gin.Context) {
			out, err := svc.Emby.Persons(c.Request.Context(), parseEmbyItemsParams(c))
			writeEmbyCatalogue(c, out, err)
		})
		auth.GET(base+"/:name", func(c *gin.Context) {
			out, err := svc.Emby.Person(c.Request.Context(), c.Param("name"), embyEffectiveUserID(c))
			if err == nil && out == nil {
				err = gorm.ErrRecordNotFound
			}
			writeEmbyCatalogue(c, out, err)
		})
	}
	for _, path := range []string{"/Persons/:name/Credits", "/persons/:name/credits"} {
		auth.GET(path, func(c *gin.Context) {
			out, err := svc.Emby.PersonCredits(c.Request.Context(), c.Param("name"), embyEffectiveUserID(c))
			writeEmbyCatalogue(c, out, err)
		})
	}
}
func writeEmbyCatalogue(c *gin.Context, out any, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		embyError(c, http.StatusNotFound, "person not found")
		return
	}
	if err != nil {
		embyError(c, http.StatusInternalServerError, "could not load catalogue")
		return
	}
	c.JSON(http.StatusOK, out)
}
