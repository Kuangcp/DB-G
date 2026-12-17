module db-g/plugins/sqlserver

go 1.27.3

require (
	db-g v0.0.0
	github.com/microsoft/go-mssqldb v1.12.0
)

require (
	github.com/golang-sql/civil v0.0.0-20220223132316-b832511892a9 // indirect
	github.com/golang-sql/sqlexp v0.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/shopspring/decimal v1.5.0 // indirect
	golang.org/x/crypto v0.61.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace db-g => ../..
