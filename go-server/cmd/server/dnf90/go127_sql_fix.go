//go:build go127_sql_bypass

package main

import (
	_ "database/sql"
	_ "unsafe"
)

//go:linkname sqlBypassRowsAwaitDone database/sql.bypassRowsAwaitDone
var sqlBypassRowsAwaitDone bool

func init() {
	// Work around Go 1.27.0-devel database/sql closingMutex (closemu.go)
	// missed-wakeup deadlock between Rows.awaitDone and Rows.Scan/Err across
	// every *sql.DB / *sql.Tx caller in the process.
	sqlBypassRowsAwaitDone = true
}
