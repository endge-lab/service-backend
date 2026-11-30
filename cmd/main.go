package main

import "github.com/endge-lab/service-backend/internal/bootstrap"

// @title Endge Service Backend API
// @version 1.0.20
// @description Source-first API для рабочих пространств Endge, доменных документов, истории, коммитов и релизов.
// @BasePath /
// @schemes http https
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @securityDefinitions.apikey ReleaseDownloadToken
// @in query
// @name token
func main() {
	bootstrap.NewApp().Run()
}
