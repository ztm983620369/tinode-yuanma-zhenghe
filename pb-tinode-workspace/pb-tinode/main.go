package main

import (
	"log"
	"net/http"

	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/core"
)

func main() {
	app := pocketbase.New()
	registerTinodePuppetHooks(app)

	app.OnBootstrap().BindFunc(func(e *core.BootstrapEvent) error {
		if err := e.Next(); err != nil {
			return err
		}
		if err := ensureTinodeGatewaySchema(e.App); err != nil {
			return err
		}
		if err := ensureTinodePuppetSchema(e.App); err != nil {
			return err
		}
		return backfillTinodeUserControlApplyState(e.App)
	})

	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		e.Router.GET("/{$}", func(re *core.RequestEvent) error {
			return re.Redirect(http.StatusFound, "/_/")
		})

		registerTinodeGatewayRoutes(e.Router)
		registerTinodeACLRoutes(e.Router)
		return e.Next()
	})

	if err := app.Start(); err != nil {
		log.Fatal(err)
	}
}
