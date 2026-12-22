# Van Sales App

Runs a sales van as a moving warehouse: load it in the morning, sell and invoice at the door, collect money, and
settle goods and cash in the evening.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run through its
pages, forms and API with test data. Prices, credits, accounts and cash have unit tests with amounts worked out by
hand. It has not been used in production, and it was looked at in a narrow browser window, not on a phone in a van.

## Features

- **Two people for each load:** the clerk prepares it, and the goods are only on the van when the driver has
  counted and accepted them. A suggestion comes from what the last trips sold.
- **The round of the day:** planned customers in their order, with a sale or a reason for each stop.
- **Invoice at the door** in cash, by card or on account, with tax by product and own numbers for each van. Only what
  is on the van can be sold.
- **Credit limit and overdue invoices** are checked while the customer is still there.
- **Returns** against an invoice make a credit note at the price that was paid. Damaged goods are kept apart.
- **Payments** in cash, by cheque or by card, with a receipt. **Expenses** such as fuel come from the cash of the van.
- **Settlement:** goods and cash are counted against the documents, differences get a value, and a third person
  settles the trip. The good stock stays on the van or is unloaded.
- **Lost answers do no harm:** a form that arrives twice makes one document.
- **Narrow documents** for printing, a report by van and product, and CSV files for the accounts.
- **Personal data** of a customer can be erased, also on the documents.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8137. On the first start, the console prints a setup code for creating the administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8137` | Address to listen on. Use `0.0.0.0:8137` to reach it from other devices |
| `DATA_DIR` | `data` | Folder for the records |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

Drivers reach it over the mobile network, so use HTTPS.

## Set up

1. Enter company, tax name and the highest discount under "Settings".
2. Add or import products with price and tax rate, and create a user with the role Driver for each driver.
3. Add vans with the login of their driver.
4. Add or import customers with van, weekdays, place in the round and credit limit.
5. Open a trip, prepare the load, and let the driver accept it.

Import files:

    code,name,unit,case,price,tax
    COLA33,Cola 0.33 l,can,24,0.85,19

    code,name,address,phone,tax_no,van,days,position,limit,terms,opening
    C100,Corner Shop,1 Mill Road,555 0100,,V1,135,10,500,14,0

Days are numbers from 1 for Monday to 7 for Sunday. A known code is changed, a new one is added, and one wrong line
stops the whole file.

## Rules and formulas

- Net of a line = quantity × price × (100% − discount), tax = net × rate. Both are rounded for each line, halves
  upward. Example: 24 × 0.85 less 10% = 18.36, and 19% tax = 3.49.
- Credit for a return = the share of the pieces in the line. The last piece takes the rounding, so that all returns
  together give exactly the invoice.
- An invoice on account can only be credited to the account. A cash invoice can be paid back or credited.
- Account = opening balance + invoices on account − credits on account − payments. Payments are used for the invoice
  that is due first. An invoice is overdue from the day after it is due.
- On account can be sold: credit limit − balance, and nothing while an invoice is overdue if the settings say so.
- Cash to hand in = cash for change + cash sales + cash payments − cash paid back − expenses. Cheques and cards are
  not part of it.
- Difference in goods = counted − expected, good and damaged together, × price without tax.
- Suggested load = average sales of the last four settled trips of the van − stock on the van, in full cases.
- Nobody accepts a load that they prepared. The driver does not count, and neither the driver nor the person who
  counted settles. A difference needs a note.
- Invoices are never changed or deleted. A mistake is corrected with a return and a new invoice.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Today | `/dashboard` | Driver |
| Trips | `/trips` | Driver |
| Invoices | `/sales` | Clerk |
| Customers | `/customers` | Clerk |
| Products | `/products` | Clerk |
| Vans | `/vans` | Clerk |
| Report | `/reports` | Clerk |
| Settings | `/settings` | Manager |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Driver | See the own trips, accept loads, sell, take goods back, collect, book expenses, report the van back |
| Clerk | See everything, open trips, prepare loads, count, keep customers, help out on a trip |
| Manager | Also products, prices, vans, imports, settings, and settle trips |
| Administrator | Also erase personal data, users, API tokens and backups |

## API

An administrator creates tokens under "API tokens". They need the role Clerk.

    curl -X POST http://127.0.0.1:8137/api/v1/trips/1/sales -H "Authorization: Bearer TOKEN" \
      -d '{"ref":"POS-1","customer":"C100","paid":"cash","lines":[{"product":"COLA33","quantity":24,"discount_percent":5}]}'

    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8137/api/v1/vans/V1/stock
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8137/api/v1/customers/C100/account
    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8137/api/v1/invoices?from=2026-03-01&to=2026-03-31"

`paid` is `cash`, `card` or `credit`. The same `ref` on the same trip returns the first invoice with `sent_before`. A
refused request answers 422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/trips/{id}/sales` | Clerk |
| GET | `/api/v1/vans/{code}/stock` | Clerk |
| GET | `/api/v1/customers/{code}/account` | Clerk |
| GET | `/api/v1/invoices` | Clerk |
<!-- /endpoints -->

## Limits

- **It needs a connection.** Without a network the driver cannot write an invoice. After a lost answer, sending the
  same form again is safe.
- Tax rates are settings, and prices are without tax. Whether the invoices, their numbers and the storage meet the
  rules of your country is not checked. Many countries require a certified cash register, a signature or an
  electronic invoice for sales like these: ask a tax adviser first.
- Card payments are only noted. The app does not talk to a card terminal or a bank.
- Printing uses the browser. There is no direct connection to Bluetooth receipt printers.
- The stock of the warehouse is not kept, only what is on the vans. There are no batches, expiry dates or barcodes.
- One price for each product, one currency, and no promotions apart from the discount on a line.
- Customers have fixed weekdays. Routes are not optimized, and the position of the van is not tracked.
- After an erasure, amounts stay under the code of the customer, and so does the data in older backups. Notes of a
  settlement and the usernames of drivers are not erased.
- One server process per data folder. The records are held in memory, which suits some vans and some years of data.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
