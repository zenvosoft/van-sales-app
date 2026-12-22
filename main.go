// Command van-sales-app runs a van as a moving warehouse: load it, sell and
// invoice from it, collect money, and settle goods and cash in the evening.
package main

import (
	"log"

	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/handlers"
	"zenvosoft.com/van-sales-app/internal/platform/auth"
	"zenvosoft.com/van-sales-app/internal/platform/web"
	"zenvosoft.com/van-sales-app/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Van Sales",
		Tagline:   "Load the van, sell and invoice at the door, and settle goods and cash in the evening.",
		Accent:    "#9a4a12",
		Port:      8137,
		RoleNames: map[string]string{auth.Viewer: "Driver", auth.Operator: "Clerk", auth.Supervisor: "Manager"},
		Nav: []web.NavItem{
			{Label: "Today", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Trips", Path: "/trips", Role: auth.Viewer},
			{Label: "Invoices", Path: "/sales", Role: auth.Operator},
			{Label: "Customers", Path: "/customers", Role: auth.Operator},
			{Label: "Products", Path: "/products", Role: auth.Operator},
			{Label: "Vans", Path: "/vans", Role: auth.Operator},
			{Label: "Report", Path: "/reports", Role: auth.Operator},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
