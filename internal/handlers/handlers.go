// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"zenvosoft.com/van-sales-app/internal/domain"
	"zenvosoft.com/van-sales-app/internal/platform/auth"
	"zenvosoft.com/van-sales-app/internal/platform/web"
)

type server struct{ svc *domain.Service }

// Register adds every route of the application. A driver (viewer) reaches the
// pages of the road; the domain checks that it is the own trip.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)

	app.Page("GET /trips", auth.Viewer, s.tripList)
	app.Page("GET /trips/new", auth.Operator, s.tripNew)
	app.Page("POST /trips/new", auth.Operator, s.tripCreate)
	app.Page("GET /trips/{id}", auth.Viewer, s.tripView)
	app.Page("GET /trips/{id}/load", auth.Operator, s.loadNew)
	app.Page("POST /trips/{id}/load", auth.Operator, s.loadCreate)
	app.Page("POST /trips/{id}/cancel", auth.Operator, s.tripCancel)
	app.Page("POST /trips/{id}/leave", auth.Viewer, s.tripLeave)
	app.Page("POST /loads/{id}/accept", auth.Viewer, s.loadAccept)
	app.Page("POST /loads/{id}/reject", auth.Viewer, s.loadReject)
	app.Page("GET /trips/{id}/visit", auth.Viewer, s.visit)
	app.Page("GET /trips/{id}/sell", auth.Viewer, s.sellForm)
	app.Page("POST /trips/{id}/sell", auth.Viewer, s.sell)
	app.Page("POST /trips/{id}/collect", auth.Viewer, s.collect)
	app.Page("POST /trips/{id}/skip", auth.Viewer, s.skip)
	app.Page("POST /trips/{id}/spend", auth.Viewer, s.spend)
	app.Page("POST /trips/{id}/finish", auth.Viewer, s.tripReturn)
	app.Page("POST /trips/{id}/resume", auth.Operator, s.tripResume)
	app.Page("GET /trips/{id}/count", auth.Operator, s.countForm)
	app.Page("POST /trips/{id}/count", auth.Operator, s.count)
	app.Page("POST /trips/{id}/settle", auth.Supervisor, s.tripSettle)

	app.Page("GET /sales", auth.Operator, s.saleList)
	app.Page("GET /sales/export.csv", auth.Operator, s.saleExport)
	app.Page("GET /sales/{id}", auth.Viewer, s.saleView)
	app.Page("GET /sales/{id}/return", auth.Viewer, s.returnForm)
	app.Page("POST /sales/{id}/return", auth.Viewer, s.takeBack)
	app.Page("GET /credits/{id}", auth.Viewer, s.creditView)
	app.Page("GET /receipts/{id}", auth.Viewer, s.receiptView)

	app.Page("GET /customers", auth.Operator, s.customerList)
	app.Page("GET /customers/new", auth.Operator, s.customerNew)
	app.Page("POST /customers/new", auth.Operator, s.customerCreate)
	app.Page("GET /customers/import", auth.Supervisor, s.customerImportForm)
	app.Page("POST /customers/import", auth.Supervisor, s.customerImport)
	app.Page("GET /customers/{id}", auth.Operator, s.customerView)
	app.Page("GET /customers/{id}/edit", auth.Operator, s.customerEdit)
	app.Page("POST /customers/{id}/edit", auth.Operator, s.customerUpdate)
	app.Page("POST /customers/{id}/erase", auth.Admin, s.customerErase)

	app.Page("GET /products", auth.Operator, s.productList)
	app.Page("GET /products/new", auth.Supervisor, s.productNew)
	app.Page("POST /products/new", auth.Supervisor, s.productCreate)
	app.Page("GET /products/import", auth.Supervisor, s.productImportForm)
	app.Page("POST /products/import", auth.Supervisor, s.productImport)
	app.Page("GET /products/{id}/edit", auth.Supervisor, s.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, s.productUpdate)

	app.Page("GET /vans", auth.Operator, s.vanList)
	app.Page("GET /vans/new", auth.Supervisor, s.vanNew)
	app.Page("POST /vans/new", auth.Supervisor, s.vanCreate)
	app.Page("GET /vans/{id}", auth.Operator, s.vanView)
	app.Page("GET /vans/{id}/edit", auth.Supervisor, s.vanEdit)
	app.Page("POST /vans/{id}/edit", auth.Supervisor, s.vanUpdate)

	app.Page("GET /reports", auth.Operator, s.report)
	app.Page("GET /reports/export.csv", auth.Operator, s.reportExport)
	app.Page("GET /settings", auth.Supervisor, s.settingsForm)
	app.Page("POST /settings", auth.Supervisor, s.settingsSave)

	app.API("POST /api/v1/trips/{id}/sales", auth.Operator, s.apiSell)
	app.API("GET /api/v1/vans/{code}/stock", auth.Operator, s.apiStock)
	app.API("GET /api/v1/customers/{code}/account", auth.Operator, s.apiAccount)
	app.API("GET /api/v1/invoices", auth.Operator, s.apiInvoices)
}

func who(c *web.Ctx) domain.Who {
	return domain.Who{Name: c.Actor(), Office: c.User.Can(auth.Operator)}
}

// dashboard shows the office all vans. A driver gets the own trip.
func (s *server) dashboard(c *web.Ctx) error {
	if !c.User.Can(auth.Operator) {
		list, err := s.svc.Trips(who(c), 0, true)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return c.Render("no_trip", "Today", nil)
		}
		return s.showTrip(c, list[0].ID)
	}
	d, err := s.svc.Dashboard()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Today", d)
}
