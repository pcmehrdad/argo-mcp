package sqlclient

// Database driver registration. The modules open connections by these driver names:
//   - "pgx"       → PostgreSQL (github.com/jackc/pgx/v5/stdlib)
//   - "mysql"     → MySQL/MariaDB (github.com/go-sql-driver/mysql)
//   - "sqlserver" → Microsoft SQL Server (github.com/microsoft/go-mssqldb)
import (
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
)
