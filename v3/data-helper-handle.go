package datahelperlite

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	dn "github.com/eaglebush/datainfo"
)

var (
	Handler map[string]DataHelperHandle
)

// DataHelperHandle manages the handle to the database connection
//
// It manages the resident database connection for proper pooling
type DataHelperHandle interface {
	// Open a database handle by providing database connection info
	Open(di *dn.DataInfo) error
	// Ping if the database connection is alive
	Ping() error
	// Returns the database handle
	DB() *sql.DB
	// Returns the database info
	DI() *dn.DataInfo
	// Close the handle
	Close() error
	// Err retrieves the last handle error
	//
	// Deprecated: This will be removed soon.
	Err() error
}

// Errors
var (
	ErrHandleNoConn      error = errors.New("no connection of the object was initialized")
	ErrHandleNoConnStr   error = errors.New("connection string not set")
	ErrHandleNoSqlHandle error = errors.New("no sql handle")
)

// New creates new datahelper lite if the dhl parameter is null.
func NewHandle(helperId string) (DataHelperHandle, error) {
	hnd, present := Handler[helperId]
	if !present {
		return nil, fmt.Errorf("'%s' helper name is invalid", helperId)
	}
	if hnd == nil {
		return nil, ErrHandleNotSet
	}
	return hnd, nil
}

// SetHandler sets the internal handler object
func SetHandler(name string, hndl DataHelperHandle) {
	if Handler == nil {
		Handler = make(map[string]DataHelperHandle)
	}
	Handler[name] = hndl
}

// Reconnect allows reconnection to stabilize the handler.
//
// It returns a function to close the timer.
// Logger function accepts log type as the first argument, message as the second argument
func Reconnect(
	hndl DataHelperHandle,
	interval time.Duration,
	mu sync.Locker,
	logf func(string, ...string),
) func() {
	stopCh := make(chan struct{})
	var stopOnce sync.Once

	logger := func(logType string, msg ...string) {
		if logf != nil {
			logf(logType, msg...)
		}
	}

	lock := func() {
		if mu != nil {
			mu.Lock()
		}
	}

	unlock := func() {
		if mu != nil {
			mu.Unlock()
		}
	}

	if interval <= 0 {
		logger("ERR", "Database reconnect interval must be greater than zero")
		return func() {
			stopOnce.Do(func() {
				close(stopCh)
			})
		}
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		connCount := 0

		for {
			select {
			case <-ticker.C:

				// No active database handle: try opening it.
				if hndl.DB() == nil {
					di := hndl.DI()
					if di == nil {
						logger("ERR", "Database error: nil DataInfo")
						continue
					}

					if err := hndl.Open(di); err != nil {
						logger(
							"ERR",
							fmt.Sprintf("Database error: %s", err.Error()),
						)
						continue
					}

					// Open() already performs PingContext(), so a
					// successful Open means the connection is usable.
					connCount++

					if connCount == 1 {
						logger("INF", "Database connection successful!")
					} else {
						logger("INF", "Database re-connection successful!")
					}

					continue
				}

				// Existing database handle: verify it is still healthy.
				if err := hndl.Ping(); err != nil {
					logger(
						"ERR",
						fmt.Sprintf("Database error: %s", err.Error()),
					)

					// Keep this external lock only if callers use the
					// same mutex while performing database operations.
					lock()
					_ = hndl.Close()
					unlock()

					continue
				}

			case <-stopCh:
				logger("INF", "Re-connection ticker stopped!")
				return
			}
		}
	}()

	return func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}
}
