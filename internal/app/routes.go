package app

import (
	"io"
	"net/http"
	"runtime"

	"github.com/ddvk/rmfakecloud/internal/messages"
	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

var mb uint64 = 2 << 20
var kb uint64 = 2 << 10

const (
	integrationKey = "integrationid"
	folderKey      = "folderid"
	fileKey        = "file"
)

func (app *App) registerRoutes(router *gin.Engine) {
	//endpoints discovery
	router.GET("/discovery/v1/endpoints", func(c *gin.Context) {
		mqttHost := ""
		if app.mqttBroker != nil {
			mqttHost = app.cfg.CloudHost
		}
		c.JSON(http.StatusOK, messages.EndpointsResponse{
			Notifications: app.cfg.CloudHost,
			Webapp:        app.cfg.CloudHost,
			MQTT:          mqttHost,
		})
	})

	// TODO: get client version from headers
	// in 3.15 only https without a port is used by the client
	router.GET("/discovery/v1/webapp", func(c *gin.Context) {
		c.JSON(http.StatusOK, messages.HostResponse{
			Host:   app.cfg.CloudHost,
			Status: "OK",
		})
	})

	router.GET("/health", func(c *gin.Context) {
		count := app.hub.ClientCount()
		gnum := runtime.NumGoroutine()
		ms := runtime.MemStats{}
		runtime.ReadMemStats(&ms)
		live := (ms.Mallocs - ms.Frees) / kb
		sysmb := ms.Sys / mb
		c.String(http.StatusOK, "Working, %d clients, gn: %d, mem: %dkb sys: %dmb", count, gnum, live, sysmb)
	})
	// register  a new device
	router.POST("/token/json/2/device/new", app.newDevice)

	// renew device acces token
	router.POST("/token/json/2/user/new", app.newUserToken)

	//unregister device
	router.POST("/token/json/2/device/delete", app.deleteDevice)
	router.POST("/token/json/3/device/delete", app.deleteDevice)

	//service locator
	router.GET("/service/json/1/:service", app.locateService)

	//some beta stuff from internal.cloud
	router.GET("/settings/v1/beta", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"enrolled": false, "available": true})
	})

	router.POST("/settings/v1/beta", func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		log.Info("enrolling in the beta:", string(body))
		c.Status(http.StatusOK)
	})

	// device management (enterprise MDM). Unmanaged devices have no instructions: the tablet's mdm-agent takes 204 as
	// "nothing to do", while the UI's HTML fallback made it log a parse error and retry every 10 s.
	noInstruction := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	router.GET("/mdm/devices/v0/instruction", noInstruction)
	router.GET("/mdm/v1/instruction", noInstruction)
	router.POST("/mdm/v1/instruction/status", noInstruction)

	router.POST("/analytics/v2/events", app.analyticsReport)
	//some telemetry stuff from ping.
	router.POST("/v1/reports", app.nullReport)
	router.POST("/v2/reports", app.nullReport)
	router.POST("/report/v1", app.nullReport)
	router.POST("/v2/events", app.nullReport)

	if app.mqttBroker != nil {
		router.GET("/mqtt", app.handleMQTTWebSocket)
	}

	//routes needing api authentitcation
	authRoutes := router.Group("/")
	authRoutes.Use(app.authMiddleware())
	{

		authRoutes.POST("/screenshare/v1/rooms", app.screenshareCreateRoom)
		authRoutes.POST("/screenshare/v1/rooms/join-active", app.screenshareJoinActive)
		authRoutes.GET("/screenshare/v1/rooms/:roomId", app.screenshareGetRoom)
		authRoutes.DELETE("/screenshare/v1/rooms/:roomId", app.screenshareDeleteRoom)
		authRoutes.POST("/screenshare/v1/rooms/:roomId/keepalive", app.screenshareKeepalive)
		authRoutes.POST("/screenshare/v1/rooms/:roomId/messages/broadcast", app.screenshareBroadcast)
		authRoutes.POST("/screenshare/v1/rooms/:roomId/messages/direct", app.screenshareDirect)

		// document notifications
		authRoutes.GET("/notifications/ws/json/1", app.connectWebSocket)

		// passcode (PIN) reset flow
		authRoutes.POST("/passcode/v1/resets/:uuid", app.passcodeReset)
		authRoutes.GET("/passcode/v1/resets/:uuid", app.getPasscodeReset)

		authRoutes.PUT("/document-storage/json/2/upload/request", app.uploadRequest)

		authRoutes.PUT("/document-storage/json/2/upload/update-status", app.updateStatus)

		authRoutes.PUT("/document-storage/json/2/delete", app.deleteDocument)

		authRoutes.GET("/document-storage/json/2/docs", app.listDocuments)

		// send email
		authRoutes.POST("/api/v2/document", app.sendEmail)
		authRoutes.POST("/share/v1/email", app.sendEmail)
		// hwr
		authRoutes.POST("/api/v1/page", app.handleHwr)
		authRoutes.POST("/convert/v1/handwriting", app.handleHwr)

		search := authRoutes.Group("/search/v1")
		search.GET("/settings", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"searchEnabled": app.searchEnabled(c)})
		})
		search.Use(func(c *gin.Context) {
			if !app.searchEnabled(c) {
				c.AbortWithStatus(http.StatusForbidden)
			}
		})
		search.GET("/delta", app.searchDelta)
		search.GET("/:entryId/:pageId", app.searchPage)
		search.POST("/error", func(c *gin.Context) {
			log.Warn("Tablet reported a handwriting search error")
			c.Status(http.StatusNoContent)
		})

		// read on remarkable extension
		authRoutes.POST("/doc/v1/files", app.uploadDoc)
		// v2
		authRoutes.POST("/doc/v2/files", app.uploadDocV2)
		authRoutes.OPTIONS("/doc/v2/files", func(c *gin.Context) {
			//TODO: seems to be a cors preflight
			c.Status(http.StatusOK)
		})

		// integrations
		authRoutes.GET("/integrations/v1/:"+integrationKey+"/folders/:"+folderKey, app.integrationsList)
		authRoutes.GET("/integrations/v1/:"+integrationKey+"/files/:"+fileKey+"/metadata", app.integrationsGetMetadata)
		authRoutes.GET("/integrations/v1/:"+integrationKey+"/files/:"+fileKey, app.integrationsGetFile)
		authRoutes.POST("/integrations/v1/:"+integrationKey+"/files/:"+folderKey, app.integrationsUpload)
		authRoutes.GET("/integrations/v1/", app.integrations)

		authRoutes.GET("/integrations/v2/instances", app.integrations)
		authRoutes.GET("/integrations/v2/storage/:"+integrationKey+"/folders/:"+folderKey, app.integrationsList)
		authRoutes.GET("/integrations/v2/storage/:"+integrationKey+"/files/:"+fileKey, app.integrationsGetFile)
		authRoutes.GET("/integrations/v2/storage/:"+integrationKey+"/files/:"+fileKey+"/metadata", app.integrationsGetMetadata)
		authRoutes.POST("/integrations/v2/storage/:"+integrationKey+"/files/:"+folderKey, app.integrationsUpload)
		authRoutes.POST("/integrations/v2/messaging/:"+integrationKey+"/message", app.integrationsSendMessage)
		authRoutes.GET("/integrations/v2/calendars/:"+integrationKey+"/events", app.integrationsCalendarEvents)

		// sync15
		authRoutes.POST("/api/v1/signed-urls/downloads", app.blobStorageDownload)
		authRoutes.POST("/api/v1/signed-urls/uploads", app.blobStorageUpload)
		authRoutes.POST("/api/v1/sync-complete", app.syncComplete)

		authRoutes.POST("/sync/v2/signed-urls/downloads", app.blobStorageDownload)
		authRoutes.POST("/sync/v2/signed-urls/uploads", app.blobStorageUpload)
		authRoutes.POST("/sync/v2/sync-complete", app.syncCompleteV2)

		authRoutes.GET("/sync/v3/root", app.syncGetRootV3)
		authRoutes.PUT("/sync/v3/root", app.syncUpdateRootV3)
		authRoutes.GET("/sync/v3/files/:"+fileKey, app.blobStorageRead)
		authRoutes.PUT("/sync/v3/files/:"+fileKey, app.blobStorageWrite)

		authRoutes.POST("/sync/v3/check-files", app.checkFilesPresence)
		authRoutes.GET("/sync/v3/missing", app.checkMissingBlob)

		authRoutes.GET("/sync/v4/root", app.syncGetRootV4)

		// reports
		authRoutes.POST("/sync/reports/v1", app.syncReports)
	}
}
